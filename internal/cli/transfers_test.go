package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/adapter"
	"github.com/openclaw/beam/internal/clean"
)

type budgetPages [2]adapter.ReadResult

func (pages budgetPages) Call(_ context.Context, r adapter.Request) (any, error) {
	if r.Cursor == "" {
		return pages[0], nil
	}
	return pages[1], nil
}

func selectionPages(text string) budgetPages {
	base := clean.Candidate{
		Source: "fixture", Title: "A < B", UpdatedAt: "2026-01-02T03:04:05Z",
		Origin:       clean.Origin{Adapter: "fixture", SourceHome: "test", NativeSession: "s"},
		Completeness: "complete",
	}
	pages := budgetPages{{Candidate: base, NextCursor: "next"}, {Candidate: base}}
	pages[0].Items = []clean.Item{{Type: "userMessage", Text: "hello"}}
	pages[1].Items = []clean.Item{{Type: "agentMessage", Text: text}}
	return pages
}

func TestSelectedCountsEncodedPagesBeforeOmissions(t *testing.T) {
	pages := selectionPages("\"<&>\n雪")
	remaining := clean.MaxCandidateBytes
	for _, page := range pages {
		data, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		remaining -= len(data)
	}
	pages[1].Items[0].Text += strings.Repeat("x", remaining)
	opts := clean.Options{OmitItems: []int{2}}
	p, _, err := selected(t.Context(), pages, "s", opts)
	if err != nil || len(p.Items) != 1 || p.Items[0].Text != "hello" {
		t.Fatalf("exact limit: %d items, %v", len(p.Items), err)
	}
	pages[1].Items[0].Text += "x"
	if _, _, err := selected(t.Context(), pages, "s", opts); err == nil || adapter.Describe(err).Code != "too_large" {
		t.Fatalf("one byte over the limit: %v", err)
	}
}

func BenchmarkSelectHistoryBytes(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{{"small", 32}, {"large", 512 << 10}} {
		b.Run(tc.name, func(b *testing.B) {
			pages := selectionPages(strings.Repeat("x", tc.size))
			opts := clean.Options{OmitItems: []int{2}}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := selected(b.Context(), pages, "s", opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
