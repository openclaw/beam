package bundle

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"hash/crc32"
)

// addEntry keeps the stored representation unless DEFLATE actually saves bytes.
func addEntry(z *zip.Writer, name string, data []byte, compression string) error {
	if compression != "" && compression != "store" {
		level := flate.BestSpeed
		if compression == "best" {
			level = flate.BestCompression
		}
		var buf bytes.Buffer
		w, err := flate.NewWriter(&buf, level)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		if buf.Len() < len(data) {
			entry, err := z.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Deflate, CreatorVersion: 20, ReaderVersion: 20, CRC32: crc32.ChecksumIEEE(data), CompressedSize64: uint64(buf.Len()), UncompressedSize64: uint64(len(data))})
			if err != nil {
				return err
			}
			_, err = entry.Write(buf.Bytes())
			return err
		}
	}
	entry, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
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
