package procexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// waitDelay bounds the wait for a process's output pipes once the process is gone or has been
// killed, so that a grandchild that keeps a pipe open cannot hang Run.
const waitDelay = 2 * time.Second

// Spec describes a process to run. Argv[0] is the program: a name is looked up on the PATH of
// Env (never on the PATH of this process) and a name with a slash is used as written. Env is
// exactly the environment of the process, so a nil Env gives it none. Dir is its working
// directory ("" for this process's). A Timeout above zero is its deadline.
type Spec struct {
	Argv    []string
	Env     []string
	Dir     string
	Timeout time.Duration
}

// Result is the outcome of a run.
type Result struct {
	Status Status
	Stdout []byte
	Stderr []byte
}

// Run starts the process of spec in a process group of its own, with standard input from
// /dev/null, and waits for it. No shell is involved. A process that exits with a non-zero
// status or dies by a signal is a Status, not an error. When the deadline passes, or ctx is
// done, Run kills the whole process group with SIGKILL: the deadline gives Status.TimedOut,
// and the end of ctx is returned as the error (wrapping ctx.Err()). A program that is not
// found is an error wrapping ErrNotFound.
func Run(ctx context.Context, spec Spec) (Result, error) {
	if len(spec.Argv) == 0 {
		return Result{}, errors.New("procexec: the argument vector is empty")
	}
	env := spec.Env
	if env == nil {
		env = []string{}
	}
	path, err := resolve(spec.Argv[0], env)
	if err != nil {
		return Result{}, err
	}
	runCtx := ctx
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(runCtx, path)
	cmd.Args = spec.Argv
	cmd.Env = env
	cmd.Dir = spec.Dir
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = waitDelay
	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		return Result{}, fmt.Errorf("procexec: starting %s: %w", spec.Argv[0], err)
	}
	waitErr := cmd.Wait()
	result := Result{Status: statusOf(cmd.ProcessState), Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	result.Status.TimedOut = ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded)
	if ctx.Err() != nil {
		return result, fmt.Errorf("procexec: %s: %w", spec.Argv[0], ctx.Err())
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) && !result.Status.TimedOut {
		return result, fmt.Errorf("procexec: waiting for %s: %w", spec.Argv[0], waitErr)
	}
	return result, nil
}

// killGroup sends SIGKILL to the process group of cmd, which Run made with Setpgid.
func killGroup(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// resolve finds the program of argv[0] on the PATH of env.
func resolve(program string, env []string) (string, error) {
	pathEnv := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			pathEnv = value
		}
	}
	return LookPath(program, pathEnv)
}
