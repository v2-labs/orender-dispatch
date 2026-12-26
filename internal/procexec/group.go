package procexec

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// groupPoll is how often Terminate looks at whether the process group has emptied.
const groupPoll = 10 * time.Millisecond

// StartSpec describes a process to start with Start. Argv[0] is the program: a name is looked up
// on the PATH of Env (never on the PATH of this process) and a name with a slash is used as
// written. Env is exactly the environment of the process, so a nil Env gives it none. Dir is its
// working directory ("" for this process's). Stdout and Stderr receive its output; a nil one is
// /dev/null, and an *os.File is connected to the process directly, with no copy through this
// process. The standard input is always /dev/null. A process starts in a process group of its
// own, unless SharedGroup is set: then it stays in the caller's group, and signals reach only
// that process.
type StartSpec struct {
	Argv        []string
	Env         []string
	Dir         string
	Stdout      io.Writer
	Stderr      io.Writer
	SharedGroup bool
}

// Process is a started process. One goroutine, owned by the Process, waits for it, so that the
// process is always reaped and every Wait gives the same answer.
type Process struct {
	pid      int
	ownGroup bool
	done     chan struct{}

	// status and err are written once, before done is closed, and read only after it.
	status Status
	err    error
}

// Start starts the process of spec without a shell. A program that is not found is an error
// wrapping ErrNotFound, and nothing is started.
func Start(spec StartSpec) (*Process, error) {
	if len(spec.Argv) == 0 {
		return nil, errors.New("procexec: the argument vector is empty")
	}
	env := spec.Env
	if env == nil {
		env = []string{}
	}
	path, err := resolve(spec.Argv[0], env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path)
	cmd.Args = spec.Argv
	cmd.Env = env
	cmd.Dir = spec.Dir
	cmd.Stdout, cmd.Stderr = spec.Stdout, spec.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: !spec.SharedGroup}
	cmd.WaitDelay = waitDelay
	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		return nil, fmt.Errorf("procexec: starting %s: %w", spec.Argv[0], err)
	}
	p := &Process{pid: cmd.Process.Pid, ownGroup: !spec.SharedGroup, done: make(chan struct{})}
	go p.reap(cmd)
	return p, nil
}

// reap waits for the process and records how it ended.
func (p *Process) reap(cmd *exec.Cmd) {
	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	p.status = statusOf(cmd.ProcessState)
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		p.err = fmt.Errorf("procexec: waiting for %s: %w", cmd.Args[0], waitErr)
	}
	close(p.done)
}

// Pid returns the process id.
func (p *Process) Pid() int { return p.pid }

// Signal sends sig to the process group of a process that has a group of its own, and to the
// process alone otherwise. A group or process that is already gone is not an error. sig must be
// a syscall.Signal, such as the ones TerminationSignals returns.
func (p *Process) Signal(sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return fmt.Errorf("procexec: %v is not a system signal", sig)
	}
	target := p.pid
	if p.ownGroup {
		target = -p.pid
	}
	if err := syscall.Kill(target, s); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("procexec: signalling %d: %w", target, err)
	}
	return nil
}

// Wait waits for the process to end and reports how. It may be called any number of times, from
// any goroutine, and always gives the same answer. The error is not nil only when the wait itself
// failed: a non-zero exit and death by a signal are in the Status.
func (p *Process) Wait() (Status, error) {
	<-p.done
	return p.status, p.err
}

// Terminate stops the process: it sends SIGTERM and gives it, and for a process with a group of
// its own every other process of the group, grace to end. Only if something is still alive when
// grace has passed does it send SIGKILL. It returns when the process, and its group, are gone.
func (p *Process) Terminate(grace time.Duration) error {
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	tick := time.NewTicker(groupPoll)
	defer tick.Stop()
	for !p.ended() {
		select {
		case <-p.done:
		case <-deadline.C:
			return p.kill()
		case <-tick.C:
		}
	}
	return nil
}

// ended reports whether the process has been reaped and, for a group of its own, nothing of the
// group is left. The group is looked at only once the leader is reaped: an unreaped leader would
// answer the probe as a zombie.
func (p *Process) ended() bool {
	select {
	case <-p.done:
	default:
		return false
	}
	return !p.ownGroup || !p.groupAlive()
}

// groupAlive reports whether any process of the group of this process is left.
func (p *Process) groupAlive() bool {
	return syscall.Kill(-p.pid, 0) == nil
}

// kill sends SIGKILL and waits for the process, and its group, to be gone.
func (p *Process) kill() error {
	if err := p.Signal(syscall.SIGKILL); err != nil {
		return err
	}
	<-p.done
	for limit := time.Now().Add(killWait); p.ownGroup && p.groupAlive() && time.Now().Before(limit); {
		time.Sleep(groupPoll)
	}
	return nil
}

// killWait bounds the wait for a process group to disappear after SIGKILL.
const killWait = 5 * time.Second
