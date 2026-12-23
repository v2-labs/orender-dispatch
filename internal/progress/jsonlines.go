package progress

import (
	"io"
	"strconv"
	"sync"
	"time"
)

// Schema identity of every event (contracts/progress-events.md).
const (
	// SchemaName is the value of the schema field of every event.
	SchemaName = "orender-dispatch.progress"
	// SchemaVersion is the value of the version field of every event: the version of the
	// published schema (SemVer: MAJOR breaks, MINOR adds optional fields or values).
	SchemaVersion = "1.0.0"
)

// JSONLines writes the events of a run as JSON Lines: one compact JSON object per line, ended by
// a newline, UTF-8, in the order of the sequence number it gives them. It writes nothing else.
// It is safe for concurrent use: a mutex orders the sequence numbers and the writes together, and
// a line is written whole, with one Write.
type JSONLines struct {
	mu    sync.Mutex
	w     io.Writer
	runID string
	now   func() time.Time
	seq   int
	err   error // the first write error: after it nothing more is written
}

// NewJSONLines returns a JSON Lines emitter over w for the run runID. now stamps each event; nil
// is time.Now.
func NewJSONLines(w io.Writer, runID string, now func() time.Time) *JSONLines {
	if now == nil {
		now = time.Now
	}
	return &JSONLines{w: w, runID: runID, now: now}
}

// Emit writes the event as one line, with the fields every event carries: schema, version, seq,
// time, run_id and kind, then the event's own. A write error is kept (see Err) and nothing is
// written after it: a consumer that went away must not see a stream with a hole in it. An event
// that cannot be encoded is dropped without taking a sequence number.
func (j *JSONLines) Emit(e Event) {
	body, err := marshal(e)
	if err != nil || len(body) < 2 || body[0] != '{' {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.err != nil {
		return
	}
	stamp, err := Time(j.now()).MarshalJSON()
	if err != nil {
		return
	}
	runID, err := marshal(j.runID)
	if err != nil {
		return
	}
	j.seq++
	line := make([]byte, 0, len(body)+160)
	line = append(line, `{"schema":"`+SchemaName+`","version":"`+SchemaVersion+`","seq":`...)
	line = strconv.AppendInt(line, int64(j.seq), 10)
	line = append(line, `,"time":`...)
	line = append(line, stamp...)
	line = append(line, `,"run_id":`...)
	line = append(line, runID...)
	line = append(line, `,"kind":"`+e.Kind()+`"`...)
	if len(body) > 2 { // the event's own fields, after its opening brace
		line = append(line, ',')
	}
	line = append(line, body[1:]...)
	line = append(line, '\n')
	n, err := j.w.Write(line)
	if err == nil && n < len(line) {
		err = io.ErrShortWrite
	}
	j.err = err
}

// Err is the first error a write of an event returned, nil until there is one. It is sticky.
func (j *JSONLines) Err() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err
}
