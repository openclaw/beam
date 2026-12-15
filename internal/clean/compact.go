package clean

import (
	"encoding/json"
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
	before, _ := json.Marshal(items)
	after, _ := json.Marshal(out)
	// Reserve more than the encoded truncated flag (17 bytes). Retained
	// speaker aliases can only stay the same size or shrink after selection.
	if len(after)+32 >= len(before) {
		return items, speakers, 0
	}
	return out, ids, len(middle)
}
