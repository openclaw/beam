package localhistory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/adapter"
)

func TestReadPagesBoundEncodedWireBytes(t *testing.T) {
	text := strings.Repeat("\n", 1100000)
	r := Reader{Name: "pi", SourceHome: "fixture", Files: func(context.Context, string) ([]File, error) { return []File{{ID: "selected"}}, nil }, Load: func(context.Context, File, string) (History, error) {
		return History{Items: []Item{{Type: "userMessage", Text: text}, {Type: "agentMessage", Text: text}}}, nil
	}}
	q := adapter.Request{Op: "read", Selection: "selected", Limit: 200}
	for i, role := range []string{"userMessage", "agentMessage"} {
		got, err := r.Call(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		page := got.(adapter.ReadResult)
		envelope, err := adapter.Success(page)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > adapter.MaxResponseBytes || len(page.Items) != 1 || page.Items[0].Text != text || page.Items[0].Type != role {
			t.Fatal("page was oversized or split a native message")
		}
		if (page.NextCursor == "") != (i == 1) {
			t.Fatal("incorrect page boundary")
		}
		q.Cursor = page.NextCursor
	}
}

func TestReadFitsOneMessageExactly(t *testing.T) {
	text := "\"<&>\n雪"
	r := Reader{
		Name: "fixture", SourceHome: "test",
		Files: func(context.Context, string) ([]File, error) { return []File{{ID: "selected"}}, nil },
		Load: func(context.Context, File, string) (History, error) {
			return History{Items: []Item{{Type: "userMessage", Text: text}}, UpdatedAt: "2026-01-01T00:00:00Z"}, nil
		},
	}
	q := adapter.Request{Op: "read", Selection: "selected"}
	got, err := r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	candidate := got.(adapter.ReadResult).Candidate
	item, err := json.Marshal(candidate.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	candidate.Items = nil
	header, err := json.Marshal(candidate)
	if err != nil {
		t.Fatal(err)
	}
	text += strings.Repeat("x", adapter.MaxResponseBytes-192-len(header)-len(item)-1)
	got, err = r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	page := got.(adapter.ReadResult)
	if page.NextCursor != "" || len(page.Items) != 1 || page.Items[0].Text != text {
		t.Fatal("exactly fitting message was split")
	}
	text += "x"
	if _, err := r.Call(t.Context(), q); err == nil || err.Error() != "one selected native message exceeds the adapter response budget" {
		t.Fatalf("one byte over the limit: %v", err)
	}
}

func TestVersionRequiresNativeReceivingFlag(t *testing.T) {
	caps := adapter.Capabilities{Version: "unavailable"}
	for _, tc := range []struct {
		help      string
		supported bool
	}{{"old native options", false}, {"--session-file FILE", true}} {
		result, err := qualify(caps, "--session-file", probeResult{text: "1.0.0"}, probeResult{text: tc.help})
		if err != nil || result.Version != "1.0.0" || slices.Contains(result.Destination, "stageReference") != tc.supported {
			t.Fatal(result, err)
		}
	}
	timeout := adapter.Fail("timeout", "same_request", "timed out")
	_, err := qualify(caps, "--session-file", probeResult{text: "1.0.0"}, probeResult{err: timeout})
	if !errors.Is(err, timeout) {
		t.Fatalf("collapsed installed executable probe error: %v", err)
	}
}

func TestHistoryCursorTracksUnreturnedItems(t *testing.T) {
	items := []Item{{Type: "userMessage", Text: "first"}, {Type: "agentMessage", Text: "second"}, {Type: "userMessage", Text: "third"}}
	r := Reader{
		Name: "fixture", SourceHome: "test",
		Files: func(context.Context, string) ([]File, error) { return []File{{ID: "selected"}}, nil },
		Load: func(context.Context, File, string) (History, error) {
			return History{Items: items, UpdatedAt: "2026-01-01T00:00:00Z"}, nil
		},
	}
	q := adapter.Request{Op: "read", Selection: "selected", Limit: 1}
	got, err := r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Cursor = got.(adapter.ReadResult).NextCursor
	if q.Cursor == "" {
		t.Fatal("first page is missing its cursor")
	}
	q.Limit = 2
	got, err = r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	last := got.(adapter.ReadResult)
	if last.NextCursor != "" || len(last.Items) != 2 || last.Items[0].Text != "second" || last.Items[1].Text != "third" {
		t.Fatal("wrong final page")
	}
	items[2].Text = "updated"
	if _, err := r.Call(t.Context(), q); err == nil || adapter.Describe(err).Code != "source_changed" {
		t.Fatalf("stale cursor: %v", err)
	}
}

func TestListCursorTracksTitles(t *testing.T) {
	files := []File{{ID: "b", Title: "two"}, {ID: "a", Title: "one"}}
	r := Reader{Name: "fixture", SourceHome: "test", Files: func(context.Context, string) ([]File, error) { return slices.Clone(files), nil }}
	q := adapter.Request{Op: "list", Limit: 1}
	got, err := r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	first := got.(adapter.ListResult)
	if len(first.Entries) != 1 || first.Entries[0].Selection != "a" || first.NextCursor == "" {
		t.Fatal("wrong first page")
	}
	q.Cursor = first.NextCursor
	got, err = r.Call(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	last := got.(adapter.ListResult)
	if len(last.Entries) != 1 || last.Entries[0].Selection != "b" || last.NextCursor != "" {
		t.Fatal("wrong last page")
	}
	files[0].Title = "new"
	if _, err := r.Call(t.Context(), q); err == nil || adapter.Describe(err).Code != "source_changed" {
		t.Fatalf("stale cursor: %v", err)
	}
}

func BenchmarkReadHistoryPage(b *testing.B) {
	text := strings.Repeat("sample line\n", 1024)
	items := make([]Item, 50)
	for i := range items {
		items[i] = Item{Type: "userMessage", Text: text}
	}
	r := Reader{
		Name: "fixture", SourceHome: "test",
		Files: func(context.Context, string) ([]File, error) { return []File{{ID: "selected"}}, nil },
		Load: func(context.Context, File, string) (History, error) {
			return History{Items: items, UpdatedAt: "2026-01-01T00:00:00Z"}, nil
		},
	}
	for _, tc := range []struct {
		name  string
		limit int
	}{{"complete", 50}, {"more", 49}} {
		b.Run(tc.name, func(b *testing.B) {
			q := adapter.Request{Op: "read", Selection: "selected", Limit: tc.limit}
			b.ReportAllocs()
			for b.Loop() {
				got, err := r.Call(b.Context(), q)
				if err != nil {
					b.Fatal(err)
				}
				page := got.(adapter.ReadResult)
				if len(page.Items) != tc.limit || (page.NextCursor == "") != (tc.limit == len(items)) {
					b.Fatal("unexpected page")
				}
			}
		})
	}
}

type countedPage struct{ encodes int }

func (p *countedPage) MarshalJSON() ([]byte, error) {
	p.encodes++
	return []byte("[1,2,3]"), nil
}

func TestPageEncodesOnlyForCursors(t *testing.T) {
	values := &countedPage{}
	w, err := page("fixture", values, 3, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cursor, err := w.next(); err != nil || cursor != "" || values.encodes != 0 {
		t.Fatalf("complete response: cursor %q, encodes %d, err %v", cursor, values.encodes, err)
	}
	// The byte budget forced a shorter page than the item limit.
	w.end = 1
	cursor, err := w.next()
	if err != nil || cursor == "" || values.encodes != 1 {
		t.Fatalf("short page: cursor %q, encodes %d, err %v", cursor, values.encodes, err)
	}
	w, err = page("fixture", values, 3, cursor, 1)
	if err != nil || w.start != 1 || w.end != 2 || values.encodes != 2 {
		t.Fatalf("resume: window %d..%d, encodes %d, err %v", w.start, w.end, values.encodes, err)
	}
	if next, err := w.next(); err != nil || next == "" || next == cursor || values.encodes != 2 {
		t.Fatalf("next page: cursor %q, encodes %d, err %v", next, values.encodes, err)
	}
}
