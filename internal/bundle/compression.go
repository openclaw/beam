package bundle

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"hash/crc32"
)

// entryWriter reuses one compressor and scratch buffer within a single bundle.
// It never shares compression history across bundles or entries.
type entryWriter struct {
	zip                           *zip.Writer
	scratch                       bytes.Buffer
	compressor                    *flate.Writer
	level                         int
	contentBytes, compressedBytes int64
}

// add keeps the stored representation unless DEFLATE actually saves bytes.
func (e *entryWriter) add(name string, data []byte, compression string) error {
	e.contentBytes += int64(len(data))
	if compression != "store" {
		level := flate.BestSpeed
		if compression == "best" {
			level = flate.BestCompression
		}
		e.scratch.Reset()
		if e.compressor == nil || e.level != level {
			w, err := flate.NewWriter(&e.scratch, level)
			if err != nil {
				return err
			}
			e.compressor, e.level = w, level
		} else {
			e.compressor.Reset(&e.scratch)
		}
		w := e.compressor
		if _, err := w.Write(data); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		if e.scratch.Len() < len(data) {
			entry, err := e.zip.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Deflate, CreatorVersion: 20, ReaderVersion: 20, CRC32: crc32.ChecksumIEEE(data), CompressedSize64: uint64(e.scratch.Len()), UncompressedSize64: uint64(len(data))})
			if err != nil {
				return err
			}
			e.compressedBytes += int64(e.scratch.Len())
			_, err = entry.Write(e.scratch.Bytes())
			return err
		}
	}
	entry, err := e.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	e.compressedBytes += int64(len(data))
	_, err = entry.Write(data)
	return err
}

// Images and encoded audio/video are already compressed. Text, PDF and WAV can
// benefit from DEFLATE, with the size comparison retaining incompressible data.
func assetCompression(mediaType, mode string) string {
	switch mediaType {
	case "text/plain", "application/pdf", "audio/wav":
		return mode
	default:
		return "store"
	}
}
