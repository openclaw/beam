package sink

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/openclaw/beam/internal/adapter"
)

//go:embed hf.py
var hfHelper string

// Receipts point at a commit even when the branch advances after publication.
type Receipt struct {
	ViewerURL string `json:"viewerUrl"`
	Plan
	Revision    string `json:"revision"`
	Disposition string `json:"disposition"`
	URL         string `json:"url"`
}

func hfPython(selected string) string {
	if selected != "" {
		return selected
	}
	// A standalone hf installation can have its own Python and SDK outside PATH.
	if hf, err := exec.LookPath("hf"); err == nil {
		if runtime.GOOS == "windows" {
			python := filepath.Join(filepath.Dir(hf), "python.exe")
			if info, err := os.Stat(python); err == nil && info.Mode().IsRegular() {
				return python
			}
		} else if f, err := os.Open(hf); err == nil {
			defer f.Close()
			first, _ := bufio.NewReader(io.LimitReader(f, 512)).ReadString('\n')
			python, ok := strings.CutPrefix(strings.TrimSpace(first), "#!")
			if ok && filepath.IsAbs(python) && strings.HasPrefix(filepath.Base(python), "python") {
				return python
			}
		}
	}
	if runtime.GOOS == "windows" {
		return "python"
	}
	return "python3"
}

var revisionSyntax = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (h hfDataset) Publish(ctx context.Context, plan Plan) (Receipt, error) {
	if plan.Sink != "hf" || plan.Destination != h.name || len(plan.Files) == 0 {
		return Receipt{}, adapter.Fail("revision_changed", "never", "sink plan does not match its destination")
	}
	path, err := exec.LookPath(hfPython(h.python))
	if err != nil {
		return Receipt{}, adapter.Fail("not_installed", "never", "install Python with huggingface_hub or choose --hf-python")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	meta, err := json.Marshal(plan)
	if err != nil {
		return Receipt{}, err
	}
	readers := []io.Reader{bytes.NewReader(append(meta, '\n'))}
	for _, file := range plan.Files {
		readers = append(readers, bytes.NewReader(file.data))
	}
	cmd := exec.CommandContext(ctx, path, "-I", "-B", "-c", hfHelper)
	cmd.Stdin = io.MultiReader(readers...)
	out, err := cmd.Output()
	if err != nil {
		return Receipt{}, adapter.Fail("needs_reconciliation", "after_reconcile", "HF helper stopped; retry the same reviewed plan to check the destination")
	}
	var reply struct{ Revision, Disposition, Error string }
	if json.Unmarshal(out, &reply) != nil {
		return Receipt{}, adapter.Fail("needs_reconciliation", "after_reconcile", "invalid HF acknowledgement; retry the same reviewed plan")
	}
	if reply.Error != "" {
		messages := map[string]string{
			"forbidden":               "select an accessible private Dataset and verify HF write permissions",
			"authentication_required": "run hf auth login with a credential for this Dataset",
			"unavailable":             "select an existing accessible private HF Dataset",
			"not_installed":           "install huggingface_hub or select its interpreter with --hf-python",
			"conflict":                "a remote file differs from the reviewed bytes",
			"needs_reconciliation":    "the Dataset changed during publication; retry the same reviewed plan",
			"source_changed":          "reviewed bytes changed; generate the sink plan again",
			"unsupported_version":     "the sink requires the official HF endpoint and Dataset revision metadata",
			"invalid_input":           "the Hub rejected this publication",
			"rate_limited":            "the Hub rate limit was reached; retry the same plan",
			"transport_failure":       "the Hub could not be reached; retry the same plan",
		}
		message, ok := messages[reply.Error]
		if !ok {
			return Receipt{}, adapter.Fail("needs_reconciliation", "after_reconcile", "unrecognized HF response; retry the same reviewed plan")
		}
		retry := "never"
		switch reply.Error {
		case "rate_limited", "transport_failure":
			retry = "same_request"
		case "needs_reconciliation":
			retry = "after_reconcile"
		}
		return Receipt{}, adapter.Fail(reply.Error, retry, message)
	}
	if !revisionSyntax.MatchString(reply.Revision) || (reply.Disposition != "published" && reply.Disposition != "unchanged" && reply.Disposition != "reconciled") {
		return Receipt{}, adapter.Fail("needs_reconciliation", "after_reconcile", "incomplete HF acknowledgement; retry the same reviewed plan")
	}
	base := "https://huggingface.co/datasets/" + plan.Destination
	return Receipt{
		Plan: plan, Revision: reply.Revision, Disposition: reply.Disposition,
		URL:       base + "/blob/" + reply.Revision + "/" + plan.Files[0].Path,
		ViewerURL: base + "/viewer",
	}, nil
}
