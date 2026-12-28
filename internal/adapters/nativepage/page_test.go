package nativepage

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/adapter"
	"github.com/openclaw/beam/internal/clean"
)

func TestCompleteProjection(t *testing.T) {
	for _, entries := range [][]adapter.Entry{nil, {}, {{Selection: "one", Title: "first"}}} {
		page, next, err := Slice("list", entries, "", 1)
		if err != nil || next != "" || !reflect.DeepEqual(page, entries) {
			t.Fatalf("complete list: %#v, %q, %v", page, next, err)
		}
	}
	items := make([]clean.Item, 50)
	items[49].Text = "last"
	page, next, err := Slice("read", items, "", 0)
	if err != nil || next != "" || !reflect.DeepEqual(page, items) {
		t.Fatalf("default page: %d, %q, %v", len(page), next, err)
	}
	for _, limit := range []int{-1, 201} {
		if _, _, err := Slice("read", []clean.Item{}, "", limit); err == nil || adapter.Describe(err).Code != "invalid_input" {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	if _, _, err := Slice("other", []chan int{nil}, "", 1); err == nil {
		t.Fatal("ignored encoding failure")
	}
}

func TestResumeWithLargerLimit(t *testing.T) {
	entries := []adapter.Entry{{Selection: "one"}, {Selection: "two"}}
	_, cursor, err := Slice("list", entries, "", 1)
	if err != nil || cursor == "" {
		t.Fatalf("first page: %q, %v", cursor, err)
	}
	page, next, err := Slice("list", entries, cursor, 3)
	if err != nil || next != "" || !reflect.DeepEqual(page, entries[1:]) {
		t.Fatalf("last page: %#v, %q, %v", page, next, err)
	}
	entries[1].Title = "edited"
	if _, _, err := Slice("list", entries, cursor, 3); err == nil || adapter.Describe(err).Code != "source_changed" {
		t.Fatalf("accepted changed list: %v", err)
	}
}

func BenchmarkProjectedPage(b *testing.B) {
	items := make([]clean.Item, 50)
	text := strings.Repeat("x", 12<<10)
	for i := range items {
		items[i] = clean.Item{Type: "userMessage", Text: text}
	}
	for _, tc := range []struct {
		name  string
		limit int
	}{{"complete", 50}, {"more", 49}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				page, next, err := Slice("read", items, "", tc.limit)
				if err != nil || len(page) != tc.limit || (next != "") != (tc.limit < len(items)) {
					b.Fatalf("read: %d, %q, %v", len(page), next, err)
				}
				env, err := adapter.Success(adapter.ReadResult{
					Candidate: clean.Candidate{Source: "test", Items: page}, NextCursor: next,
				})
				if err != nil {
					b.Fatal(err)
				}
				if _, err := json.Marshal(env); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
