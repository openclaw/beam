package clean

import (
	"fmt"
	"strings"
	"testing"

	"github.com/openclaw/beam/internal/packet"
)

func BenchmarkCompactConversation(b *testing.B) {
	c := candidate()
	for i := range 160 {
		c.Items = append(c.Items, Item{Type: "agentMessage", Text: fmt.Sprintf("Step %d. %s", i, strings.Repeat("Review the parser change and verify its exact tests. ", 3))})
	}
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"full", Options{}},
		{"default", Options{Compact: &CompactOptions{DefaultCompactHead, DefaultCompactTail, DefaultSummaryChars}}},
		{"small", Options{Compact: &CompactOptions{1, 3, 1000}}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var p packet.Packet
			var report Report
			var raw []byte
			var err error
			for b.Loop() {
				p, report, err = Build(c, tc.opts)
				if err != nil {
					b.Fatal(err)
				}
				raw, err = report.Marshal(p)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(raw)), "packet-B")
			b.ReportMetric(float64(len(p.Items)), "items")
		})
	}
}
