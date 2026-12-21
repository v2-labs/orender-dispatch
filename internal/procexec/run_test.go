package procexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

func TestMain(m *testing.M) {
	if handled, code := teststub.Dispatch(map[string]func([]string) int{"orender": teststub.Orender}); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// stub is a directory holding the stub orender and the files that drive and record it.
type stub struct {
	dir    string
	record string
	env    []string
}

func newStub(t *testing.T, script teststub.Script) stub {
	t.Helper()
	dir := t.TempDir()
	teststub.LinkTools(t, dir, "orender")
	record := filepath.Join(t.TempDir(), "record.jsonl")
	return stub{
		dir:    dir,
		record: record,
		env: []string{
			"PATH=" + dir,
			teststub.EnvScript + "=" + teststub.NewScript(t, script),
			teststub.EnvRecord + "=" + record,
		},
	}
}

func (s stub) records(t *testing.T) []teststub.Record {
	t.Helper()
	records := teststub.ReadRecords(t, s.record)
	if len(records) == 0 {
		t.Fatalf("the stub recorded nothing in %s", s.record)
	}
	return records
}

func TestRunReportsExitStatusAndCapturesBothStreams(t *testing.T) {
	s := newStub(t, teststub.Script{Exit: 3, Stdout: "out text\n", Stderr: "err text\n"})
	result, err := Run(context.Background(), Spec{Argv: []string{"orender", "-t:2", "a.rib"}, Env: s.env})
	if err != nil {
		t.Fatalf("Run error: %v (a non-zero exit is not an error)", err)
	}
	if result.Status != (Status{ExitCode: 3}) {
		t.Fatalf("status = %+v, want exit code 3", result.Status)
	}
	if string(result.Stdout) != "out text\n" || string(result.Stderr) != "err text\n" {
		t.Fatalf("stdout %q, stderr %q", result.Stdout, result.Stderr)
	}
	if argv := s.records(t)[0].Argv; strings.Join(argv, " ") != "orender -t:2 a.rib" {
		t.Fatalf("the stub saw argv %v", argv)
	}
}

func TestRunGivesStandardInputFromDevNull(t *testing.T) {
	s := newStub(t, teststub.Script{})
	if _, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: s.env}); err != nil {
		t.Fatal(err)
	}
	if got := s.records(t)[0].Stdin; got != "eof" {
		t.Fatalf("stdin = %q, want eof", got)
	}
}

func TestRunGivesExactlyTheEnvironmentAndDirectory(t *testing.T) {
	s := newStub(t, teststub.Script{RecordEnv: []string{"HOME", "STUB_VALUE", "PATH"}})
	t.Setenv("HOME", "/home/the-test-process")
	dir := t.TempDir()
	env := append(s.env, "STUB_VALUE=kept")
	if _, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: env, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	record := s.records(t)[0]
	if _, inherited := record.Env["HOME"]; inherited {
		t.Errorf("HOME was inherited from the test process: %v", record.Env)
	}
	if record.Env["STUB_VALUE"] != "kept" || record.Env["PATH"] != s.dir {
		t.Errorf("env = %v", record.Env)
	}
	want, _ := filepath.EvalSymlinks(dir)
	if got, _ := filepath.EvalSymlinks(record.Cwd); got != want {
		t.Errorf("cwd = %q, want %q", record.Cwd, dir)
	}
}

func TestRunWithNoEnvironmentGivesTheProcessNone(t *testing.T) {
	s := newStub(t, teststub.Script{RecordEnv: []string{"HOME"}})
	t.Setenv("HOME", "/home/the-test-process")
	orender := filepath.Join(s.dir, "orender")
	env := s.env[1:] // the script and record variables only, no PATH
	if _, err := Run(context.Background(), Spec{Argv: []string{orender}, Env: env}); err != nil {
		t.Fatal(err)
	}
	if _, inherited := s.records(t)[0].Env["HOME"]; inherited {
		t.Fatal("HOME was inherited although the environment was given")
	}
}

func TestRunResolvesTheProgramAgainstThePATHOfTheGivenEnvironment(t *testing.T) {
	s := newStub(t, teststub.Script{})
	t.Setenv("PATH", t.TempDir()) // the test process's own PATH holds no orender
	if _, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: s.env}); err != nil {
		t.Fatalf("a program on the given PATH was not found: %v", err)
	}
	if _, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: []string{"PATH=" + t.TempDir()}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("with no orender on the given PATH, error = %v, want ErrNotFound", err)
	}
}

