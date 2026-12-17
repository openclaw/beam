package clean

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/openclaw/beam/internal/packet"
)

const (
	DefaultCompactHead  = 2
	DefaultCompactTail  = 6
	DefaultSummaryChars = 3000
)

type CompactOptions struct {
	Head         int
	Tail         int
	SummaryChars int
}

func (o CompactOptions) Validate() error {
	if o.Head < 0 || o.Tail < 0 || o.Head > packet.MaxItems-1 || o.Tail > packet.MaxItems-1-o.Head {
		return errors.New("compact head and tail must be nonnegative and total at most 199")
	}
	if o.SummaryChars < 256 || o.SummaryChars > packet.MaxItemChars {
		return errors.New("compact summary must contain 256 to 6000 UTF-16 units")
	}
	return nil
}

// compactItems only sees cleaned text. The summary quotes evenly spaced
// excerpts, not model-generated assertions, and never includes speaker IDs.
func compactItems(items []packet.Item, speakers []string, o CompactOptions) ([]packet.Item, []string, int) {
	if len(items) <= o.Head+o.Tail {
		return items, speakers, 0
	}
	middle := items[o.Head : len(items)-o.Tail]
	middleBytes := 0
	for _, item := range middle {
		middleBytes += len(item.Text)
	}
	budget := min(o.SummaryChars, max(192, middleBytes/3))
	samples := min(len(middle), 16, max(1, (budget-120)/160))
	header := fmt.Sprintf("Beam compact summary: %d middle items omitted; %d sampled excerpts follow. Not a complete trace.", len(middle), samples)
	perSample := (budget - len(header) - 1) / samples
	var summary strings.Builder
	summary.WriteString(header)
	for i := range samples {
		index := 0
		if samples > 1 {
			index = i * (len(middle) - 1) / (samples - 1)
		}
		item := middle[index]
		text := strings.Join(strings.Fields(item.Text), " ")
		prefix := fmt.Sprintf("\n[%s, middle item %d] ", item.Type, index+1)
		// Quote before clipping so quotes, escapes and supplementary characters
		// all count towards the actual summary budget.
		quote := strconv.Quote(text)
		clipped := packet.Clip(quote, max(0, perSample-len(prefix)-3))
		if clipped != quote {
			clipped += "..."
		}
		summary.WriteString(prefix)
		summary.WriteString(clipped)
	}
	text := packet.Clip(summary.String(), budget)
	out := make([]packet.Item, 0, o.Head+o.Tail+1)
	out = append(out, items[:o.Head]...)
	out = append(out, packet.Item{Type: "other", Text: text})
	out = append(out, items[len(items)-o.Tail:]...)
	ids := make([]string, 0, len(out))
	ids = append(ids, speakers[:o.Head]...)
	ids = append(ids, "")
	ids = append(ids, speakers[len(speakers)-o.Tail:]...)
	return out, ids, len(middle)
}

// Marshal encodes the cleaned packet with the same byte budget used to
// select its summary. Ordinary and already-small encodings keep their bytes.
func (r Report) Marshal(p packet.Packet) ([]byte, error) {
	if r.compactBudget > 0 {
		return packet.MarshalForSize(p, r.compactBudget-1)
	}
	return packet.Marshal(p)
}

func compactPacket(full packet.Packet, speakers []string, opts Options, report Report) (packet.Packet, Report, error) {
	candidate := full
	items, keptSpeakers, omitted := compactItems(full.Items, speakers, *opts.Compact)
	candidate.Items = items
	candidate.Truncated = full.Truncated || omitted > 0
	assignSpeakers(candidate.Items, keptSpeakers)

	// A source outside either wire limit must use the selected head and tail.
	// Otherwise compare complete packets, including aliases and metadata.
	if omitted > 0 && len(full.Items) <= packet.MaxItems {
		assignSpeakers(full.Items, speakers)
		baseline, err := packet.Marshal(full)
		if err != nil && err != packet.ErrTooLarge {
			return packet.Packet{}, report, err
		}
		report.compactBudget = len(baseline)
		if report.compactBudget > 0 && opts.ReviewedBytes > 0 {
			report.compactBudget = min(report.compactBudget, opts.ReviewedBytes)
		}
	}
	if omitted == 0 {
		report.compactBudget = opts.ReviewedBytes
	}
	raw, err := report.Marshal(candidate)
	if omitted > 0 && report.compactBudget > 0 && (err == packet.ErrTooLarge || len(raw) >= report.compactBudget) {
		report.compactBudget = opts.ReviewedBytes
		return full, report, nil
	}
	if err == packet.ErrTooLarge {
		err = errors.New("compact selection exceeds packet byte limit; reduce head, tail, or summary size")
	}
	if err != nil {
		return packet.Packet{}, report, err
	}
	report.CompactedItems = omitted
	report.Truncated = candidate.Truncated
	return candidate, report, nil
}
