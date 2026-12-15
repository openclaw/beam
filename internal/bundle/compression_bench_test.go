package bundle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Measures complete bundle creation, including file reads and ZIP framing.
// Fixtures are synthetic; no private conversation data is retained.
func BenchmarkBundleCompression(b *testing.B) {
	raw, err := os.ReadFile("../../conformance/packet/example.beam.json")
	if err != nil {
		b.Fatal(err)
	}
	var text strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&text, "step %04d: inspect parser input, preserve quoted newlines, run focused tests; result=%08x\n", i, uint32(i*2654435761))
	}
	note := filepath.Join(b.TempDir(), "build-log.txt")
	if err := os.WriteFile(note, []byte(text.String()), 0600); err != nil {
		b.Fatal(err)
	}
	image := "../../site/beam-cover.webp"
	for _, fixture := range []struct {
		name  string
		paths []string
	}{
		{"text", []string{note}}, {"media", []string{image}}, {"mixed", []string{note, image}},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			stored, _, err := Create(raw, CreateOptions{Paths: fixture.paths, Compression: "store"})
			if err != nil {
				b.Fatal(err)
			}
			for _, mode := range []string{"store", "fast", "best"} {
				b.Run(mode, func(b *testing.B) {
					b.ReportAllocs()
					var blob []byte
					for b.Loop() {
						blob, _, err = Create(raw, CreateOptions{Paths: fixture.paths, Compression: mode})
						if err != nil {
							b.Fatal(err)
						}
					}
					b.ReportMetric(float64(len(blob)), "archive-B")
					b.ReportMetric(100*(1-float64(len(blob))/float64(len(stored))), "saved-percent")
				})
			}
		})
	}
}
