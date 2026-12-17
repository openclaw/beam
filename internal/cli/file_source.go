package cli

import (
	"bytes"
	"fmt"
	"reflect"
	"unicode/utf8"

	"github.com/openclaw/beam/internal/clean"
	"github.com/openclaw/beam/internal/packet"
)

// Repacking an existing portable selection must retain its source identity. If
// cleaning leaves a current packet unchanged, its reviewed bytes survive too.
func repack(reviewed packet.Reviewed, opts clean.Options) (packet.Packet, []byte, clean.Report, error) {
	p := reviewed.Packet
	c := clean.Candidate{Source: p.Source, Origin: clean.Origin{Adapter: p.Source, SourceHome: "portable", NativeSession: p.BeamID}, Title: p.Title, UpdatedAt: p.UpdatedAt, Completed: p.Completed, SourceModel: p.SourceModel, Goal: p.Goal, Completeness: "complete"}
	if p.Truncated {
		c.Completeness = "partial"
	}
	for _, i := range p.Items {
		c.Items = append(c.Items, clean.Item{Type: i.Type, Text: i.Text, SpeakerID: i.Speaker})
	}
	if reviewed.WireVersion == p.Version {
		opts.ReviewedBytes = len(reviewed.Raw)
	}
	cleaned, report, err := clean.Build(c, opts)
	if err != nil {
		return cleaned, nil, report, err
	}
	cleaned.BeamID = p.BeamID
	cleaned.Version = p.Version
	if reviewed.WireVersion == cleaned.Version && reflect.DeepEqual(cleaned, p) {
		return cleaned, reviewed.Raw, report, nil
	}
	wire, err := report.Marshal(cleaned)
	return cleaned, wire, report, err
}

func stdinSelection(data []byte, opts clean.Options) (packet.Packet, []byte, clean.Report, error) {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		reviewed, err := packet.ReadReviewed(data)
		if err != nil {
			return packet.Packet{}, nil, clean.Report{}, err
		}
		return repack(reviewed, opts)
	}
	if !utf8.Valid(data) {
		return packet.Packet{}, nil, clean.Report{}, fmt.Errorf("stdin requires a Beam packet or UTF-8 text")
	}
	c := clean.Candidate{Source: "file", Origin: clean.Origin{Adapter: "file", SourceHome: "stdin", NativeSession: packet.Digest(data)}, Title: "Selected text", UpdatedAt: "1970-01-01T00:00:00Z", Completeness: "complete", Completed: true, Items: []clean.Item{{Type: "other", Text: string(data)}}}
	p, report, err := clean.Build(c, opts)
	if err != nil {
		return p, nil, report, err
	}
	wire, err := report.Marshal(p)
	return p, wire, report, err
}
