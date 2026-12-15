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
	stored, _, err := Create(raw, CreateOptions{Paths: []string{note}})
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
	if !bytes.Equal(raw, b.PacketBytes) || !bytes.Equal(b.files[0], bytes.Repeat([]byte("reviewed note\n"), 100)) {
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
