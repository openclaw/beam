package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/packet"
	"github.com/openclaw/beam/internal/traceexport"
)

func TestExportHFCLI(t *testing.T) {
	raw := compactInput(t)
	reviewed, err := packet.ReadReviewed(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, err := traceexport.Marshal(reviewed, traceexport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{nil, {"--out", "-"}} {
		args := append([]string{"export", "-", "--format", "hf", "--expect-digest", packet.Digest(raw)}, flags...)
		if got := runBundleCLI(t, string(raw), args...); !bytes.Equal(got, want) {
			t.Fatal("stdout was not exact JSONL")
		}
	}
	path := filepath.Join(t.TempDir(), "trace.jsonl")
	receipt := runBundleCLI(t, string(raw), "export", "-", "--format", "hf", "--out", path, "--json")
	var env struct {
		OK     bool
		Result struct {
			Path, Format, Representation, SourceDigest, Digest string
			FullTrace                                          bool
			Bytes                                              int
		}
	}
	if err := json.Unmarshal(receipt, &env); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) || !env.OK || env.Result.Path != path ||
		env.Result.Format != "hf" || env.Result.Representation != "visible-conversation" ||
		env.Result.FullTrace || env.Result.SourceDigest != packet.Digest(raw) ||
		env.Result.Digest != packet.Digest(want) || env.Result.Bytes != len(want) {
		t.Fatalf("invalid artifact/receipt: %s, %v", receipt, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
		// Windows does not implement Unix permission bits.
		if os.PathSeparator != '\\' {
			t.Fatal("export is not private by default", err)
		}
	}
	caps := runBundleCLI(t, "", "capabilities", "--json")
	if !bytes.Contains(caps, []byte(`"exportFormats":["hf"]`)) {
		t.Fatal("export format not advertised")
	}
}

func TestExportInvalidOptionsCreateNothing(t *testing.T) {
	raw := compactInput(t)
	for _, tc := range []struct {
		input string
		flags []string
	}{
		{string(raw), nil},
		{string(raw), []string{"--format", "atif"}},
		{string(raw), []string{"--format", "hf", "--expect-digest", "wrong"}},
		{string(raw), []string{"--format", "hf", "--compact"}},
		{string(raw), []string{"--format", "hf", "--format", "hf"}},
		{string(raw), []string{"--format", "hf", "--to", "https://example.invalid"}},
		{"", []string{"--format", "hf"}},
		{"{}", []string{"--format", "hf"}},
		{`{"type":"session","harness":"native"}`, []string{"--format", "hf"}},
		{string(raw) + "{}", []string{"--format", "hf"}},
		{"not a packet", []string{"--format", "hf"}},
		{strings.Repeat(" ", packet.MaxBytes+1), []string{"--format", "hf"}},
	} {
		path := filepath.Join(t.TempDir(), "absent.jsonl")
		args := append([]string{"export", "-", "--out", path}, tc.flags...)
		code, out, stderr := invoke(t, App{}, tc.input, args...)
		if code == 0 || len(out) != 0 || stderr == "" {
			t.Fatalf("invalid export succeeded: %v %s", args, out)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("invalid export created output")
		}
	}
	for _, flags := range [][]string{
		{"export", "-", "--format", "hf", "--json"},
		{"export", "-", "--format", "hf", "--json", "--out", "-"},
		{"export", "--format", "hf"},
		{"export", "-", "-", "--format", "hf"},
	} {
		if code, _, _ := invoke(t, App{}, string(raw), flags...); code == 0 {
			t.Fatalf("invalid arguments accepted: %v", flags)
		}
	}
}

func TestExportNeverOverwrites(t *testing.T) {
	raw := compactInput(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "source.json")
	dst := filepath.Join(dir, "existing.jsonl")
	if err := os.WriteFile(src, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{src, dst} {
		if code, _, _ := invoke(t, App{}, "", "export", src, "--format", "hf", "--out", path); code == 0 {
			t.Fatal("overwrote existing file")
		}
	}
	for path, want := range map[string][]byte{src: raw, dst: []byte("existing")} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatal("existing file changed", err)
		}
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var out, stderr bytes.Buffer
	if (App{}).Run(t.Context(), []string{"export", "-", "--format", "hf", "--out", src}, in, &out, &stderr) == 0 {
		t.Fatal("overwrote redirected stdin")
	}
	link := filepath.Join(dir, "alias.jsonl")
	if err := os.Symlink(src, link); err == nil {
		if code, _, _ := invoke(t, App{}, "", "export", src, "--format", "hf", "--out", link); code == 0 {
			t.Fatal("overwrote symlink")
		}
		if got, _ := os.ReadFile(src); !bytes.Equal(got, raw) {
			t.Fatal("symlink target changed")
		}
	}
}

func TestExportCompactRemainsExplicit(t *testing.T) {
	raw := compactInput(t)
	compacted := runBundleCLI(t, string(raw), "compact", "-")
	for _, input := range [][]byte{raw, compacted} {
		p, err := packet.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		got := runBundleCLI(t, string(input), "export", "-", "--format", "hf")
		lines := bytes.Split(bytes.TrimSuffix(got, []byte("\n")), []byte("\n"))
		if len(lines) != len(p.Items)+2 {
			t.Fatal("export changed item count")
		}
		var header struct {
			Beam struct {
				Truncated    bool
				SourceDigest string
			}
		}
		if err := json.Unmarshal(lines[0], &header); err != nil {
			t.Fatal(err)
		}
		if header.Beam.Truncated != p.Truncated || header.Beam.SourceDigest != packet.Digest(input) {
			t.Fatal("lost compact provenance")
		}
	}
}

func TestHFLabelsAndCompactLineage(t *testing.T) {
	raw := []byte(`{"version":2,"beamId":"0123456789abcdef0123456789abcdef","source":"file","title":"team","updatedAt":"2025-12-01T12:00:00Z","completed":false,"items":[{"type":"userMessage","text":"same","speaker":"p1"},{"type":"userMessage","text":"same","speaker":"p2"},{"type":"userMessage","text":"café","speaker":"p1"}]}`)
	dir := t.TempDir()
	compacted := filepath.Join(dir, "compact.json")
	receipt := runBundleCLI(t, string(raw), "compact", "-", "--json", "--out", compacted)
	name := filepath.Join(dir, "receipt.json")
	if err := os.WriteFile(name, receipt, 0600); err != nil {
		t.Fatal(err)
	}
	data := runBundleCLI(t, "", "export", compacted, "--format", "hf", "--lineage", name, "--speaker-labels")
	var header struct {
		Beam struct {
			Transform     packet.Transform
			SpeakerLabels bool
		}
	}
	if json.Unmarshal(bytes.SplitN(data, []byte("\n"), 2)[0], &header) != nil || !header.Beam.SpeakerLabels || header.Beam.Transform.InputDigest != packet.Digest(raw) || bytes.Contains(data, []byte(compacted)) {
		t.Fatalf("unexpected projection: %s", data)
	}
	for _, label := range []string{"[p1] same", "[p2] same", "[p1] café"} {
		if !bytes.Contains(data, []byte(label)) {
			t.Fatalf("missing %s", label)
		}
	}
	changed := bytes.Replace(raw, []byte("café"), []byte("changed"), 1)
	code, out, _ := invoke(t, App{}, string(changed), "export", "-", "--format", "hf", "--lineage", name)
	if code == 0 || len(out) != 0 {
		t.Fatal("lineage accepted a different packet")
	}
	plain := runBundleCLI(t, string(raw), "export", "-", "--format", "hf")
	if bytes.Contains(plain, []byte("speakerLabels")) || bytes.Contains(plain, []byte("[p1] same")) || bytes.Contains(plain, []byte(`"transform"`)) {
		t.Fatal("default trace changed")
	}
}
