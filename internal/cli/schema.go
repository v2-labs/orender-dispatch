package cli

import (
	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// schemaCommand is the schema group: progress-events.
func schemaCommand() command {
	return command{
		name:    "schema",
		summary: "Print a published schema",
		sub:     []command{schemaProgressEventsCommand()},
	}
}

// schemaProgressEventsCommand prints the JSON Schema of the progress events: the embedded copy,
// which is the canonical one (contracts/progress-events.md, P-8).
func schemaProgressEventsCommand() command {
	return command{
		name:        "progress-events",
		summary:     "Print the JSON Schema of the progress events that run --progress json writes",
		maxOperands: 0,
		run: func(inv invocation) int {
			return write(inv, "schema progress-events", progress.Schema())
		},
	}
}
