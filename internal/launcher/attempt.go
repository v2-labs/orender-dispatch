package launcher

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Launcher performs plans: it holds what the launcher takes from its caller, so that nothing here
// is a package-level variable.
type Launcher struct {
	// Exec starts the tools.
	Exec Executor
	// MkdirTemp makes the attempt's private directory; os.MkdirTemp in the real launcher.
	MkdirTemp func(dir, pattern string) (string, error)
	// Stdout and Stderr are the launcher's own streams: the tool inherits them, and the log record
	// and the result line go to Stderr.
	Stdout, Stderr io.Writer
	// Signals delivers the termination signals the launcher received. A nil channel never does.
	Signals <-chan os.Signal
}

// privateDirPattern is the pattern of the attempt's private directory (research R1).
const privateDirPattern = "orender-dispatch-launch-*"

// Attempt performs a plan (contracts/launcher.md, steps 6 and 7): it makes the private directory
// and writes the generated .orenderrc into it, then runs every command in order, each after
// deleting its stale outputs, and judges the result. It stops at the first command that does not
// succeed, and removes the directory on every outcome. received are the arguments the launcher
// was started with, for the log record.
func (l Launcher) Attempt(plan Plan, received []string) Outcome {
	dir, err := l.MkdirTemp("", privateDirPattern)
	if err != nil {
		return Outcome{Kind: KindConfig, Detail: fmt.Sprintf("cannot create the private directory: %v", err)}
	}
	defer os.RemoveAll(dir)
	rc := filepath.Join(dir, ".orenderrc")
	if err := os.WriteFile(rc, []byte(rcText(plan.RCLines)), 0o600); err != nil {
		return Outcome{Kind: KindConfig, Detail: fmt.Sprintf("cannot write %s: %v", rc, err)}
	}
	env := append(append([]string(nil), plan.Env...), "ORENDERHOME="+dir)
	outcome := Outcome{Kind: KindOK}
	for i, command := range plan.Commands {
		if l.pending() {
			return Outcome{Kind: KindCancelled, Subject: command.Subject}
		}
		if err := deleteStale(plan.Dir, command.ExpectedOutputs); err != nil {
			return Outcome{Kind: KindConfig, Subject: command.Subject, Detail: err.Error()}
		}
		l.logRecord(i == 0, plan, command, dir, received)
		outcome = l.run(plan, command, env)
		outcome.Subject = command.Subject
		if outcome.Kind != KindOK {
			break
		}
	}
	return outcome
}

// pending reports whether a termination signal has arrived and has not been dealt with.
func (l Launcher) pending() bool {
	select {
	case <-l.Signals:
		return true
	default:
		return false
	}
}

// deleteStale deletes every expected output that exists, so that only this attempt's files count
// (P-20).
func deleteStale(dir string, outputs []string) error {
	for _, name := range outputs {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(name))); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cannot delete the stale output %s: %v", name, err)
		}
	}
	return nil
}

// run starts one command, forwards the termination signals it receives to the tool's pid until
// the tool ends, and judges it.
func (l Launcher) run(plan Plan, command Command, env []string) Outcome {
	process, err := l.Exec.Start(ExecSpec{Argv: command.Argv, Env: env, Dir: plan.Dir, Stdout: l.Stdout, Stderr: l.Stderr})
	if err != nil {
		if isNotFound(err) {
			return Outcome{Kind: KindNotFound, Detail: describeStartError(command.Argv[0], err)}
		}
		return Outcome{Kind: KindConfig, Detail: describeStartError(command.Argv[0], err)}
	}
	type waited struct {
		result ExecResult
		err    error
	}
	done := make(chan waited, 1)
	go func() {
		result, err := process.Wait()
		done <- waited{result, err}
	}()
	cancelled := false
	for {
		select {
		case w := <-done:
			if w.err != nil {
				return Outcome{Kind: KindConfig, Detail: fmt.Sprintf("waiting for %s: %v", command.Argv[0], w.err)}
			}
			return Judge(plan.Dir, w.result, cancelled, command.ExpectedOutputs)
		case sig := <-l.Signals:
			cancelled = true
			_ = process.Signal(sig)
		}
	}
}

// logRecord prints the attempt's record on stderr, one line each (contracts/launcher.md, step 7):
// the arguments the launcher received, the working directory, the argv, the changes to the
// environment and the lines of the generated file. The arguments, the directory, the environment
// and the generated file are printed once, before the first command; each command prints its argv.
func (l Launcher) logRecord(first bool, plan Plan, command Command, dir string, received []string) {
	if l.Stderr == nil {
		return
	}
	line := func(format string, args ...any) { fmt.Fprintf(l.Stderr, resultPrefix+"log "+format+"\n", args...) }
	if first {
		line("args: %s", quoteAll(received))
		line("dir: %s", plan.Dir)
	}
	line("argv: %s", quoteAll(command.Argv))
	if first {
		line("env: set ORENDERHOME=%s; removed %s", dir, strings.Join(plan.RemovedEnv, ","))
		for _, rc := range plan.RCLines {
			line("rc: %s", rc)
		}
	}
}

func quoteAll(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = strconv.Quote(arg)
	}
	return strings.Join(quoted, " ")
}
