package teststub

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// stubMains are the mains TestMain registers. otexmake is left out on purpose, so that a test
// can start a tool name that has none.
func stubMains() map[string]func([]string) int {
	return map[string]func([]string) int{
		"orender": Orender,
		"oshader": Oshader,
		"orender-dispatch": func(args []string) int {
			os.Stdout.WriteString("dispatched: " + strings.Join(args, ",") + "\n")
			return 3
		},
	}
}

func TestMain(m *testing.M) {
	mains := stubMains()
	if handled, code := Dispatch(mains); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// linkedTools makes a directory with the two symlinks and returns it.
func linkedTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	LinkTools(t, dir, "orender", "orender-dispatch")
	return dir
}

// stubRun is a prepared run of the stub orender.
type stubRun struct {
	cmd    *exec.Cmd
	record string
	cwd    string
}

func newStubRun(t *testing.T, script Script, args ...string) *stubRun {
	t.Helper()
	tools := linkedTools(t)
	run := &stubRun{record: filepath.Join(t.TempDir(), "record.jsonl"), cwd: t.TempDir()}
	run.cmd = exec.Command(filepath.Join(tools, "orender"), args...)
	run.cmd.Dir = run.cwd
	run.cmd.Env = []string{
		EnvScript + "=" + NewScript(t, script),
		EnvRecord + "=" + run.record,
		"STUB_COLOUR=green",
		"STUB_OTHER=ignored",
	}
	return run
}

// finish runs the command to its end, whatever its exit status.
func (r *stubRun) finish(t *testing.T) (stdout string, state *os.ProcessState) {
	t.Helper()
	out, err := r.cmd.Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("the stub did not run: %v", err)
	}
	return string(out), r.cmd.ProcessState
}

func (r *stubRun) records(t *testing.T) []Record {
	t.Helper()
	records := ReadRecords(t, r.record)
	if len(records) == 0 {
		t.Fatalf("the stub recorded nothing in %s", r.record)
	}
	return records
}

func TestLinkToolsMakesSymlinksToTheTestBinary(t *testing.T) {
	dir := linkedTools(t)
	self, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"orender", "orender-dispatch"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is not a symlink in %s: %v", name, dir, err)
		}
		target, err := filepath.EvalSymlinks(filepath.Join(dir, name))
		if err != nil || target != self {
			t.Fatalf("%s resolves to %q, want the test binary %q (%v)", name, target, self, err)
		}
	}
}

func TestDispatchRunsTheMainRegisteredForTheProgramName(t *testing.T) {
	dir := linkedTools(t)
	out, err := exec.Command(filepath.Join(dir, "orender-dispatch"), "launch", "render").Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("exit = %v, want exit status 3 from the registered main", err)
	}
	if string(out) != "dispatched: launch,render\n" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestDispatchRefusesAToolNameWithNoMain(t *testing.T) {
	dir := t.TempDir()
	LinkTools(t, dir, "otexmake")
	out, err := exec.Command(filepath.Join(dir, "otexmake")).CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 70 {
		t.Fatalf("exit = %v (output %q), want exit status 70 and not a rerun of the tests", err, out)
	}
}

func TestStubPrintsTheTwoVersionLines(t *testing.T) {
	run := newStubRun(t, Script{Version: "1.2.3-dev.4"}, "-v")
	stdout, state := run.finish(t)
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if state.ExitCode() != 0 || len(lines) != 2 {
		t.Fatalf("exit %d, lines %q", state.ExitCode(), lines)
	}
	if lines[0] != "orender - A RenderMan CLI Renderer" {
		t.Errorf("first line = %q", lines[0])
	}
	if want := "Open Rendering Tools 1.2.3-dev.4 (Adheres to the RenderMan Standard)"; !strings.HasSuffix(lines[1], want) {
		t.Errorf("second line = %q, want it to end with %q", lines[1], want)
	}
	if got := run.records(t)[0].Argv; len(got) != 2 || got[1] != "-v" {
		t.Errorf("recorded argv = %v", got)
	}
}

func TestStubExitsAsScripted(t *testing.T) {
	run := newStubRun(t, Script{Exit: 255}, "-t:2", "scene/frame.0001.rib")
	_, state := run.finish(t)
	if state.ExitCode() != 255 {
		t.Fatalf("exit = %d, want 255", state.ExitCode())
	}
	record := run.records(t)[0]
	if got := strings.Join(record.Argv, " "); !strings.HasSuffix(got, "-t:2 scene/frame.0001.rib") {
		t.Errorf("argv = %q", got)
	}
}

func TestStubWritesTheStandardStreamsAsScripted(t *testing.T) {
	run := newStubRun(t, Script{Stdout: "to stdout\n", Stderr: "to stderr\n"})
	var stderr strings.Builder
	run.cmd.Stderr = &stderr
	stdout, _ := run.finish(t)
	if stdout != "to stdout\n" || stderr.String() != "to stderr\n" {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr.String())
	}
}

func TestStubWritesFilesAndEmptyFilesRelativeToItsDirectory(t *testing.T) {
	run := newStubRun(t, Script{
		Writes: []FileWrite{{Path: "output/frame.0001.png", Content: "PNGDATA"}},
		Empty:  []string{"output/empty.png"},
	})
	if _, state := run.finish(t); state.ExitCode() != 0 {
		t.Fatalf("exit = %d", state.ExitCode())
	}
	data, err := os.ReadFile(filepath.Join(run.cwd, "output", "frame.0001.png"))
	if err != nil || string(data) != "PNGDATA" {
		t.Fatalf("written file = %q, %v", data, err)
	}
	info, err := os.Stat(filepath.Join(run.cwd, "output", "empty.png"))
	if err != nil || info.Size() != 0 {
		t.Fatalf("empty file = %v, %v", info, err)
	}
	run.records(t)
}

