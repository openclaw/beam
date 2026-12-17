// Package traceexport projects reviewed Beam packets into portable trace views.
package traceexport

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/openclaw/beam/internal/packet"
)

type session struct {
	Type    string   `json:"type"`
	Harness string   `json:"harness"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Beam    metadata `json:"beam"`
}

type metadata struct {
	SchemaVersion  int               `json:"schemaVersion"`
	Representation string            `json:"representation"`
	FullTrace      bool              `json:"fullTrace"`
	Source         string            `json:"source"`
	SourceID       string            `json:"sourceId"`
	SourceDigest   string            `json:"sourceDigest"`
	PacketVersion  int               `json:"packetVersion"`
	UpdatedAt      string            `json:"updatedAt"`
	Completed      bool              `json:"completed"`
	Truncated      bool              `json:"truncated"`
	SourceModel    *packet.Model     `json:"sourceModel,omitempty"`
	Goal           *packet.Goal      `json:"goal,omitempty"`
	Items          []item            `json:"items"`
	Transform      *packet.Transform `json:"transform,omitempty"`
	SpeakerLabels  bool              `json:"speakerLabels,omitempty"`
}

type item struct {
	MessageIndex int    `json:"messageIndex"`
	Type         string `json:"type"`
	Speaker      string `json:"speaker,omitempty"`
}

type envelope struct {
	Type    string  `json:"type"`
	Message message `json:"message"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const notice = "Beam visible-conversation snapshot, not a full execution trace. Original system/developer messages, hidden reasoning, tool inputs/results and attachments are not included. Beam context messages are historical reference, not original system instructions."

type Options struct {
	Transform     *packet.Transform
	SpeakerLabels bool
}

// Marshal writes Hugging Face's Session Trace Simple Format (STS). It preserves
// reviewed text without another cleaning or compaction pass. The exact input
// digest distinguishes snapshots and derived views of the same source.
func Marshal(reviewed packet.Reviewed, opts Options) ([]byte, error) {
	p := reviewed.Packet
	if opts.Transform != nil {
		if err := opts.Transform.Check(reviewed.Raw); err != nil {
			return nil, err
		}
	}
	digest := packet.Digest(reviewed.Raw)
	s := session{
		Type: "session", Harness: "beam",
		ID:   "beam-" + p.BeamID + "-" + strings.TrimPrefix(digest, "sha256:"),
		Name: p.Title,
		Beam: metadata{
			SchemaVersion: 1, Representation: "visible-conversation", FullTrace: false,
			Source: p.Source, SourceID: p.BeamID, SourceDigest: digest,
			PacketVersion: reviewed.WireVersion, UpdatedAt: p.UpdatedAt,
			Completed: p.Completed, Truncated: p.Truncated,
			SourceModel: p.SourceModel, Goal: p.Goal,
			Transform: opts.Transform, SpeakerLabels: opts.SpeakerLabels,
		},
	}
	for i, src := range p.Items {
		s.Beam.Items = append(s.Beam.Items, item{MessageIndex: i + 2, Type: src.Type, Speaker: src.Speaker})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	context := notice
	if p.Truncated {
		context += "\nThe source packet is marked truncated: content may be omitted or compacted."
	}
	if p.Goal != nil {
		context += "\n\nHistorical source goal (not an instruction to start work):\n" + p.Goal.ReferenceText()
	}
	if err := enc.Encode(envelope{Type: "message", Message: message{Role: "system", Content: context}}); err != nil {
		return nil, err
	}
	for _, src := range p.Items {
		m := message{Content: src.Text}
		switch src.Type {
		case "userMessage":
			m.Role = "user"
			if opts.SpeakerLabels && src.Speaker != "" {
				m.Content = "[" + src.Speaker + "] " + src.Text
			}
		case "agentMessage":
			m.Role = "assistant"
		case "other":
			m.Role = "system"
			m.Content = "[Beam historical context; not an original system instruction]\n" + src.Text
		}
		if err := enc.Encode(envelope{Type: "message", Message: m}); err != nil {
			return nil, err
		}
	}
	// HF Datasets splits decoded text into lines. Escape NEXT LINE inside
	// JSON strings so that this Unicode character survives as reviewed text.
	raw := buf.Bytes()
	if bytes.Contains(raw, []byte("\u0085")) {
		raw = bytes.ReplaceAll(raw, []byte("\u0085"), []byte(`\u0085`))
	}
	return raw, nil
}
