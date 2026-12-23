package progress

import (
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
)

// Codes of a warning event.
const (
	WarnVersionMismatch   = "openrender_version_mismatch"
	WarnVersionUnreadable = "openrender_version_unreadable"
	WarnWindowsPathIgnore = "windows_path_rule_ignored"
	WarnOversubscribed    = "oversubscribed"
)

// Event is a progress event: a *RunEvent, *StepEvent, *TaskEvent or *WarningEvent. The fields
// every event carries on the wire (schema, version, seq, time, run_id) are written by the JSON
// emitter, which owns the sequence, so an event holds only what its kind says.
type Event interface {
	// Kind is KindRun, KindStep, KindTask or KindWarning.
	Kind() string
}

// Time is a time that is written as RFC 3339 UTC with milliseconds, as the schema asks.
type Time time.Time

// MarshalJSON writes the time in UTC with three digits of fraction.
func (t Time) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Time(t).UTC().Format("2006-01-02T15:04:05.000Z"))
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

// MarshalJSON writes the event. resumed is a field of the started event, always present there
// (false included), and of no other (contracts/progress-events.md).
func (e *RunEvent) MarshalJSON() ([]byte, error) {
	type plain RunEvent
	wire := struct {
		*plain
		Resumed *bool `json:"resumed,omitempty"`
	}{plain: (*plain)(e)}
	if e.State == StateStarted {
		wire.Resumed = &e.Resumed
	}
	return json.Marshal(wire)
}

// StepEvent is a change of state of a step.
type StepEvent struct {
	Step       string `json:"step"`
	State      string `json:"state"`
	TasksTotal int    `json:"tasks_total,omitempty"`
	Reason     string `json:"reason,omitempty"`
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

// WarningEvent is a warning: a machine code, the text a person reads, and details.
type WarningEvent struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

func (*RunEvent) Kind() string     { return KindRun }
func (*StepEvent) Kind() string    { return KindStep }
func (*TaskEvent) Kind() string    { return KindTask }
func (*WarningEvent) Kind() string { return KindWarning }
