package runner_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runner"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// tee is an Emitter that gives every event to both of its emitters.
type tee []runner.Emitter

func (t tee) Emit(e progress.Event) {
	for _, x := range t {
		x.Emit(e)
	}
}

func TestEachAttemptHasItsOwnStdoutAndStderrLogAndTheRunLogHoldsTheHumanLines(t *testing.T) {
	root := t.TempDir()
	runDir := filepath.Join(root, "run")
	tools := t.TempDir()
	teststub.LinkTools(t, tools, "orender-dispatch")
	one := 1
	script := teststub.NewScript(t, teststub.Script{
		Stdout: "rendered\n", Stderr: "noisy warning\n", CounterDir: t.TempDir(),
		Cases: []teststub.Case{{Frame: &one, Attempt: 1, Script: teststub.Script{Exit: 22, Stdout: "started frame 1\n", Stderr: "cannot write output\n"}}},
	})
	argv := []string{"orender-dispatch", "launch", "render"}
	g, err := runner.NewGraph([]runner.StepSpec{{Name: "Render", Tasks: []runner.Task{
		{ID: "Render/frame=1", Step: "Render", Frames: []int{1}, Argv: append(argv, "-f", "1"), MaxAttempts: 2, Grace: time.Second},
		{ID: "Render/frame=2", Step: "Render", Frames: []int{2}, Argv: append(argv, "-f", "2"), MaxAttempts: 2, Grace: time.Second},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	log, err := runner.OpenRunLog(runDir, false)
	if err != nil {
		t.Fatalf("OpenRunLog: %v", err)
	}
	var human bytes.Buffer
	w := newWatcher()
	r := runner.New(runner.Config{
		Bundle: root, BundleRoot: root, RunDir: runDir, Executable: filepath.Join(tools, "orender-dispatch"),
		Environ: []string{teststub.EnvScript + "=" + script}, Starter: procStarter{}, Emitter: tee{w, progress.NewHuman(&human)}, Log: log,
		Options: runner.Options{Processes: 1, Threads: 2}, Installed: "1.1.0", BundleVersion: "1.0.0", Clock: fastClock{},
	})
	sum := r.Run(t.Context(), g)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if sum.ExitCode != 0 {
		t.Fatalf("summary = %+v", sum)
	}

	logs := filepath.Join(runDir, "logs", "Render")
	for _, want := range []struct{ file, content string }{
		{"frame=1/attempt-1.stdout.log", "started frame 1\n"},
		{"frame=1/attempt-1.stderr.log", "cannot write output\n"},
		{"frame=1/attempt-2.stdout.log", "rendered\n"},
		{"frame=1/attempt-2.stderr.log", "noisy warning\n"},
		{"frame=2/attempt-1.stdout.log", "rendered\n"},
		{"frame=2/attempt-1.stderr.log", "noisy warning\n"},
	} {
		if got := readFile(t, filepath.Join(logs, want.file)); got != want.content || got == "" {
			t.Errorf("%s = %q, want %q", want.file, got, want.content)
		}
	}
	for _, e := range w.task("Render/frame=1") {
		if e.State != progress.StateStarted {
			continue
		}
		for _, p := range []string{e.Logs.Stdout, e.Logs.Stderr} {
			if filepath.IsAbs(p) || strings.Contains(p, "..") {
				t.Errorf("the path %q in an event is not relative to the run directory", p)
			}
			if _, err := os.Stat(filepath.Join(runDir, p)); err != nil {
				t.Errorf("the log %q of an event: %v", p, err)
			}
		}
	}

	runLog := readFile(t, filepath.Join(runDir, runner.RunLogName))
	if runLog != human.String() {
		t.Errorf("run.log is not the human lines:\n%s\nwant\n%s", runLog, human.String())
	}
	for _, want := range []string{"will retry", "differs from the bundle's 1.0.0", "attempt 2 of 2", "task Render/frame=2 succeeded"} {
		if !strings.Contains(runLog, want) {
			t.Errorf("run.log lacks %q:\n%s", want, runLog)
		}
	}
}

// fastClock is the system clock whose back-offs end at once, so that a process test does not
// wait two seconds.
type fastClock struct{}

func (fastClock) Now() time.Time { return time.Now() }
func (fastClock) After(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Now()
	return c
}

func TestTheRunLogIsContinuedByAResumeAndStartedOverByARestart(t *testing.T) {
	runDir := filepath.Join(t.TempDir(), "a", "run")
	write := func(truncate bool, line string) {
		t.Helper()
		log, err := runner.OpenRunLog(runDir, truncate)
		if err != nil {
			t.Fatalf("OpenRunLog(truncate=%v): %v", truncate, err)
		}
		if _, err := log.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		if err := log.Close(); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(runDir, "run.log")
	write(false, "first\n")
	write(false, "second\n")
	if got := readFile(t, path); got != "first\nsecond\n" {
		t.Errorf("after a resume run.log = %q", got)
	}
	write(true, "third\n")
	if got := readFile(t, path); got != "third\n" {
		t.Errorf("after a restart run.log = %q", got)
	}
}

func TestARunLogThatCannotBeOpenedIsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if log, err := runner.OpenRunLog(filepath.Join(file, "run"), false); err == nil {
		log.Close()
		t.Error("a run directory below a regular file was opened")
	}
}
