package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/openclaw/beam/internal/bundle"
	"github.com/openclaw/beam/internal/packet"
	"github.com/openclaw/beam/internal/sink"
)

func TestSinkPlanSelectedArtifacts(t *testing.T) {
	raw := compactInput(t)
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "selected.txt"), filepath.Join(dir, "unselected.txt")}
	for i, name := range paths {
		if err := os.WriteFile(name, []byte([]string{"reviewed content", "other private content"}[i]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive, info, err := bundle.Create(raw, bundle.CreateOptions{Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"sink", "plan", "-", "--to", "hf:fixture/reviews", "--json"}
	plan := func(flags ...string) sink.Plan {
		t.Helper()
		out := runBundleCLI(t, string(archive), append(append([]string{}, base...), flags...)...)
		var env struct {
			Result sink.Plan
			OK     bool
		}
		if json.Unmarshal(out, &env) != nil || !env.OK || bytes.Contains(out, []byte("other private content")) || bytes.Contains(out, []byte("unselected.txt")) {
			t.Fatalf("invalid plan %s", out)
		}
		return env.Result
	}
	plain := plan()
	if len(plain.Files) != 1 || plain.Sink != "hf" || plain.Format != "hf-sts" || plain.InputDigest != packet.Digest(archive) || plain.PacketDigest != packet.Digest(raw) {
		t.Fatal(plain)
	}
	file := info.Manifest.Assets[0]
	rich := plan("--include-packet", "--asset", file.Path)
	if rich.PlanDigest == plain.PlanDigest || len(rich.Files) != 4 || rich.Files[1].Digest != packet.Digest(raw) || rich.Files[2].Name != file.Name || rich.Files[2].Digest != file.Digest || rich.Files[3].Digest != rich.PlanDigest {
		t.Fatal(rich)
	}
	if other := plan("--asset", file.Path, "--include-packet"); other.PlanDigest != rich.PlanDigest {
		t.Fatal("order changed plan")
	}
	for _, bad := range [][]string{{"--asset", "selected.txt"}, {"--asset", file.Path, "--asset", file.Path}} {
		if code, _, _ := invoke(t, App{}, string(archive), append(append([]string{}, base...), bad...)...); code == 0 {
			t.Fatal("accepted", bad)
		}
	}
	code, out, _ := invoke(t, App{}, string(archive), "sink", "publish", "-", "--to", "hf:fixture/reviews", "--expect-plan", rich.PlanDigest, "--hf-python", filepath.Join(dir, "absent"), "--json")
	if code != 5 || !bytes.Contains(out, []byte("revision_changed")) {
		t.Fatalf("changed plan %d %s", code, out)
	}
	if code, _, _ := invoke(t, App{}, string(raw), "sink", "publish", "-", "--to", "hf:fixture/reviews", "--hf-python", filepath.Join(dir, "absent")); code != 3 {
		t.Fatalf("missing SDK interpreter: %d", code)
	}
	for _, target := range []string{"otel:fixture/reviews", "hf:../repo", "hf:https://fixture/reviews", "hf:fixture/reviews/extra"} {
		if code, _, _ := invoke(t, App{}, string(raw), "sink", "plan", "-", "--to", target); code == 0 {
			t.Fatal("accepted", target)
		}
	}
}
