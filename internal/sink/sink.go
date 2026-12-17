package sink

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/openclaw/beam/internal/adapter"
)

// Sink is a bound publication destination. Plan is offline and selects the
// representation and files. Publish verifies delivery under the sink's rules.
type Sink interface {
	Plan(raw []byte, selection Selection) (Plan, error)
	Publish(context.Context, Plan) (Receipt, error)
}

// Runtime options affect only the chosen delivery client, never the plan hash.
type Runtime struct{ HFPython string }

var sinks = map[string]func(string, Runtime) (Sink, error){"hf": openHF}

func Names() []string { return slices.Sorted(maps.Keys(sinks)) }

func Open(target string, runtime Runtime) (Sink, error) {
	kind, destination, ok := strings.Cut(target, ":")
	bind := sinks[kind]
	if !ok || bind == nil {
		return nil, adapter.Fail("unsupported_capability", "never", "choose a sink listed by beam capabilities and use --to SINK:DESTINATION")
	}
	return bind(destination, runtime)
}