func TestRunMissingProgramIsErrNotFound(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nothing-here")
	for _, argv := range [][]string{{"no-such-program-xyz"}, {missing}} {
		_, err := Run(context.Background(), Spec{Argv: argv, Env: []string{"PATH=" + t.TempDir()}})
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("Run(%v) error = %v, want ErrNotFound", argv, err)
		}
	}
	if _, err := Run(context.Background(), Spec{}); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("an empty argv must be an error that is not ErrNotFound, got %v", err)
	}
}

func TestRunReportsDeathBySignal(t *testing.T) {
	s := newStub(t, teststub.Script{DieBySignal: "SIGKILL"})
	result, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: s.env})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != (Status{ExitCode: -1, Signal: "SIGKILL"}) {
		t.Fatalf("status = %+v", result.Status)
	}
}

func processGone(pid int) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid == 0 {
		t.Fatalf("pid file holds %q", data)
	}
	return pid
}

func TestRunKillsTheWholeProcessGroupOnTimeout(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	s := newStub(t, teststub.Script{Hang: true, HangSeconds: 60, SpawnGrandchild: true, GrandchildPIDFile: pidFile})
	started := time.Now()
	result, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: s.env, Timeout: 700 * time.Millisecond})
	if err != nil {
		t.Fatalf("Run error: %v (a timeout is a status, not an error)", err)
	}
	if !result.Status.TimedOut || result.Status.Signal != "SIGKILL" {
		t.Fatalf("status = %+v, want a timeout that ended by SIGKILL", result.Status)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("Run took %v", elapsed)
	}
	if !processGone(readPID(t, pidFile)) {
		t.Fatal("the grandchild survived the kill of the process group")
	}
}

func TestRunWithoutTimeoutIsNotTimedOut(t *testing.T) {
	s := newStub(t, teststub.Script{})
	result, err := Run(context.Background(), Spec{Argv: []string{"orender"}, Env: s.env, Timeout: 30 * time.Second})
	if err != nil || result.Status.TimedOut {
		t.Fatalf("status %+v, error %v", result.Status, err)
	}
}

func TestRunCancellationKillsTheProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	s := newStub(t, teststub.Script{Hang: true, HangSeconds: 60, SpawnGrandchild: true, GrandchildPIDFile: pidFile})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for len(teststub.ReadRecords(t, s.record)) == 0 {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	result, err := Run(ctx, Spec{Argv: []string{"orender"}, Env: s.env})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if result.Status.TimedOut {
		t.Fatalf("a cancellation is not a timeout: %+v", result.Status)
	}
	if !processGone(readPID(t, pidFile)) {
		t.Fatal("the grandchild survived the cancellation")
	}
}

func TestOpenRenderRunner(t *testing.T) {
	t.Run("returns the standard output", func(t *testing.T) {
		s := newStub(t, teststub.Script{Version: "9.8.7"})
		out, err := NewOpenRenderRunner(s.env).Output(context.Background(), []string{filepath.Join(s.dir, "orender"), "-v"}, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "Open Rendering Tools 9.8.7 (") {
			t.Fatalf("output = %q", out)
		}
		if got := s.records(t)[0].Stdin; got != "eof" {
			t.Fatalf("stdin = %q, want eof", got)
		}
	})
	t.Run("a non-zero exit is an error that carries the standard error", func(t *testing.T) {
		s := newStub(t, teststub.Script{Exit: 2, Stderr: "no good\n"})
		_, err := NewOpenRenderRunner(s.env).Output(context.Background(), []string{filepath.Join(s.dir, "orender"), "scene.rib"}, 5*time.Second)
		if err == nil || !strings.Contains(err.Error(), "exit status 2") || !strings.Contains(err.Error(), "no good") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("a timeout is an error", func(t *testing.T) {
		s := newStub(t, teststub.Script{Hang: true, HangSeconds: 60})
		_, err := NewOpenRenderRunner(s.env).Output(context.Background(), []string{filepath.Join(s.dir, "orender"), "scene.rib"}, 300*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("a missing program is ErrNotFound", func(t *testing.T) {
		_, err := NewOpenRenderRunner(nil).Output(context.Background(), []string{filepath.Join(t.TempDir(), "orender"), "-v"}, time.Second)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v", err)
		}
	})
}
