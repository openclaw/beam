// Package bundle carries the exact reviewed packet and explicitly selected files in a portable ZIP.
package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openclaw/beam/internal/packet"
)

const (
	MaxAssets        = 16
	MaxAssetBytes    = 16 << 20
	MaxTotalBytes    = 32 << 20
	MaxArchiveBytes  = MaxTotalBytes + (128 << 10)
	packetPath       = "packet.beam.json"
	manifestPath     = "manifest.json"
	maxManifestBytes = 16 << 10
)

type Asset struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Bytes     int    `json:"bytes"`
	Digest    string `json:"digest"`
}

type Manifest struct {
	Version      int     `json:"version"`
	PacketDigest string  `json:"packetDigest"`
	Assets       []Asset `json:"assets"`
}

// StorageStats distinguishes encoded content from ZIP framing overhead.
type StorageStats struct {
	ArchiveBytes    int64 `json:"archiveBytes"`
	ContentBytes    int64 `json:"contentBytes"`
	CompressedBytes int64 `json:"compressedBytes"`
	SavedBytes      int64 `json:"savedBytes"`
}

// ArchiveInfo describes the finalized ZIP and its reviewed contents.
type ArchiveInfo struct {
	Manifest Manifest     `json:"manifest"`
	Storage  StorageStats `json:"storage"`
}

func storageStats(archive int, content, compressed int64) StorageStats {
	return StorageStats{ArchiveBytes: int64(archive), ContentBytes: content, CompressedBytes: compressed, SavedBytes: content - compressed}
}

type Bundle struct {
	ArchiveInfo
	Reviewed packet.Reviewed
	files    [][]byte
}

var extensions = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp",
	"application/pdf": "pdf", "text/plain": "txt",
	"audio/wav": "wav", "audio/mpeg": "mp3", "video/mp4": "mp4", "video/webm": "webm",
}

func describe(index int, name string, data []byte) (Asset, error) {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) ||
		strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return Asset{}, errors.New("asset needs a display filename of 1 to 255 bytes without separators or control characters")
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(data), ";")
	// Go's sniffer returns audio/wave; browsers recognize audio/wav for playback.
	if mediaType == "audio/wave" {
		mediaType = "audio/wav"
	}
	ext, ok := extensions[mediaType]
	if !ok || len(data) == 0 || (mediaType == "text/plain" && !utf8.Valid(data)) {
		return Asset{}, fmt.Errorf("unsupported or empty asset %q: choose an image, PDF, UTF-8 text, audio or video file", name)
	}
	return Asset{Name: name, Path: fmt.Sprintf("assets/%02d.%s", index+1, ext), MediaType: mediaType, Bytes: len(data), Digest: packet.Digest(data)}, nil
}

func readSelection(name string, limit int) ([]byte, error) {
	// Check the file type before opening (a FIFO may block), then check the opened file.
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, errors.New("choose a regular file within the attachment byte limits")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("selected attachment changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("attachment exceeds bundle byte limits")
	}
	return data, nil
}

type CreateOptions struct {
	Paths            []string
	StripPNGMetadata bool
	// Compression is fast (the default), best, or store for legacy readers.
	Compression string
}

func Create(raw []byte, opts CreateOptions) ([]byte, ArchiveInfo, error) {
	var buf bytes.Buffer
	info := ArchiveInfo{Manifest: Manifest{Version: 1, PacketDigest: packet.Digest(raw)}}
	m := &info.Manifest
	if opts.Compression != "" && opts.Compression != "store" && opts.Compression != "fast" && opts.Compression != "best" {
		return nil, info, errors.New("compression must be store, fast, or best")
	}
	if _, err := packet.ReadReviewed(raw); err != nil {
		return nil, info, err
	}
	if len(opts.Paths) < 1 || len(opts.Paths) > MaxAssets {
		return nil, info, fmt.Errorf("select 1 to %d files with --attach", MaxAssets)
	}
	z := zip.NewWriter(&buf)
	entries := entryWriter{zip: z}
	if err := entries.add(packetPath, raw, opts.Compression); err != nil {
		return nil, info, err
	}
	remaining := MaxTotalBytes
	for i, path := range opts.Paths {
		limit := min(remaining, MaxAssetBytes)
		readLimit := limit
		if opts.StripPNGMetadata {
			// The archive budget applies to the final image, which can be smaller than its source.
			readLimit = MaxAssetBytes
		}
		data, err := readSelection(path, readLimit)
		if err != nil {
			return nil, info, err
		}
		if opts.StripPNGMetadata && http.DetectContentType(data) == "image/png" {
			data, err = stripPNGMetadata(data, limit)
			if err != nil {
				return nil, info, fmt.Errorf("cleaning %q: %w", filepath.Base(path), err)
			}
		}
		if len(data) > limit {
			return nil, info, errors.New("attachments exceed bundle byte limits")
		}
		asset, err := describe(i, filepath.Base(path), data)
		if err != nil {
			return nil, info, err
		}
		if err := entries.add(asset.Path, data, assetCompression(asset.MediaType, opts.Compression)); err != nil {
			return nil, info, err
		}
		m.Assets = append(m.Assets, asset)
		remaining -= len(data)
	}
	meta, err := json.Marshal(m)
	if err != nil {
		return nil, info, err
	}
	if len(meta) > maxManifestBytes {
		return nil, info, errors.New("asset manifest exceeds its byte limit")
	}
	if err := entries.add(manifestPath, meta, opts.Compression); err != nil {
		return nil, info, err
	}
	if err := z.Close(); err != nil {
		return nil, info, err
	}
	info.Storage = storageStats(buf.Len(), entries.contentBytes, entries.compressedBytes)
	return buf.Bytes(), info, nil
}

