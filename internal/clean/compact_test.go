package clean

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/openclaw/beam/internal/packet"
)

func compactFixture(n int) Candidate {
	c := candidate()
	for i := range n {
		c.Items = append(c.Items, Item{Type: "userMessage", Text: fmt.Sprintf("task item %d: investigate and verify the parser", i), SpeakerID: fmt.Sprintf("private-speaker-%d", i%2)})
	}
	return c
}

func TestCompactKeepsHeadTailBeforeAutomaticTruncation(t *testing.T) {
	c := compactFixture(500)
	c.Goal = &packet.Goal{Objective: "preserve this exact objective", Status: "active"}
	p, r, err := Build(c, Options{Compact: &CompactOptions{2, 6, 3000}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 9 || !p.Truncated || !r.Truncated || r.CompactedItems != 492 {
		t.Fatalf("wrong compact result: %+v", r)
	}
	for i := 0; i < 2; i++ {
		if p.Items[i].Text != c.Items[i].Text {
			t.Fatal("head lost")
		}
	}
	for i := 0; i < 6; i++ {
		if p.Items[i+3].Text != c.Items[494+i].Text {
			t.Fatal("tail lost")
		}
	}
	summary := p.Items[2]
	if summary.Type != "other" || summary.Speaker != "" || !strings.Contains(summary.Text, "492 middle items omitted") || !strings.Contains(summary.Text, "Not a complete trace") {
		t.Fatal("unlabelled summary")
	}
	if p.Goal == nil || *p.Goal != *c.Goal || p.Version != 3 {
		t.Fatal("goal changed")
	}
	wire, err := packet.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "private-speaker") {
		t.Fatal("speaker identity leaked")
	}
}

func TestCompactKeepsOpeningAtItemLimit(t *testing.T) {
	c := candidate()
	for i := range packet.MaxItems + 1 {
		c.Items = append(c.Items, Item{Type: "userMessage", Text: fmt.Sprint(i)})
	}
	p, r, err := Build(c, Options{Compact: &CompactOptions{100, 99, 256}})
	if err != nil || len(p.Items) != 200 || r.CompactedItems != 2 {
		t.Fatalf("unexpected compact result: %v, %+v", err, r)
	}
	if p.Items[0].Text != "0" || p.Items[99].Text != "99" || p.Items[100].Type != "other" || p.Items[101].Text != "102" || p.Items[199].Text != "200" {
		t.Fatal("compaction dropped a requested opening or closing turn")
	}
}

func TestCompactCleansBeforeSummarizing(t *testing.T) {
	c := compactFixture(20)
	for i := range c.Items {
		c.Items[i].Text += " secret-token person@example.test"
	}
	c.Items[5].Text = "omit-entirely"
	p, r, err := Build(c, Options{OmitItems: []int{6}, RedactLiterals: []string{"secret-token"}, Compact: &CompactOptions{2, 3, 1000}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := packet.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-token", "person@example.test", "omit-entirely"} {
		if strings.Contains(string(wire), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if r.CompactedItems != 14 || r.Omissions != 1 {
		t.Fatalf("wrong counts: %+v", r)
	}
}

func TestCompactBoundaries(t *testing.T) {
	for _, o := range []CompactOptions{{-1, 2, 3000}, {1, -1, 3000}, {199, 1, 3000}, {0, 0, 255}, {0, 0, 6001}} {
		if _, _, err := Build(compactFixture(20), Options{Compact: &o}); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	c := compactFixture(3)
	original, _, err := Build(c, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []CompactOptions{{2, 6, 3000}, {3, 0, 3000}, {0, 3, 3000}} {
		p, r, err := Build(c, Options{Compact: &o})
		if err != nil {
			t.Fatal(err)
		}
		a, _ := packet.Marshal(original)
		b, _ := packet.Marshal(p)
		if string(a) != string(b) || r.CompactedItems != 0 {
			t.Fatal("overlapping selection duplicated or changed items")
		}
	}
	p, r, err := Build(compactFixture(20), Options{Compact: &CompactOptions{0, 0, 256}})
	if err != nil || len(p.Items) != 1 || r.CompactedItems != 20 {
		t.Fatalf("summary-only: %+v %v", r, err)
	}
}

func TestCompactUnicodeAndBudget(t *testing.T) {
	c := compactFixture(20)
	for i := range c.Items {
		c.Items[i].Text = strings.Repeat("😀\\\"", 1000)
	}
	p, _, err := Build(c, Options{Compact: &CompactOptions{0, 0, 256}})
	if err != nil {
		t.Fatal(err)
	}
	if len(utf16.Encode([]rune(p.Items[0].Text))) > 256 {
		t.Fatal("summary exceeded UTF-16 budget")
	}
	c = compactFixture(20)
	for i := range c.Items {
		c.Items[i].Text = strings.Repeat("sample ", packet.MaxItemChars/7)
	}
	if _, _, err := Build(c, Options{Compact: &CompactOptions{8, 8, 3000}}); err == nil || !strings.Contains(err.Error(), "reduce head") {
		t.Fatal("silently dropped retained items", err)
	}
	c = compactFixture(20)
	c.Items[10].Type = "invalid"
	if _, _, err := Build(c, Options{Compact: &CompactOptions{1, 1, 3000}}); err == nil {
		t.Fatal("summary bypassed validation")
	}
}

func TestCompactDoesNotExpandShortTraces(t *testing.T) {
	c := candidate(Item{Type: "other", Text: "a"}, Item{Type: "other", Text: "b"}, Item{Type: "other", Text: "c"})
	original, _, err := Build(c, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p, r, err := Build(c, Options{Compact: &CompactOptions{1, 1, 3000}})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := packet.Marshal(original)
	b, _ := packet.Marshal(p)
	if string(a) != string(b) || r.CompactedItems != 0 || p.Truncated {
		t.Fatal("expanded short trace")
	}
	c = compactFixture(30)
	original, _, err = Build(c, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p, r, err = Build(c, Options{Compact: &CompactOptions{2, 6, 3000}})
	if err != nil {
		t.Fatal(err)
	}
	a, _ = packet.Marshal(original)
	b, _ = packet.Marshal(p)
	if len(b) >= len(a) || r.CompactedItems != 22 {
		t.Fatal("summary did not reduce trace")
	}
}

func TestCompactNeverExpandsEncodedPacket(t *testing.T) {
	for count := 3; count <= 15; count++ {
		for length := 1; length <= 140; length += 3 {
			c := candidate()
			for range count {
				c.Items = append(c.Items, Item{Type: "other", Text: strings.Repeat("word ", length)})
			}
			original, _, err := Build(c, Options{})
			if err != nil {
				t.Fatal(err)
			}
			p, _, err := Build(c, Options{Compact: &CompactOptions{1, 1, 256}})
			if err != nil {
				t.Fatal(err)
			}
			before, _ := packet.Marshal(original)
			after, _ := packet.Marshal(p)
			if len(after) > len(before) {
				t.Fatalf("%d items, %d words: compact expanded %d to %d", count, length, len(before), len(after))
			}
		}
	}
}
