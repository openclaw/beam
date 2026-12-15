package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestHuggingFaceTraceExport(t *testing.T) {
	c := newCLI(t)
	raw := c.reviewed(t)
	path := filepath.Join(c.dir, "reviewed.jsonl")
	sum := sha256.Sum256(raw)
	digest := fmt.Sprintf("sha256:%x", sum)
	receipt := c.run(t, raw, "export", "-", "--format", "hf", "--out", path, "--expect-digest", digest, "--json")
	var result struct {
		OK     bool
		Result struct {
			Format, SourceDigest string
			FullTrace            bool
		}
	}
	if err := json.Unmarshal(receipt, &result); err != nil || !result.OK ||
		result.Result.Format != "hf" || result.Result.SourceDigest != digest || result.Result.FullTrace {
		t.Fatalf("incorrect receipt: %s, %v", receipt, err)
	}
	jsonl, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stream := c.run(t, raw, "export", "-", "--format", "hf")
	if !bytes.Equal(jsonl, stream) {
		t.Fatal("file and stdout export differ")
	}
	lines := bytes.Split(bytes.TrimSuffix(jsonl, []byte("\n")), []byte("\n"))
	if len(lines) != 4 || jsonl[len(jsonl)-1] != '\n' {
		t.Fatalf("not one header and three messages: %s", jsonl)
	}
	// Decode independently of the serializer's types, using the documented HF fields.
	var header map[string]any
	if err := json.Unmarshal(lines[0], &header); err != nil {
		t.Fatal(err)
	}
	if header["type"] != "session" || header["harness"] != "beam" || header["id"] == "" || header["name"] == "" {
		t.Fatalf("invalid STS header: %s", lines[0])
	}
	for i, line := range lines[1:] {
		var env struct {
			Type    string
			Message struct{ Role, Content string }
		}
		if err := json.Unmarshal(line, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != "message" {
			t.Fatalf("not a message: %s", line)
		}
		switch env.Message.Role {
		case "system", "user", "assistant", "tool":
		default:
			t.Fatalf("invalid role: %s", line)
		}
		if i == 1 && (env.Message.Role != "user" || env.Message.Content != sourceMarker) {
			t.Fatalf("source content changed: %s", line)
		}
	}
	if bytes.Contains(jsonl, []byte(emailMarker)) {
		t.Fatal("export recovered redacted text")
	}
	if _, _, err := c.command(t, raw, "export", "-", "--format", "hf", "--out", path); err == nil {
		t.Fatal("existing export overwritten")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, jsonl) {
		t.Fatal("failed write changed export")
	}
}
