package progress

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Human writes one readable line per event to a writer. It is safe for concurrent use: a line
// is written whole.
type Human struct {
	mu sync.Mutex
	w  io.Writer
}

// NewHuman returns a human emitter over w.
func NewHuman(w io.Writer) *Human { return &Human{w: w} }

// Emit writes the event's line. A write error is not reported: the run's own result does not
// depend on a log line.
func (h *Human) Emit(e Event) {
	line := Line(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	_, _ = io.WriteString(h.w, line+"\n")
}

// Line is the text of an event, without the newline.
func Line(e Event) string {
	switch e := e.(type) {
	case *RunEvent:
		return runLine(e)
	case *StepEvent:
		return stepLine(e)
	case *TaskEvent:
		return taskLine(e)
	case *WarningEvent:
		return fmt.Sprintf("warning %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("event %T", e)
}

func runLine(e *RunEvent) string {
	if e.State == StateStarted {
		verb := "started"
		if e.Resumed {
			verb = "resumed"
		}
		return fmt.Sprintf("run %s: %s, %s, %s", verb, e.Bundle, plural(e.TasksTotal, "task", "tasks"),
			fmt.Sprintf("%s x %s", plural(e.Processes, "process", "processes"), plural(e.Threads, "thread", "threads")))
	}
	parts := []string{}
	if e.Counts != nil {
		parts = append(parts, fmt.Sprintf("%d succeeded, %d failed, %d cancelled, %d skipped",
			e.Counts.Succeeded, e.Counts.Failed, e.Counts.Cancelled, e.Counts.Skipped))
	}
	if e.DurationMS != nil {
		parts = append(parts, "in "+duration(*e.DurationMS))
	}
	if e.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("exit %d", *e.ExitCode))
	}
	return strings.TrimSuffix("run "+e.State+": "+strings.Join(parts, ", "), ": ")
}

func stepLine(e *StepEvent) string {
	line := fmt.Sprintf("step %s %s", e.Step, e.State)
	if e.State == StateQueued {
		line += fmt.Sprintf(" (%s)", plural(e.TasksTotal, "task", "tasks"))
	}
	if e.Reason != "" {
		line += ": " + e.Reason
	}
	return line
}

func taskLine(e *TaskEvent) string {
	var b strings.Builder
	fmt.Fprintf(&b, "task %s", e.TaskID)
	state := e.State
	if state == StateRetried {
		state = "will retry"
	}
	fmt.Fprintf(&b, " %s", state)
	if len(e.Frames) == 1 && e.State != StateQueued && e.State != StateSkipped {
		fmt.Fprintf(&b, " (frame %d", e.Frames[0])
		if e.Attempt > 0 {
			fmt.Fprintf(&b, ", attempt %d", e.Attempt)
			if e.MaxAttempts > 0 {
				fmt.Fprintf(&b, " of %d", e.MaxAttempts)
			}
		}
		b.WriteString(")")
	} else if e.Attempt > 0 {
		fmt.Fprintf(&b, " (attempt %d", e.Attempt)
		if e.MaxAttempts > 0 {
			fmt.Fprintf(&b, " of %d", e.MaxAttempts)
		}
		b.WriteString(")")
	}
	if r := e.Result; r != nil && e.State != StateSucceeded {
		b.WriteString(": " + resultText(r))
	}
	if e.BackoffMS != nil {
		fmt.Fprintf(&b, ", in %s", duration(*e.BackoffMS))
	}
	if e.Reason != "" {
		b.WriteString(": " + e.Reason)
	}
	return b.String()
}

// resultText describes how an attempt ended: its reason, then what explains it.
func resultText(r *Result) string {
	parts := []string{r.Reason}
	if r.ExitCode != nil && r.Reason != "ok" {
		parts = append(parts, fmt.Sprintf("exit code %d", *r.ExitCode))
	}
	if r.Signal != nil {
		parts = append(parts, "signal "+*r.Signal)
	}
	if r.LauncherExitCode != nil && *r.LauncherExitCode != 0 {
		parts = append(parts, fmt.Sprintf("launcher exit %d", *r.LauncherExitCode))
	}
	if len(r.Files) > 0 {
		parts = append(parts, "files "+strings.Join(r.Files, ", "))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// duration prints milliseconds as seconds with at most one decimal: 1.5s, 2s.
func duration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
