package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/openclaw/beam/internal/clean"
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
	opts, err := traceOptions(o)
	if err != nil {
		return nil, err
	}
	data, err := traceexport.Marshal(reviewed, opts)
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

// Only copy the transform into a trace. A compact receipt may also contain a
// private output path, the entire packet and a cleaning report.
func traceOptions(o options) (traceexport.Options, error) {
	opts := traceexport.Options{SpeakerLabels: o.values["speaker-labels"] != ""}
	name := o.values["lineage"]
	if name == "" {
		return opts, nil
	}
	if name == "-" {
		return opts, fmt.Errorf("--lineage requires a named compact receipt")
	}
	const limit = packet.MaxBytes + 16*1024
	raw, err := loadInput(name, nil, limit)
	if err != nil {
		return opts, err
	}
	var receipt struct {
		Protocol int  `json:"protocol"`
		OK       bool `json:"ok"`
		Result   struct {
			Transform    packet.Transform `json:"transform"`
			SourceDigest string           `json:"sourceDigest"`
			Digest       string           `json:"digest"`
			Bytes        int              `json:"bytes"`
			Report       clean.Report     `json:"report"`
			Path         string           `json:"path,omitempty"`
			Packet       *packet.Packet   `json:"packet,omitempty"`
		} `json:"result"`
	}
	if err := packet.DecodeClosed(raw, limit, &receipt); err != nil {
		return opts, fmt.Errorf("expected a versioned beam compact --json receipt: %w", err)
	}
	r := receipt.Result
	if receipt.Protocol != 1 || !receipt.OK || r.SourceDigest != r.Transform.InputDigest || r.Digest != r.Transform.OutputDigest {
		return opts, fmt.Errorf("inconsistent compact receipt")
	}
	opts.Transform = &r.Transform
	return opts, nil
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
