package progress

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// emitter is what both implementations are: the interface the runner declares and Human and
// JSONLines satisfy.
type emitter interface{ Emit(Event) }

// lineRecorder is the one writer of an emitter under test. It records every Write, and notes a
// Write that is not exactly one line and two Writes that overlap.
type lineRecorder struct {
	inFlight atomic.Int32
	overlap  atomic.Bool

	mu     sync.Mutex
	writes []string
}

func (r *lineRecorder) Write(p []byte) (int, error) {
	if r.inFlight.Add(1) > 1 {
		r.overlap.Store(true)
	}
	runtime.Gosched() // give another writer the chance to arrive while this one is inside
	r.mu.Lock()
	r.writes = append(r.writes, string(p))
	r.mu.Unlock()
	r.inFlight.Add(-1)
	return len(p), nil
}

// eventTag finds the name the contract gives each event it emits.
var eventTag = regexp.MustCompile(`g[0-9]{2}-n[0-9]{2}`)

const (
	contractWriters = 16
	contractEvents  = 20
)

// checkEmitterContract runs the contract every Emitter keeps (constitution III, Liskov) and
// returns the problems it found, none when the emitter keeps it:
//
//   - it writes nothing before the first event;
//   - every Emit is one Write of one line, ended by a newline, and two Writes never overlap, with
//     16 goroutines emitting at once (run with -race);
//   - every event is written once, and nothing else is: no extra line, no header, no blank line;
//   - one goroutine's events keep their order.
//
// It returns the lines it read so that a caller can check what is specific to its emitter.
func checkEmitterContract(newEmitter func(io.Writer) emitter) (problems, lines []string) {
	rec := &lineRecorder{}
	em := newEmitter(rec)
	if len(rec.writes) != 0 {
		problems = append(problems, fmt.Sprintf("%d writes before the first event", len(rec.writes)))
	}
	var wg sync.WaitGroup
	for g := 0; g < contractWriters; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < contractEvents; n++ {
				em.Emit(&StepEvent{Step: fmt.Sprintf("g%02d-n%02d", g, n), State: StateStarted})
			}
		}()
	}
	wg.Wait()

	if rec.overlap.Load() {
		problems = append(problems, "two Writes overlapped")
	}
	want := contractWriters * contractEvents
	if len(rec.writes) == 0 {
		return append(problems, "no event was written at all"), nil
	}
	if len(rec.writes) != want {
		problems = append(problems, fmt.Sprintf("%d writes for %d events", len(rec.writes), want))
	}
	next := make(map[int]int) // the next n each goroutine must show
	seen := make(map[string]int)
	for i, w := range rec.writes {
		if !strings.HasSuffix(w, "\n") || strings.Count(w, "\n") != 1 {
			problems = append(problems, fmt.Sprintf("write %d is not exactly one line: %q", i, w))
			continue
		}
		lines = append(lines, strings.TrimSuffix(w, "\n"))
		var g, n int
		tag := eventTag.FindString(w)
		if _, err := fmt.Sscanf(tag, "g%02d-n%02d", &g, &n); err != nil {
			problems = append(problems, fmt.Sprintf("write %d names no event: %q", i, w))
			continue
		}
		seen[tag]++
		if n != next[g] {
			problems = append(problems, fmt.Sprintf("goroutine %d: event %d came when %d was due", g, n, next[g]))
		}
		next[g] = n + 1
	}
	for g := 0; g < contractWriters; g++ {
		for n := 0; n < contractEvents; n++ {
			if c := seen[fmt.Sprintf("g%02d-n%02d", g, n)]; c != 1 {
				problems = append(problems, fmt.Sprintf("event g%02d-n%02d was written %d times", g, n, c))
			}
		}
	}
	return problems, lines
}

// brokenTwoWrites writes the line and its newline separately, so another event can come between
// them. It breaks the contract's one-Write-one-line rule.
type brokenTwoWrites struct{ w io.Writer }

func (b brokenTwoWrites) Emit(e Event) {
	_, _ = io.WriteString(b.w, Line(e))
	_, _ = io.WriteString(b.w, "\n")
}

// brokenDropping loses every seventh event.
type brokenDropping struct {
	w io.Writer
	n atomic.Int32
}

func (b *brokenDropping) Emit(e Event) {
	if b.n.Add(1)%7 == 0 {
		return
	}
	_, _ = io.WriteString(b.w, Line(e)+"\n")
}

// brokenWritingAHeader writes something that is not an event first.
type brokenWritingAHeader struct{ w io.Writer }

func newBrokenWritingAHeader(w io.Writer) emitter {
	_, _ = io.WriteString(w, "# orender-dispatch\n")
	return brokenWritingAHeader{w}
}

func (b brokenWritingAHeader) Emit(e Event) { _, _ = io.WriteString(b.w, Line(e)+"\n") }

func TestTheEmittersKeepTheEmitterContract(t *testing.T) {
	impls := map[string]func(io.Writer) emitter{
		"Human":     func(w io.Writer) emitter { return NewHuman(w) },
		"JSONLines": func(w io.Writer) emitter { return NewJSONLines(w, "run-1", nil) },
	}
	for name, newEmitter := range impls {
		t.Run(name, func(t *testing.T) {
			problems, lines := checkEmitterContract(newEmitter)
			if len(lines) != contractWriters*contractEvents {
				t.Errorf("the contract read %d lines, want %d", len(lines), contractWriters*contractEvents)
			}
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}

// TestTheEmitterContractFailsABrokenEmitter shows the suite fails an emitter that breaks it, so a
// green run of the real emitters means something (constitution III).
func TestTheEmitterContractFailsABrokenEmitter(t *testing.T) {
	broken := map[string]func(io.Writer) emitter{
		"two writes for a line": func(w io.Writer) emitter { return brokenTwoWrites{w} },
		"a lost event":          func(w io.Writer) emitter { return &brokenDropping{w: w} },
		"a header line":         newBrokenWritingAHeader,
		"nothing at all":        func(io.Writer) emitter { return brokenDropping2{} },
	}
	for name, newEmitter := range broken {
		t.Run(name, func(t *testing.T) {
			if problems, _ := checkEmitterContract(newEmitter); len(problems) == 0 {
				t.Error("the contract accepted a broken emitter")
			}
		})
	}
}

// brokenDropping2 writes nothing.
type brokenDropping2 struct{}

func (brokenDropping2) Emit(Event) {}

func TestARecorderSeesWhatItIsGiven(t *testing.T) {
	// The recorder is what the contract stands on: a Write that is not one line must be seen.
	var buf bytes.Buffer
	rec := &lineRecorder{}
	_, _ = rec.Write([]byte("a\n"))
	_, _ = rec.Write([]byte("b"))
	_, _ = buf.WriteString(strings.Join(rec.writes, "|"))
	if buf.String() != "a\n|b" {
		t.Errorf("the recorder holds %q", buf.String())
	}
}