// V1 uses single-disk ZIP32 with no archive comment. Bound directory metadata
// before archive/zip allocates File objects; the payload budget alone is much larger.
func checkDirectory(blob []byte) error {
	const endBytes = 22
	if len(blob) < endBytes || len(blob) > MaxArchiveBytes {
		return errors.New("invalid bundle archive size")
	}
	end := blob[len(blob)-endBytes:]
	le := binary.LittleEndian
	if string(end[:4]) != "PK\x05\x06" || le.Uint32(end[4:8]) != 0 || le.Uint16(end[20:]) != 0 {
		return errors.New("expected a single-disk ZIP32 bundle without an archive comment")
	}
	count := le.Uint16(end[10:12])
	size := le.Uint32(end[12:16])
	offset := le.Uint32(end[16:20])
	if count < 3 || count > MaxAssets+2 || count != le.Uint16(end[8:10]) || size > 16<<10 || uint64(offset)+uint64(size) != uint64(len(blob)-endBytes) {
		return errors.New("unexpected bundle ZIP directory size or member count")
	}
	return nil
}

func Read(blob []byte) (*Bundle, error) {
	if err := checkDirectory(blob); err != nil {
		return nil, err
	}
	z, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return nil, err
	}
	if len(z.File) < 3 || len(z.File) > MaxAssets+2 {
		return nil, errors.New("unexpected number of bundle members")
	}
	members := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		if (f.Method != zip.Store && f.Method != zip.Deflate) || !f.Mode().IsRegular() || members[f.Name] != nil {
			return nil, errors.New("expected unique, stored or deflated regular ZIP entries")
		}
		members[f.Name] = f
	}
	take := func(name string, limit int) ([]byte, error) {
		f := members[name]
		if f == nil || f.UncompressedSize64 > uint64(limit) || (f.Method == zip.Store && f.CompressedSize64 != f.UncompressedSize64) {
			return nil, fmt.Errorf("missing or oversized bundle member %q", name)
		}
		delete(members, name)
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if err != nil {
			return nil, err
		}
		if len(data) > limit || uint64(len(data)) != f.UncompressedSize64 {
			return nil, errors.New("bundle member size mismatch")
		}
		return data, nil
	}
	meta, err := take(manifestPath, maxManifestBytes)
	if err != nil {
		return nil, err
	}
	b := new(Bundle)
	if err := packet.DecodeClosed(meta, maxManifestBytes, &b.Manifest); err != nil {
		return nil, err
	}
	if b.Manifest.Version != 1 || len(b.Manifest.Assets) != len(z.File)-2 {
		return nil, errors.New("unsupported or incomplete bundle manifest")
	}
	raw, err := take(packetPath, packet.MaxBytes)
	if err != nil {
		return nil, err
	}
	if packet.Digest(raw) != b.Manifest.PacketDigest {
		return nil, errors.New("bundled packet digest mismatch")
	}
	b.Reviewed, err = packet.ReadReviewed(raw)
	if err != nil {
		return nil, err
	}
	remaining := MaxTotalBytes
	for i, asset := range b.Manifest.Assets {
		data, err := take(asset.Path, min(remaining, MaxAssetBytes))
		if err != nil {
			return nil, err
		}
		expected, err := describe(i, asset.Name, data)
		if err != nil {
			return nil, err
		}
		if asset != expected {
			return nil, fmt.Errorf("asset %d does not match its manifest", i+1)
		}
		b.files = append(b.files, data)
		remaining -= len(data)
	}
	var content, compressed int64
	for _, f := range z.File {
		content += int64(f.UncompressedSize64)
		compressed += int64(f.CompressedSize64)
	}
	b.Storage = storageStats(len(blob), content, compressed)
	return b, nil
}

// NamedFile carries the reviewed name alongside the verified member bytes.
type NamedFile struct {
	Name string
	Data []byte
}

// ScreenshotFiles selects the whole Gateway presentation, independent of ZIP order.
func (b *Bundle) ScreenshotFiles() (image, document NamedFile, ok bool) {
	for i, asset := range b.Manifest.Assets {
		file := NamedFile{asset.Name, b.files[i]}
		switch {
		case asset.MediaType == "image/png" && image.Data == nil:
			image = file
		case asset.MediaType == "application/pdf" && document.Data == nil:
			document = file
		default:
			return NamedFile{}, NamedFile{}, false
		}
	}
	return image, document, image.Data != nil
}

// AssetBytes returns the verified member at the matching Manifest.Assets index.
// Callers treat the returned bytes as read-only.
func (b *Bundle) AssetBytes(index int) []byte { return b.files[index] }
