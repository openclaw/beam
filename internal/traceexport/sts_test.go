package traceexport

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/packet"
)

func fixture() packet.Packet {
	return packet.Packet{
		Version: 2, BeamID: strings.Repeat("a", 32), Source: "codex",
		Title: "A reviewed session", UpdatedAt: "2026-12-15T05:00:00Z", Completed: true,
		SourceModel: &packet.Model{Provider: "openai", Model: "test-model"},
		Items: []packet.Item{
			{Type: "userMessage", Text: "a newline\nand a quote \" with café 🦊", Speaker: "p1"},
			{Type: "agentMessage", Text: "<script>not markup</script>"},
			{Type: "other", Text: "Partial historical context"},
		},
	}
}

func encode(t *testing.T, p packet.Packet) []byte {
	t.Helper()
	b, err := packet.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func exportReviewed(t *testing.T, raw []byte) []byte {
	t.Helper()
	reviewed, err := packet.ReadReviewed(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Marshal(reviewed, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func decode(t *testing.T, b []byte) (session, []envelope) {
	t.Helper()
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Fatal("JSONL must end with a newline")
	}
	lines := bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))
	var s session
	if err := json.Unmarshal(lines[0], &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "session" || s.Harness != "beam" || s.ID == "" || s.Name == "" {
		t.Fatalf("invalid STS header: %+v", s)
	}
	var messages []envelope
	for _, line := range lines[1:] {
		var m envelope
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m.Type != "message" {
			t.Fatalf("invalid envelope: %+v", m)
		}
		switch m.Message.Role {
		case "user", "assistant", "system", "tool":
		default:
			t.Fatalf("invalid STS role: %s", m.Message.Role)
		}
		messages = append(messages, m)
	}
	return s, messages
}

func TestSTSRetainsReviewedContentAndProvenance(t *testing.T) {
	p := fixture()
	raw := encode(t, p)
	b := exportReviewed(t, raw)
	s, messages := decode(t, b)
	if s.Beam.SourceDigest != packet.Digest(raw) || s.Beam.SourceID != p.BeamID ||
		s.Beam.Source != p.Source || s.Beam.UpdatedAt != p.UpdatedAt ||
		s.Beam.PacketVersion != 2 || !s.Beam.Completed || s.Beam.Truncated ||
		s.Beam.Representation != "visible-conversation" || s.Beam.FullTrace {
		t.Fatalf("incorrect provenance: %+v", s.Beam)
	}
	if s.Beam.SourceModel == nil || *s.Beam.SourceModel != *p.SourceModel {
		t.Fatal("lost session model hint")
	}
	if len(messages) != len(p.Items)+1 || messages[0].Message.Role != "system" ||
		!strings.Contains(messages[0].Message.Content, "not a full execution trace") {
		t.Fatalf("missing visible projection notice: %+v", messages)
	}
	for i, src := range p.Items {
		m := messages[i+1].Message
		want := src.Text
		if src.Type == "other" {
			want = "[Beam historical context; not an original system instruction]\n" + want
		}
		if m.Content != want || s.Beam.Items[i].Type != src.Type ||
			s.Beam.Items[i].MessageIndex != i+2 || s.Beam.Items[i].Speaker != src.Speaker {
			t.Fatalf("item %d changed: %+v %+v", i, m, s.Beam.Items[i])
		}
	}
	if messages[1].Message.Role != "user" || messages[2].Message.Role != "assistant" || messages[3].Message.Role != "system" {
		t.Fatal("incorrect role projection")
	}
	// Model hints and session update time must not become invented turn data.
	for _, field := range []string{`"timestamp"`, `"model"`, `"toolCalls"`, `"reasoningContent"`} {
		for _, line := range bytes.Split(b, []byte("\n"))[1:] {
			if bytes.Contains(line, []byte(field)) {
				t.Fatalf("invented message field %s: %s", field, line)
			}
		}
	}
}

func TestSTSGoalAndTruncationAreVisible(t *testing.T) {
	p := fixture()
	p.Version, p.Truncated = 3, true
	budget := int64(10000)
	p.Goal = &packet.Goal{Objective: "Finish the fixture", Status: "paused", TokenBudget: &budget, TokensUsed: 300}
	b := exportReviewed(t, encode(t, p))
	s, messages := decode(t, b)
	if s.Beam.Goal == nil || s.Beam.Goal.Objective != p.Goal.Objective ||
		s.Beam.Goal.TokensUsed != 300 || *s.Beam.Goal.TokenBudget != budget ||
		!s.Beam.Truncated || s.Beam.PacketVersion != 3 {
		t.Fatalf("lost goal or partial status: %+v", s.Beam)
	}
	for _, text := range []string{"marked truncated", "not an instruction to start work", p.Goal.ReferenceText()} {
		if !strings.Contains(messages[0].Message.Content, text) {
			t.Fatalf("missing visible metadata %q", text)
		}
	}
}

func TestSTSStableSnapshotIdentity(t *testing.T) {
	p := fixture()
	raw := encode(t, p)
	a := exportReviewed(t, raw)
	b := exportReviewed(t, raw)
	if !bytes.Equal(a, b) {
		t.Fatal("same reviewed bytes must yield identical output")
	}
	p.Truncated = true
	c := exportReviewed(t, encode(t, p))
	sa, _ := decode(t, a)
	sc, _ := decode(t, c)
	if sa.ID == sc.ID || sa.Beam.SourceID != sc.Beam.SourceID {
		t.Fatal("derived snapshot must have new ID but same source identity")
	}
}

func TestSTSLegacyPacket(t *testing.T) {
	p := fixture()
	raw, err := packet.Projection(p, 1)
	if err != nil {
		t.Fatal(err)
	}
	b := exportReviewed(t, raw)
	s, messages := decode(t, b)
	if s.Beam.PacketVersion != 1 || s.Beam.SourceDigest != packet.Digest(raw) || len(messages) != 4 {
		t.Fatalf("incorrect legacy projection: %+v", s.Beam)
	}
}

func TestSTSDoesNotSilentlyCleanOrCompact(t *testing.T) {
	p := fixture()
	p.Items[0].Text = "/home/fixture/private.txt keep this reviewed text"
	p.Items = append(p.Items, packet.Item{Type: "agentMessage", Text: "the final item"})
	b := exportReviewed(t, encode(t, p))
	_, messages := decode(t, b)
	if len(messages) != 5 || messages[1].Message.Content != p.Items[0].Text ||
		messages[4].Message.Content != "the final item" {
		t.Fatal("export changed reviewed selection")
	}
}

func TestSTSUnicodeLineBoundaries(t *testing.T) {
	p := fixture()
	content := "literal " + `\u0085` + " and separators \u0085\u2028\u2029\r\n🦊"
	p.Title, p.Items[0].Text = content, content
	raw := exportReviewed(t, encode(t, p))
	header, messages := decode(t, raw)
	if bytes.Contains(raw, []byte("\u0085")) || header.Name != content || messages[1].Message.Content != content {
		t.Fatal("Unicode separators split a record or changed the reviewed text")
	}
}
