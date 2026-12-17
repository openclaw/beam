package cli

import (
	"context"
	"io"

	"github.com/openclaw/beam/internal/adapter"
	"github.com/openclaw/beam/internal/bundle"
	"github.com/openclaw/beam/internal/sink"
)

func sinkCommand(ctx context.Context, cmd string, o options, in io.Reader) (any, error) {
	if err := o.require("to"); err != nil {
		return nil, err
	}
	destination, err := sink.Open(o.values["to"], sink.Runtime{HFPython: o.values["hf-python"]})
	if err != nil {
		return nil, err
	}
	raw, err := loadInput(o.args[0], in, bundle.MaxArchiveBytes)
	if err != nil {
		return nil, err
	}
	if err := matchDigest(o.values["expect-digest"], raw); err != nil {
		return nil, err
	}
	opts, err := traceOptions(o)
	if err != nil {
		return nil, err
	}
	plan, err := destination.Plan(raw, sink.Selection{Trace: opts, Viewer: o.values["viewer"], IncludePacket: o.values["include-packet"] != "", Assets: o.assets})
	if err != nil {
		return nil, err
	}
	if cmd == "sink plan" {
		return plan, nil
	}
	if expected := o.values["expect-plan"]; expected != "" && expected != plan.PlanDigest {
		return nil, adapter.Fail("revision_changed", "never", "sink plan changed; review the destination and selected files again")
	}
	return destination.Publish(ctx, plan)
}
