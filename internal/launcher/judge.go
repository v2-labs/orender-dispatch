package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Kind says how a launch ended. Its names use hyphens; the runner's result reasons, which it
// derives from the launcher's exit code, use underscores.
type Kind string

// The kinds of outcome (data-model.md, Outcome).
const (
	KindOK            Kind = "ok"
	KindExit1         Kind = "exit-1"
	KindExit255       Kind = "exit-255"
	KindExitOther     Kind = "exit-other"
	KindSignal        Kind = "signal"
	KindMissingOutput Kind = "missing-output"
	KindEmptyOutput   Kind = "empty-output"
	KindNotFound      Kind = "not-found"
	KindConfig        Kind = "config"
	KindCancelled     Kind = "cancelled"
)

// ExecResult is how a started tool ended: it exited with ExitCode, or, with Exited false, was
// killed by the signal named in Signal.
type ExecResult struct {
	Exited   bool
	ExitCode int
	Signal   string
}

// Outcome is the judgement of a launch.
type Outcome struct {
	Kind Kind
	// ExitCode is the tool's exit status, for the kinds exit-1, exit-255 and exit-other.
	ExitCode int
	// Signal is the name of the signal that killed the tool, for the kind signal.
	Signal string
	// Missing and Empty are the expected outputs that do not exist or have no bytes.
	Missing, Empty []string
	// Subject says what ran, for the message: "frame 4", or the name of a pre-step's output.
	Subject string
	// Detail is the text of a not-found or config outcome.
	Detail string
}

// Judge judges a finished tool run (contracts/launcher.md, step 8), in this order: cancelled, died
// by a signal, exit status 1, exit status 255, another non-zero status, a missing output, an empty
// output, success. The expected outputs are relative to dir.
func Judge(dir string, res ExecResult, cancelled bool, expected []string) Outcome {
	switch {
	case cancelled:
		return Outcome{Kind: KindCancelled}
	case !res.Exited:
		return Outcome{Kind: KindSignal, Signal: res.Signal}
	case res.ExitCode == 1:
		return Outcome{Kind: KindExit1, ExitCode: 1}
	case res.ExitCode == 255:
		return Outcome{Kind: KindExit255, ExitCode: 255}
	case res.ExitCode != 0:
		return Outcome{Kind: KindExitOther, ExitCode: res.ExitCode}
	}
	var missing, empty []string
	for _, name := range expected {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		switch {
		case err != nil || !info.Mode().IsRegular():
			missing = append(missing, name)
		case info.Size() == 0:
			empty = append(empty, name)
		}
	}
	switch {
	case len(missing) > 0:
		return Outcome{Kind: KindMissingOutput, Missing: missing, Empty: empty}
	case len(empty) > 0:
		return Outcome{Kind: KindEmptyOutput, Empty: empty}
	}
	return Outcome{Kind: KindOK}
}

// Code is the exit code of the launcher for the outcome. A kind that is not known is a failure.
func (o Outcome) Code() int {
	switch o.Kind {
	case KindOK:
		return ExitOK
	case KindExit1:
		return ExitExit1
	case KindExit255:
		return ExitExit255
	case KindExitOther:
		return ExitExitOther
	case KindSignal:
		return ExitSignal
	case KindMissingOutput:
		return ExitMissingOutput
	case KindEmptyOutput:
		return ExitEmptyOutput
	case KindNotFound:
		return ExitNotFound
	case KindCancelled:
		return ExitCancelled
	}
	return ExitConfig
}

// resultPrefix starts the last line the launcher prints.
const resultPrefix = "orender-dispatch launch: "

// Line is the line the launcher prints on stderr when it is done: the kind of the outcome, and
// what a person needs to know about it.
func (o Outcome) Line() string {
	what := o.Subject
	if what == "" {
		what = "the task"
	}
	var details string
	switch o.Kind {
	case KindOK:
		details = what
	case KindExit1, KindExit255, KindExitOther:
		details = fmt.Sprintf("%s: the tool exited with status %d", what, o.ExitCode)
	case KindSignal:
		details = fmt.Sprintf("%s: the tool was killed by %s", what, o.Signal)
	case KindMissingOutput:
		details = fmt.Sprintf("%s: %s was not written", what, o.Missing[0])
		if len(o.Missing) > 1 {
			details += fmt.Sprintf(" (%d outputs are missing)", len(o.Missing))
		}
	case KindEmptyOutput:
		details = fmt.Sprintf("%s: %s is empty", what, o.Empty[0])
		if len(o.Empty) > 1 {
			details += fmt.Sprintf(" (%d outputs are empty)", len(o.Empty))
		}
	case KindCancelled:
		details = fmt.Sprintf("%s: stopped on a termination signal", what)
	default:
		details = o.Detail
	}
	return resultPrefix + string(o.Kind) + " " + strings.ReplaceAll(strings.TrimSpace(details), "\n", " ")
}
