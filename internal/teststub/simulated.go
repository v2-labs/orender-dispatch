package teststub

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// envValue looks name up in an environment given as NAME=value strings.
func envValue(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// StartSimulated is a Starter's Start that runs nothing: it answers as the stub program would
// for the script named in spec.Env, and writes the output and the record the stub would. It gives
// the fakes of the launcher and the runner a conforming behaviour to build on. The program must
// be a stub tool (orender, oshader or otexmake, by its base name): any other is ErrNotFound.
func StartSimulated(spec Spec) (Proc, error) {
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("teststub: the argument vector is empty")
	}
	tool := filepath.Base(spec.Argv[0])
	if tool != "orender" && tool != "oshader" && tool != "otexmake" {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, spec.Argv[0])
	}
	var script Script
	if path, ok := envValue(spec.Env, EnvScript); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("teststub: reading the script: %w", err)
		}
		if err := json.Unmarshal(data, &script); err != nil {
			return nil, fmt.Errorf("teststub: decoding the script: %w", err)
		}
	}
	if path, ok := envValue(spec.Env, EnvRecord); ok {
		if err := simulatedRecord(path, spec, script); err != nil {
			return nil, err
		}
	}
	if spec.Stdout != nil {
		fmt.Fprint(spec.Stdout, script.Stdout)
	}
	if spec.Stderr != nil {
		fmt.Fprint(spec.Stderr, script.Stderr)
	}
	p := &simulatedProc{done: make(chan struct{}), ignoreTerm: script.IgnoreSIGTERM}
	switch {
	case script.DieBySignal != "":
		p.finish(Result{Signal: script.DieBySignal})
	case script.Hang:
		// Runs until Terminate.
	default:
		p.finish(Result{Exited: true, ExitCode: script.Exit})
	}
	return p, nil
}

func simulatedRecord(path string, spec Spec, script Script) error {
	record := Record{PID: os.Getpid(), Argv: append([]string{filepath.Base(spec.Argv[0])}, spec.Argv[1:]...), Cwd: spec.Dir, Env: map[string]string{}, Stdin: "eof", Frame: -1, Attempt: 1, OrenderHomeFiles: []string{}}
	for _, name := range script.RecordEnv {
		if value, ok := envValue(spec.Env, name); ok {
			record.Env[name] = value
		}
	}
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// simulatedProc is a process that is a value: it ends when finish says so.
type simulatedProc struct {
	once       sync.Once
	done       chan struct{}
	result     Result
	ignoreTerm bool
}

func (p *simulatedProc) finish(r Result) {
	p.once.Do(func() {
		p.result = r
		close(p.done)
	})
}

// Wait waits for the process to end.
func (p *simulatedProc) Wait() (Result, error) {
	<-p.done
	return p.result, nil
}

// Terminate ends the process with SIGTERM, or, for one that ignores it, with SIGKILL once grace
// has passed.
func (p *simulatedProc) Terminate(grace time.Duration) error {
	select {
	case <-p.done:
		return nil
	default:
	}
	if !p.ignoreTerm {
		p.finish(Result{Signal: "SIGTERM"})
		return nil
	}
	select {
	case <-p.done:
	case <-time.After(grace):
		p.finish(Result{Signal: "SIGKILL"})
	}
	return nil
}

// Deliver delivers the signal named name to the process, as the operating system would: it ends
// the process by that signal, except that a process that ignores SIGTERM goes on (it ignores
// SIGINT too in this model) until a signal that cannot be ignored arrives.
func (p *simulatedProc) Deliver(name string) {
	if p.ignoreTerm && (name == "SIGTERM" || name == "SIGINT") {
		return
	}
	p.finish(Result{Signal: name})
}
