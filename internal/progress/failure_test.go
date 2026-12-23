package progress

import (
	"errors"
	"strings"
	"testing"
)

// A step that failed or was cancelled always says why: the schema asks for a reason on both
// states, and a runner that gives none gets ReasonUnknown.
func TestAFailedOrCancelledStepAlwaysCarriesASchemaValidReason(t *testing.T) {
	schema := publishedSchema(t)
	tests := []struct {
		name string
		ev   *StepEvent
		want string // the reason on the wire; "" means there is no reason field
	}{
		{"failed with no reason", &StepEvent{Step: "Render", State: StateFailed}, "unknown"},
		{"cancelled with no reason", &StepEvent{Step: "Render", State: StateCancelled}, "unknown"},
		{"failed with its reason", &StepEvent{Step: "Render", State: StateFailed, Reason: "task-failed"}, "task-failed"},
		{"cancelled with its reason", &StepEvent{Step: "Render", State: StateCancelled, Reason: "user-cancelled"}, "user-cancelled"},
		{"queued carries none", &StepEvent{Step: "Render", State: StateQueued, TasksTotal: 3}, ""},
		{"started carries none", &StepEvent{Step: "Render", State: StateStarted}, ""},
		{"succeeded carries none", &StepEvent{Step: "Render", State: StateSucceeded}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j, buf := newJSON("00112233445566778899aabbccddeeff")
			j.Emit(tc.ev)
			line := strings.TrimSuffix(buf.String(), "\n")
			if err := schema.Validate([]byte(line)); err != nil {
				t.Fatalf("the event is not valid against the published schema: %v\n%s", err, line)
			}
			got, has := decodeLines(t, buf.String())[0]["reason"]
			if tc.want == "" {
				if has {
					t.Errorf("reason = %v, want none", got)
				}
				return
			}
			if got != tc.want {
				t.Errorf("reason = %v, want %q\n%s", got, tc.want, line)
			}
		})
	}
	if ReasonUnknown != "unknown" {
		t.Errorf("ReasonUnknown = %q", ReasonUnknown)
	}
}

// failingWriter fails every write after the first n, with err.
type failingWriter struct {
	n      int
	err    error
	writes []string
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(w.writes) >= w.n {
		return 0, w.err
	}
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func TestTheJSONEmitterKeepsTheFirstWriteErrorAndWritesNothingAfterIt(t *testing.T) {
	first, second := errors.New("write |1: broken pipe"), errors.New("some other failure")
	w := &failingWriter{n: 2, err: first}
	j := NewJSONLines(w, "run", clock)
	if j.Err() != nil {
		t.Fatalf("Err before any write = %v", j.Err())
	}
	for range 2 {
		j.Emit(&StepEvent{Step: "A", State: StateStarted})
	}
	if j.Err() != nil || len(w.writes) != 2 {
		t.Fatalf("after two good writes: Err = %v, writes = %d", j.Err(), len(w.writes))
	}
	j.Emit(&StepEvent{Step: "A", State: StateSucceeded}) // the write that fails
	if !errors.Is(j.Err(), first) {
		t.Fatalf("Err = %v, want the write error", j.Err())
	}
	w.err, w.n = second, 100 // the writer recovers and fails differently: the emitter does not try again
	j.Emit(&StepEvent{Step: "B", State: StateStarted})
	j.Emit(&StepEvent{Step: "B", State: StateSucceeded})
	if len(w.writes) != 2 {
		t.Errorf("%d writes reached the writer after the failure, want none", len(w.writes)-2)
	}
	if !errors.Is(j.Err(), first) || errors.Is(j.Err(), second) {
		t.Errorf("Err = %v, want the first error and only it", j.Err())
	}
}

func TestAShortWriteIsAWriteError(t *testing.T) {
	j := NewJSONLines(shortWriter{}, "run", clock)
	j.Emit(&StepEvent{Step: "A", State: StateStarted})
	if j.Err() == nil {
		t.Fatal("a write that took part of the line left no error")
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }
