package cli

import (
	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runner"
)

// The values of run's --progress option.
const (
	progressHuman = "human"
	progressJSON  = "json"
)

// newEmitter is where the events of a run go. human writes the text of each event to stderr;
// json writes it as one JSON line on stdout and the text still goes to stderr, so the two
// streams never mix (FR-041, contracts/progress-events.md "Transport"). The runner writes every
// event to the one emitter this returns.
func newEmitter(mode string, inv invocation, deps Deps, runID string) runner.Emitter {
	human := progress.NewHuman(inv.streams.Err)
	if mode != progressJSON {
		return human
	}
	return emitters{progress.NewJSONLines(inv.streams.Out, runID, deps.Now), human}
}

// emitters gives each event to every emitter in turn.
type emitters []runner.Emitter

// Emit gives the event to each emitter, in order.
func (all emitters) Emit(e progress.Event) {
	for _, em := range all {
		em.Emit(e)
	}
}

// Err is the first error one of the emitters reported, nil when none did. The runner cancels the
// run on it.
func (all emitters) Err() error {
	for _, em := range all {
		if f, ok := em.(interface{ Err() error }); ok {
			if err := f.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}
