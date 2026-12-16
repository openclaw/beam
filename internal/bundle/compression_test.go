package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func compressedFixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../conformance/packet/example.beam.json")
	if err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, bytes.Repeat([]byte("reviewed note\n"), 100), 0600); err != nil {
		t.Fatal(err)
	}
	stored, _, err := Create(raw, CreateOptions{Paths: []string{note}, Compression: "store"})
	if err != nil {
		t.Fatal(err)
	}
	original, err := zip.NewReader(bytes.NewReader(stored), int64(len(stored)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, f := range original.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadDeflatedBundle(t *testing.T) {
	blob := compressedFixture(t)
	b, err := Read(blob)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile("../../conformance/packet/example.beam.json")
	if !bytes.Equal(raw, b.Reviewed.Raw) || !bytes.Equal(b.files[0], bytes.Repeat([]byte("reviewed note\n"), 100)) {
		t.Fatal("reviewed bytes changed")
	}
}

func TestRejectUnsafeDeflatedBundle(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]byte, int)
	}{
		{"unsupported method", func(b []byte, i int) { binary.LittleEndian.PutUint16(b[i+10:], 99) }},
		{"oversized output", func(b []byte, i int) { binary.LittleEndian.PutUint32(b[i+24:], MaxArchiveBytes+1) }},
		{"false output size", func(b []byte, i int) { binary.LittleEndian.PutUint32(b[i+24:], 1) }},
		{"checksum", func(b []byte, i int) { binary.LittleEndian.PutUint32(b[i+16:], 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blob := compressedFixture(t)
			i := bytes.Index(blob, []byte("PK\x01\x02"))
			if i < 0 {
				t.Fatal("directory missing")
			}
			tc.change(blob, i)
			if _, err := Read(blob); err == nil {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
}

func TestAdaptiveCompression(t *testing.T) {
	raw, err := os.ReadFile("../../conformance/packet/example.beam.json")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	note := filepath.Join(t.TempDir(), "note.txt")
	data := bytes.Repeat([]byte("reviewed note\n"), 10000)
	if err := os.WriteFile(note, data, 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{note, "../../site/beam-cover.webp"}
	stored, m, err := Create(raw, CreateOptions{Paths: paths, Compression: "store"})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"fast", "best"} {
		t.Run(mode, func(t *testing.T) {
			blob, got, err := Create(raw, CreateOptions{Paths: paths, Compression: mode})
			if err != nil {
				t.Fatal(err)
			}
			if len(blob) >= len(stored)-len(data)/2 {
				t.Fatal("text compression did not save bytes")
			}
			if got.Manifest.PacketDigest != m.Manifest.PacketDigest || got.Manifest.Assets[0] != m.Manifest.Assets[0] {
				t.Fatal("manifest changed")
			}
			b, err := Read(blob)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b.Reviewed.Raw, raw) || !bytes.Equal(b.files[0], data) {
				t.Fatal("reviewed bytes changed")
			}
			z, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
			if err != nil {
				t.Fatal(err)
			}
			if z.File[0].ReaderVersion != 20 || z.File[0].CreatorVersion != 20 {
				t.Fatal("DEFLATE needs ZIP 2.0 metadata")
			}
			if z.File[0].Method != zip.Deflate || z.File[2].Method != zip.Store {
				t.Fatal("wrong compression selection")
			}
			again, _, err := Create(raw, CreateOptions{Paths: paths, Compression: mode})
			if err != nil || !bytes.Equal(again, blob) {
				t.Fatal("unstable archive")
			}
		})
	}
	if _, _, err := Create(raw, CreateOptions{Paths: paths, Compression: "typo"}); err == nil {
		t.Fatal("accepted invalid mode")
	}
}

func TestCompressionRetainsSmallEntries(t *testing.T) {
	for _, mode := range []string{"", "store", "fast", "best"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		if err := (&entryWriter{zip: z}).add("tiny", []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if r.File[0].Method != zip.Store {
			t.Fatal("expanded tiny entry")
		}
	}
}
