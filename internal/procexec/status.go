package procexec

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrNotFound reports that a program does not exist or is not executable.
var ErrNotFound = errors.New("procexec: program not found")

// Status says how a process ended. ExitCode is the exit status, or -1 when a signal ended the
// process, and then Signal names it. TimedOut is true when the run's own deadline passed and
// the process was killed for it.
type Status struct {
	ExitCode int
	Signal   string
	TimedOut bool
}

// statusOf reads how a finished process ended.
func statusOf(state *os.ProcessState) Status {
	if state == nil {
		return Status{ExitCode: -1}
	}
	if wait, ok := state.Sys().(syscall.WaitStatus); ok && wait.Signaled() {
		return Status{ExitCode: -1, Signal: signalName(wait.Signal())}
	}
	return Status{ExitCode: state.ExitCode()}
}

func signalName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGBUS:
		return "SIGBUS"
	case syscall.SIGFPE:
		return "SIGFPE"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	case syscall.SIGALRM:
		return "SIGALRM"
	case syscall.SIGTERM:
		return "SIGTERM"
	default:
		return fmt.Sprintf("signal %d", int(sig))
	}
}
