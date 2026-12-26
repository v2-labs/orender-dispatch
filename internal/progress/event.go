package progress

import (
	"bytes"
	"encoding/json"
	"time"
)

// Kinds of event (contracts/progress-events.md).
const (
	KindRun     = "run"
	KindStep    = "step"
	KindTask    = "task"
	KindWarning = "warning"
)

// States of a run, a step and a task. A run has started and one terminal state; a step adds
// queued; a task also has retried, skipped and the reserved progress.
const (
	StateQueued    = "queued"
	StateStarted   = "started"
	StateRetried   = "retried"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
	StateSkipped   = "skipped"
	// StateProgress is the reserved state of a task that reports how far its attempt has come
	// (attempt, fraction 0 to 1). The schema 1.0.0 carries it so that forwarding openRender Spec
	// 067's per-frame progress adds no schema change later. Its detection and forwarding are
	// deferred to v2-labs/orender-dispatch#7: nothing emits it, and no Event type carries a
	// fraction yet.
	StateProgress = "progress"
)

// Codes of a warning event.
const (
	WarnVersionMismatch   = "openrender_version_mismatch"
	WarnVersionUnreadable = "openrender_version_unreadable"
	WarnWindowsPathIgnore = "windows_path_rule_ignored"
	WarnOversubscribed    = "oversubscribed"
)

// Event is a progress event: a *RunEvent, *StepEvent, *TaskEvent or *WarningEvent. The six fields
// every event carries on the wire (schema, version, seq, time, run_id, kind) are written by the
// JSON emitter, which owns the sequence, so an event holds only what its kind says.
type Event interface {
	// Kind is KindRun, KindStep, KindTask or KindWarning.
	Kind() string
}

// Time is a time that is written as RFC 3339 UTC with milliseconds, as the schema asks.
type Time time.Time

// timeLayout is RFC 3339 in UTC with three digits of fraction, as the schema's pattern asks.
const timeLayout = "2006-01-02T15:04:05.000Z"

// MarshalJSON writes the time in UTC with three digits of fraction.
func (t Time) MarshalJSON() ([]byte, error) {
	return marshal(time.Time(t).UTC().Format(timeLayout))
}

// marshal is json.Marshal without HTML escaping: an event's text is written as it is, the way the
// tool's other JSON output is (<, > and & stay themselves). The result has no trailing newline.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Counts are the terminal counts of a run.
type Counts struct {
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
	Skipped   int `json:"skipped"`
}

// RunEvent is a run's start or end.
type RunEvent struct {
	State      string  `json:"state"`
	Bundle     string  `json:"bundle,omitempty"`
	Resumed    bool    `json:"-"` // written by MarshalJSON, on the started event only
	Processes  int     `json:"processes,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	TasksTotal int     `json:"tasks_total,omitempty"`
	Counts     *Counts `json:"counts,omitempty"`
	DurationMS *int64  `json:"duration_ms,omitempty"`
	ExitCode   *int    `json:"exit_code,omitempty"`
}

// MarshalJSON writes the event. The started event always carries resumed (false included),
// processes, threads and tasks_total (0 included); no other state carries them
// (contracts/progress-events.md).
func (e *RunEvent) MarshalJSON() ([]byte, error) {
	type plain RunEvent
	wire := struct {
		*plain
		Resumed    *bool `json:"resumed,omitempty"`
		Processes  *int  `json:"processes,omitempty"`
		Threads    *int  `json:"threads,omitempty"`
		TasksTotal *int  `json:"tasks_total,omitempty"`
	}{plain: (*plain)(e)}
	if e.State == StateStarted {
		wire.Resumed, wire.Processes, wire.Threads, wire.TasksTotal = &e.Resumed, &e.Processes, &e.Threads, &e.TasksTotal
	}
	return marshal(wire)
}

// ReasonUnknown is the reason of a failed or cancelled step whose runner gave none: the schema
// asks for a reason on both states.
const ReasonUnknown = "unknown"

// StepEvent is a change of state of a step.
type StepEvent struct {
	Step       string `json:"step"`
	State      string `json:"state"`
	TasksTotal int    `json:"tasks_total,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// MarshalJSON writes the event. A queued step always carries tasks_total (0 included), and a
// failed or cancelled one always carries a reason: ReasonUnknown when the runner gave none.
func (e *StepEvent) MarshalJSON() ([]byte, error) {
	type plain StepEvent
	copied := plain(*e)
	if (e.State == StateFailed || e.State == StateCancelled) && copied.Reason == "" {
		copied.Reason = ReasonUnknown
	}
	wire := struct {
		*plain
		TasksTotal *int `json:"tasks_total,omitempty"`
	}{plain: &copied}
	if e.State == StateQueued {
		wire.TasksTotal = &e.TasksTotal
	}
	return marshal(wire)
}

// Logs are the paths of an attempt's logs, relative to the run directory.
type Logs struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

// Result is how an attempt ended. ExitCode, Signal and LauncherExitCode are null, not omitted,
// when they do not apply, and Files is an empty array, never null.
type Result struct {
	Reason           string   `json:"reason"`
	ExitCode         *int     `json:"exit_code"`
	Signal           *string  `json:"signal"`
	LauncherExitCode *int     `json:"launcher_exit_code"`
	Files            []string `json:"files"`
	Started          Time     `json:"started"`
	Ended            Time     `json:"ended"`
	DurationMS       int64    `json:"duration_ms"`
}

// TaskEvent is a change of state of a task. Attempt and MaxAttempts are 0 before the first
// attempt starts; Result is nil until an attempt has ended.
type TaskEvent struct {
	Step        string  `json:"step"`
	TaskID      string  `json:"task_id"`
	Frames      []int   `json:"frames"`
	State       string  `json:"state"`
	Attempt     int     `json:"attempt,omitempty"`
	MaxAttempts int     `json:"max_attempts,omitempty"`
	Result      *Result `json:"result,omitempty"`
	BackoffMS   *int64  `json:"backoff_ms,omitempty"`
	Logs        *Logs   `json:"logs,omitempty"`
	Reason      string  `json:"reason,omitempty"`
}

// MarshalJSON writes the event. frames is always an array, empty for a pre-step, never null.
func (e *TaskEvent) MarshalJSON() ([]byte, error) {
	type plain TaskEvent
	c := plain(*e)
	if c.Frames == nil {
		c.Frames = []int{}
	}
	return marshal(c)
}

// WarningEvent is a warning: a machine code, the text a person reads, and details.
type WarningEvent struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details"`
}

// MarshalJSON writes the event. details is always an object, empty when the warning has none.
func (e *WarningEvent) MarshalJSON() ([]byte, error) {
	type plain WarningEvent
	c := plain(*e)
	if c.Details == nil {
		c.Details = map[string]string{}
	}
	return marshal(c)
}

// Kind is the event's kind on the wire: KindRun.
func (*RunEvent) Kind() string { return KindRun }

// Kind is the event's kind on the wire: KindStep.
func (*StepEvent) Kind() string { return KindStep }

// Kind is the event's kind on the wire: KindTask.
func (*TaskEvent) Kind() string { return KindTask }

// Kind is the event's kind on the wire: KindWarning.
func (*WarningEvent) Kind() string { return KindWarning }
