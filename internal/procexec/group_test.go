package procexec

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// startStub starts the stub orender of a script in a process group of its own, with its standard
// streams in two files of the test's directory, and cleans up whatever it leaves running.
func startStub(t *testing.T, script teststub.Script, shared bool) (p *Process, s stub, stdout, stderr string) {
	t.Helper()
	s = newStub(t, script)
	dir := t.TempDir()
	stdout, stderr = filepath.Join(dir, "out.log"), filepath.Join(dir, "err.log")
	outFile, err := os.Create(stdout)
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.Create(stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { outFile.Close(); errFile.Close() })
	p, err = Start(StartSpec{Argv: []string{"orender", "-t:2", "a.rib"}, Env: s.env, Dir: dir, Stdout: outFile, Stderr: errFile, SharedGroup: shared})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		if pid := p.Pid(); pid > 0 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		_, _ = p.Wait()
	})
	return p, s, stdout, stderr
}

// waitRecord polls until the stub has recorded its start.
func waitRecord(t *testing.T, s stub) teststub.Record {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if records := teststub.ReadRecords(t, s.record); len(records) > 0 {
			return records[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the stub never recorded its start")
	return teststub.Record{}
}

func TestStartConnectsStreamsStraightToTheFilesAndReportsTheExit(t *testing.T) {
	p, s, stdout, stderr := startStub(t, teststub.Script{Exit: 3, Stdout: "out text\n", Stderr: "err text\n"}, false)
	status, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if status != (Status{ExitCode: 3}) {
		t.Fatalf("status = %+v, want exit code 3", status)
	}
	for path, want := range map[string]string{stdout: "out text\n", stderr: "err text\n"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", path, got, err, want)
		}
	}
	if len(teststub.ReadRecords(t, s.record)) != 1 {
		t.Error("the stub did not record exactly one start")
	}
	again, err := p.Wait()
	if err != nil || again != status {
		t.Errorf("a second Wait gave %+v, %v; want the same %+v", again, err, status)
	}
}

func TestStartReportsDeathBySignal(t *testing.T) {
	p, _, _, _ := startStub(t, teststub.Script{DieBySignal: "SIGKILL"}, false)
	status, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if status != (Status{ExitCode: -1, Signal: "SIGKILL"}) {
		t.Fatalf("status = %+v", status)
	}
}

func TestStartMissingProgramIsErrNotFoundAndStartsNothing(t *testing.T) {
	s := newStub(t, teststub.Script{})
	p, err := Start(StartSpec{Argv: []string{"no-such-program-xyz"}, Env: []string{"PATH=" + t.TempDir(), teststub.EnvRecord + "=" + s.record}})
	if !errors.Is(err, ErrNotFound) || p != nil {
		t.Fatalf("Start = %v, %v; want ErrNotFound and no process", p, err)
	}
	if _, err := Start(StartSpec{}); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("an empty argv must be an error that is not ErrNotFound, got %v", err)
	}
}

func TestStartPutsTheChildInItsOwnProcessGroupUnlessShared(t *testing.T) {
	own := os.Getpid()
	ownGroup, err := syscall.Getpgid(own)
	if err != nil {
		t.Fatal(err)
	}
	for _, shared := range []bool{false, true} {
		p, s, _, _ := startStub(t, teststub.Script{Hang: true, HangSeconds: 30}, shared)
		record := waitRecord(t, s)
		if record.PID != p.Pid() {
			t.Fatalf("Pid() = %d, the stub's own pid is %d", p.Pid(), record.PID)
		}
		group, err := syscall.Getpgid(p.Pid())
		if err != nil {
			t.Fatal(err)
		}
		if shared && group != ownGroup {
			t.Errorf("a shared-group child is in group %d, want the caller's %d", group, ownGroup)
		}
		if !shared && (group != p.Pid() || group == ownGroup) {
			t.Errorf("child in group %d (pid %d, caller's group %d), want a group of its own", group, p.Pid(), ownGroup)
		}
	}
}

func TestSignalReachesAGrandchildOfTheGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	p, s, _, _ := startStub(t, teststub.Script{Hang: true, HangSeconds: 60, SpawnGrandchild: true, GrandchildPIDFile: pidFile}, false)
	waitRecord(t, s)
	var grandchild int
	for deadline := time.Now().Add(10 * time.Second); grandchild == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
			grandchild = readPID(t, pidFile)
		}
	}
	if grandchild == 0 || grandchild == p.Pid() {
		t.Fatalf("grandchild pid %d, child pid %d", grandchild, p.Pid())
	}
	if syscall.Kill(grandchild, 0) != nil {
		t.Fatal("the grandchild is not running before the signal")
	}
	if err := p.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	status, _ := p.Wait()
	if status.Signal != "SIGKILL" {
		t.Errorf("status = %+v, want death by SIGKILL", status)
	}
	if !processGone(grandchild) {
		t.Fatal("the grandchild survived a signal sent to the group")
	}
}

func TestSignalOfASharedGroupChildReachesOnlyThatProcess(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	p, s, _, _ := startStub(t, teststub.Script{Hang: true, HangSeconds: 60, SpawnGrandchild: true, GrandchildPIDFile: pidFile}, true)
	waitRecord(t, s)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
			break
		}
	}
	grandchild := readPID(t, pidFile)
	defer func() { _ = syscall.Kill(grandchild, syscall.SIGKILL) }()
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if status, _ := p.Wait(); status.Signal != "SIGTERM" {
		t.Fatalf("status = %+v, want death by SIGTERM", status)
	}
	if syscall.Kill(grandchild, 0) != nil {
		t.Fatal("a signal to a child that shares the caller's group reached its grandchild")
	}
}

func TestTerminateSendsOnlySIGTERMToAProcessThatExitsOnIt(t *testing.T) {
	p, s, _, _ := startStub(t, teststub.Script{Hang: true, HangSeconds: 60}, false)
	waitRecord(t, s)
	started := time.Now()
	if err := p.Terminate(time.Second); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 900*time.Millisecond {
		t.Errorf("Terminate took %v: it waited out the grace period", elapsed)
	}
	status, err := p.Wait()
	if err != nil || status != (Status{ExitCode: -1, Signal: "SIGTERM"}) {
		t.Fatalf("status = %+v, %v; want death by SIGTERM and no SIGKILL", status, err)
	}
}

func TestTerminateEscalatesToSIGKILLOnlyAfterTheGracePeriod(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	p, s, _, _ := startStub(t, teststub.Script{Hang: true, HangSeconds: 60, IgnoreSIGTERM: true, SpawnGrandchild: true, GrandchildPIDFile: pidFile}, false)
	waitRecord(t, s)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
			break
		}
	}
	grandchild := readPID(t, pidFile)
	grace := 400 * time.Millisecond
	started := time.Now()
	if err := p.Terminate(grace); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < grace {
		t.Errorf("Terminate ended after %v, before the grace period of %v: SIGKILL was sent too early", elapsed, grace)
	} else if elapsed > grace+5*time.Second {
		t.Errorf("Terminate took %v", elapsed)
	}
	status, err := p.Wait()
	if err != nil || status != (Status{ExitCode: -1, Signal: "SIGKILL"}) {
		t.Fatalf("status = %+v, %v; want death by SIGKILL", status, err)
	}
	if !processGone(grandchild) {
		t.Fatal("the grandchild survived the termination of the group")
	}
}

func TestTerminateOfAProcessThatAlreadyEndedIsNotAnError(t *testing.T) {
	p, _, _, _ := startStub(t, teststub.Script{}, false)
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := p.Terminate(100 * time.Millisecond); err != nil {
		t.Fatalf("Terminate after the end: %v", err)
	}
}
