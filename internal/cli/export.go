package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/openclaw/beam/internal/packet"
	"github.com/openclaw/beam/internal/traceexport"
)

func exportCommand(o options, reviewed packet.Reviewed, out io.Writer) (any, error) {
	if err := o.require("format"); err != nil {
		return nil, err
	}
	if o.values["format"] != "hf" {
		return nil, fmt.Errorf("unsupported export format %q; choose hf", o.values["format"])
	}
	path := o.values["out"]
	if o.values["json"] != "" && (path == "" || path == "-") {
		return nil, fmt.Errorf("--json requires --out FILE; omit --json to stream JSONL")
	}
	data, err := traceexport.Marshal(reviewed)
	if err != nil {
		return nil, err
	}
	if path == "" || path == "-" {
		_, err := out.Write(data)
		return nil, err
	}
	if err := saveNewExport(path, data); err != nil {
		return nil, err
	}
	return map[string]any{
		"path": path, "format": "hf", "representation": "visible-conversation", "fullTrace": false,
		"sourceDigest": packet.Digest(reviewed.Raw), "digest": packet.Digest(data), "bytes": len(data),
	}, nil
}

// Export never replaces a reviewed packet, an existing export or a symlink.
func saveNewExport(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	return nil
}
