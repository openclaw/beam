package sink

import (
	"bytes"
	"os"
	"testing"

	"github.com/openclaw/beam/internal/packet"
	"github.com/openclaw/beam/internal/traceexport"
)

func TestViewerPlanBindsPortableBytes(t *testing.T) {
	raw, err := os.ReadFile("../../conformance/packet/example.beam.json")
	if err != nil {
		t.Fatal(err)
	}
	dst := hfDataset{name: "fixture/reviews"}
	plain, err := dst.Plan(raw, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := dst.Plan(raw, Selection{Viewer: "parquet"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 3 || len(plain.Files) != 1 || plan.PlanDigest == plain.PlanDigest {
		t.Fatal("viewer row and manifest must be opt-in and bind the plan digest")
	}
	trace, row, manifest := plan.Files[0], plan.Files[1], plan.Files[2]
	if !bytes.Equal(trace.data, plain.Files[0].data) || row.Path != "viewer/36ec6acb58fd301a307ede0ba569fdab6c74da45c959ad4b801fc1141a514078.parquet" {
		t.Fatalf("changed STS bytes or trace-owned path: %s", row.Path)
	}
	// Replays use this exact encoding across OSes and releases. A writer
	// upgrade that changes this vector needs a compatibility decision.
	if row.Digest != "sha256:586f2e864076a4ae3aee10174f9be177d64fc342b887eb2d72c487bfa354aa3a" ||
		row.Digest != packet.Digest(row.data) || row.Bytes != len(row.data) ||
		manifest.Digest != plan.PlanDigest || !bytes.Contains(manifest.data, []byte(row.Digest)) {
		t.Fatalf("viewer bytes or manifest changed: %s", row.Digest)
	}
	labelled, err := dst.Plan(raw, Selection{Viewer: "parquet", Trace: traceexport.Options{SpeakerLabels: true}})
	if err != nil || labelled.Files[1].Path == row.Path {
		t.Fatal("separately reviewed speaker labels must produce a distinct trace and row", err)
	}
	if _, err := dst.Plan(raw, Selection{Viewer: "csv"}); err == nil {
		t.Fatal("unrecognized viewer was accepted")
	}
}
