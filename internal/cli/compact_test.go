package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/clean"
	"github.com/openclaw/beam/internal/packet"
)

func compactInput(t *testing.T) []byte {
	t.Helper()
	p := packet.Packet{Version: 3, BeamID: "0123456789abcdef0123456789abcdef", Source: "codex", Title: "compact fixture", UpdatedAt: "2026-12-15T00:00:00Z", Goal: &packet.Goal{Objective: "retain the goal", Status: "active"}}
	for i := range 30 {
		p.Items = append(p.Items, packet.Item{Type: "userMessage", Text: fmt.Sprintf("request %d: inspect and verify the next change", i), Speaker: "p1"})
	}
	raw, err := packet.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCompactCLI(t *testing.T) {
	raw := compactInput(t)
	for _, tc := range []struct {
		flags             []string
		count, head, tail int
	}{
		{nil, 9, 2, 6}, {[]string{"--head", "3", "--tail", "4", "--summary-chars", "1000"}, 8, 3, 4}, {[]string{"--head", "0", "--tail", "0"}, 1, 0, 0},
	} {
		args := append([]string{"compact", "-", "--expect-digest", packet.Digest(raw)}, tc.flags...)
		got := runBundleCLI(t, string(raw), args...)
		p, err := packet.Parse(got)
		if err != nil {
			t.Fatal(err)
		}
		original, _ := packet.Parse(raw)
		if len(p.Items) != tc.count || !p.Truncated || p.BeamID != original.BeamID || *p.Goal != *original.Goal {
			t.Fatal("compact metadata changed")
		}
		for i := range tc.head {
			if p.Items[i].Text != original.Items[i].Text {
				t.Fatal("head changed")
			}
		}
		for i := range tc.tail {
			if p.Items[len(p.Items)-tc.tail+i].Text != original.Items[30-tc.tail+i].Text {
				t.Fatal("tail changed")
			}
		}
	}
	packed := runBundleCLI(t, string(raw), "pack", "--from", "file", "--session", "-", "--compact")
	compacted := runBundleCLI(t, string(raw), "compact", "-")
	if !bytes.Equal(packed, compacted) {
		t.Fatal("pack and compact differ")
	}
	receipt := runBundleCLI(t, string(raw), "compact", "-", "--json")
	var reply struct {
		Result struct {
			SourceDigest string
			Report       clean.Report
			Packet       packet.Packet
		}
	}
	if err := json.Unmarshal(receipt, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Result.SourceDigest != packet.Digest(raw) || reply.Result.Report.CompactedItems != 22 {
		t.Fatal("missing compact provenance", string(receipt))
	}
}

func TestCompactMeasuresTheActualWire(t *testing.T) {
	source, _ := packet.Parse(compactInput(t))
	source.Items = []packet.Item{
		{Type: "userMessage", Text: strings.Repeat("<", 4500), Speaker: "p1"},
		{Type: "agentMessage", Text: strings.Repeat("word ", 1000)},
		{Type: "userMessage", Text: strings.Repeat(">", 4500), Speaker: "p2"},
	}
	raw, err := packet.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"compact", "-"}, {"pack", "--from", "file", "--session", "-", "--compact"}} {
		got := runBundleCLI(t, string(raw), append(args, "--head", "1", "--tail", "1", "--summary-chars", "256")...)
		p, err := packet.Parse(got)
		if err != nil || len(got) >= len(raw) || len(p.Items) != 3 || !p.Truncated {
			t.Fatalf("compacted %d bytes to %d: %v", len(raw), len(got), err)
		}
		if p.Items[0] != source.Items[0] || p.Items[1].Type != "other" || p.Items[2] != source.Items[2] {
			t.Fatal("retained turn or speaker changed")
		}
	}
}

func TestCompactKeepsReviewedSizeWhenOnlyCleaningChangesThePacket(t *testing.T) {
	for _, tail := range []int{1, 0} {
		p, err := packet.Parse(compactInput(t))
		if err != nil {
			t.Fatal(err)
		}
		p.Items = []packet.Item{{Type: "userMessage", Text: strings.Repeat("<", 4500) + " "}, {Type: "other", Text: "short"}}
		raw, err := packet.MarshalForSize(p, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := runBundleCLI(t, string(raw), "compact", "-", "--head", "1", "--tail", fmt.Sprint(tail))
		cleaned, err := packet.Parse(got)
		if err != nil || len(got) > len(raw) || cleaned.Truncated || cleaned.Items[0].Text != strings.TrimSpace(p.Items[0].Text) {
			t.Fatalf("cleaning expanded or lost retained content: %d -> %d, %v", len(raw), len(got), err)
		}
	}
}

func TestCompactInvalidOptionsPreserveOutput(t *testing.T) {
	raw := compactInput(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "source.json")
	dst := filepath.Join(dir, "out.json")
	if err := os.WriteFile(src, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{{"--head", "-1"}, {"--tail", "200"}, {"--head", "a"}, {"--summary-chars", "255"}, {"--head", "1", "--head", "2"}, {"--expect-digest", "wrong"}} {
		args := append([]string{"compact", src, "--out", dst}, flags...)
		code, _, _ := invoke(t, App{}, "", args...)
		b, _ := os.ReadFile(dst)
		if code == 0 || string(b) != "existing" {
			t.Fatal("invalid options overwrote output")
		}
	}
	if code, _, _ := invoke(t, App{}, "", "compact", src, "--out", src); code == 0 {
		t.Fatal("overwrote input")
	}
	got, _ := os.ReadFile(src)
	if !bytes.Equal(raw, got) {
		t.Fatal("source changed")
	}
	if code, _, _ := invoke(t, App{}, string(raw), "pack", "--from", "file", "--session", "-", "--head", "1"); code == 0 {
		t.Fatal("accepted inactive compact flags")
	}
}

func TestCompactRedirectedInputPreserved(t *testing.T) {
	raw := compactInput(t)
	path := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var out, stderr bytes.Buffer
	if (App{}).Run(t.Context(), []string{"compact", "-", "--out", path}, in, &out, &stderr) == 0 {
		t.Fatal("overwrote redirected stdin")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, got) {
		t.Fatal("redirected source changed")
	}
}