func TestStubRecordsWorkingDirectoryChosenEnvironmentAndStdin(t *testing.T) {
	home := t.TempDir()
	rc := "Option \"searchpath\" \"shader\" [\"x\"]\n"
	if err := os.WriteFile(filepath.Join(home, ".orenderrc"), []byte(rc), 0o600); err != nil {
		t.Fatal(err)
	}
	run := newStubRun(t, Script{RecordEnv: []string{"STUB_COLOUR", "STUB_UNSET"}})
	run.cmd.Env = append(run.cmd.Env, "ORENDERHOME="+home)
	run.finish(t)
	record := run.records(t)[0]
	wantCwd, _ := filepath.EvalSymlinks(run.cwd)
	if gotCwd, _ := filepath.EvalSymlinks(record.Cwd); gotCwd != wantCwd {
		t.Errorf("cwd = %q, want %q", record.Cwd, run.cwd)
	}
	if record.Env["STUB_COLOUR"] != "green" {
		t.Errorf("env = %v", record.Env)
	}
	if _, ok := record.Env["STUB_OTHER"]; ok {
		t.Errorf("an environment variable that was not asked for was recorded: %v", record.Env)
	}
	if v, ok := record.Env["STUB_UNSET"]; ok {
		t.Errorf("an unset variable was recorded as %q", v)
	}
	if record.OrenderHome != home || record.OrenderRC != rc {
		t.Errorf("ORENDERHOME %q and .orenderrc %q, want %q and %q", record.OrenderHome, record.OrenderRC, home, rc)
	}
	if record.Stdin != "eof" {
		t.Errorf("stdin = %q, want eof (a process started with no stdin reads /dev/null)", record.Stdin)
	}
	if record.PID == 0 {
		t.Error("the record holds no pid")
	}
}

func TestStubDiesBySignal(t *testing.T) {
	run := newStubRun(t, Script{DieBySignal: "SIGKILL"})
	_, state := run.finish(t)
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("state = %v, want death by SIGKILL", state)
	}
	run.records(t)
}

// waitForRecord polls until the stub has written its record.
func waitForRecord(t *testing.T, path string) []Record {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			if records := ReadRecords(t, path); len(records) > 0 {
				return records
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no record appeared in %s", path)
	return nil
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestStubHangsUntilSignalledAndSIGTERMKillsIt(t *testing.T) {
	run := newStubRun(t, Script{Hang: true, HangSeconds: 30})
	if err := run.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, run.record)
	if err := run.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- run.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = run.cmd.Process.Kill()
		t.Fatal("the stub did not end on SIGTERM")
	}
	status, ok := run.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Fatalf("state = %v, want death by SIGTERM", run.cmd.ProcessState)
	}
}

func TestStubCanIgnoreSIGTERM(t *testing.T) {
	run := newStubRun(t, Script{Hang: true, HangSeconds: 30, IgnoreSIGTERM: true})
	if err := run.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitForRecord(t, run.record)[0].PID
	if err := run.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if !alive(pid) {
		t.Fatal("the stub died of SIGTERM although it ignores it")
	}
	if err := run.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = run.cmd.Wait()
}

func TestStubSpawnsAGrandchildInTheSameProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	run := newStubRun(t, Script{Hang: true, HangSeconds: 30, SpawnGrandchild: true, GrandchildPIDFile: pidFile})
	run.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := run.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := waitForRecord(t, run.record)[0].PID
	var grandchild int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && grandchild == 0 {
		if data, err := os.ReadFile(pidFile); err == nil {
			grandchild, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if grandchild == 0 || grandchild == child {
		t.Fatalf("grandchild pid %d, child pid %d", grandchild, child)
	}
	if !alive(grandchild) {
		t.Fatal("the grandchild is not running")
	}
	group, err := syscall.Getpgid(grandchild)
	if err != nil || group != child {
		t.Fatalf("grandchild process group = %d (%v), want the child's %d", group, err, child)
	}
	_ = syscall.Kill(-child, syscall.SIGKILL)
	_ = run.cmd.Wait()
}

func TestFakeInstall(t *testing.T) {
	self, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	isDir := func(path string) {
		t.Helper()
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			t.Errorf("%s is not a directory: %v", path, err)
		}
	}
	t.Run("self-contained", func(t *testing.T) {
		home := FakeInstall(t, SelfContained)
		if home == "" {
			t.Fatal("no home returned")
		}
		for _, dir := range []string{"shaders", "displays", "geometry"} {
			isDir(filepath.Join(home, dir))
		}
		target, err := filepath.EvalSymlinks(filepath.Join(home, "bin", "orender"))
		if err != nil || target != self {
			t.Errorf("bin/orender resolves to %q (%v), want the test binary", target, err)
		}
	})
	t.Run("fhs", func(t *testing.T) {
		home := FakeInstall(t, FHS)
		if home == "" {
			t.Fatal("no home returned")
		}
		if !strings.HasSuffix(home, filepath.Join("share", "openRender")) {
			t.Errorf("home = %q, want it to end in share/openRender", home)
		}
		prefix := filepath.Dir(filepath.Dir(home))
		isDir(filepath.Join(home, "shaders"))
		isDir(filepath.Join(home, "geometry"))
		isDir(filepath.Join(prefix, "lib", "openRender", "displays"))
		target, err := filepath.EvalSymlinks(filepath.Join(prefix, "bin", "orender"))
		if err != nil || target != self {
			t.Errorf("bin/orender resolves to %q (%v), want the test binary", target, err)
		}
	})
}
