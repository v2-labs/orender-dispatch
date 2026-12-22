package launcher_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// TestMain makes the test binary the stand-in of the tools: linked as orender, oshader and
// otexmake it is the stub, and linked as orender-dispatch it is the real command line, so these
// tests start real processes of the real launcher and never an installed openRender.
func TestMain(m *testing.M) {
	mains := map[string]func([]string) int{
		"orender":  teststub.Orender,
		"oshader":  teststub.Oshader,
		"otexmake": teststub.Otexmake,
		"orender-dispatch": func(args []string) int {
			streams := cli.Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
			return cli.Main(append([]string{"orender-dispatch"}, args...), streams, cli.SystemDeps("test"))
		},
	}
	if handled, code := teststub.Dispatch(mains); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// procRig is one launch of the real launcher against a fake install and a bundle.
type procRig struct {
	tools  string // holds the link orender-dispatch
	home   string // the fake install
	root   string // the bundle
	tmp    string // the launcher's TMPDIR
	record string
	worker string // a worker's ORENDERHOME, whose .orenderrc must never be read
	script teststub.Script
}

func newProcRig(t *testing.T, script teststub.Script) *procRig {
	t.Helper()
	tools := t.TempDir()
	teststub.LinkTools(t, tools, "orender-dispatch")
	worker := t.TempDir()
	if err := os.WriteFile(filepath.Join(worker, ".orenderrc"), []byte("Option \"searchpath\" \"shader\" [\"WORKER-MARKER\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script.RecordEnv = append(slices.Clone(script.RecordEnv), append(teststub.ScrubbedVariables(), "ORENDERHOME")...)
	script.WriteManifestOutputs = script.WriteManifestOutputs || !script.Hang
	return &procRig{
		tools: tools, home: teststub.FakeInstall(t, teststub.SelfContained), root: writeBundle(t),
		tmp: t.TempDir(), record: filepath.Join(t.TempDir(), "record.jsonl"), worker: worker, script: script,
	}
}

func writeBundle(t *testing.T) string {
	t.Helper()
	m := bundle.Manifest{
		Format: bundle.ManifestFormat, Version: bundle.ManifestVersion, OpenRenderVersion: "1.0.0-dev",
		Scene:   bundle.Scene{Layout: bundle.LayoutPerFrame, Pattern: "scene/shot.####.rib", Padding: 4},
		Frames:  "1-3",
		Outputs: map[string][]string{"1": {"output/shot.0001.tif"}, "2": {"output/shot.0002.tif"}, "3": {"output/shot.0003.tif"}},
		Directories: []bundle.DirEntry{
			{Path: bundle.OutputDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.GeneratedDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.RunDir, Contents: bundle.ContentsIgnored},
		},
	}
	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// command builds the launcher's command line and environment: the worker's environment sets
// every variable the launcher removes, ORENDERHOME among them.
func (r *procRig) command(t *testing.T, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(filepath.Join(r.tools, "orender-dispatch"), args...)
	cmd.Env = []string{
		"PATH=" + r.tools, "TMPDIR=" + r.tmp, "HOME=" + r.worker,
		teststub.EnvScript + "=" + teststub.NewScript(t, r.script), teststub.EnvRecord + "=" + r.record,
		"ORENDERHOME=" + r.worker,
	}
	for _, name := range teststub.ScrubbedVariables() {
		cmd.Env = append(cmd.Env, name+"=/worker/"+strings.ToLower(name))
	}
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	return cmd, stderr
}

func (r *procRig) renderArgs() []string {
	return []string{"launch", "render", "--bundle", r.root, "--output", filepath.Join(r.root, "output"),
		"--generated", filepath.Join(r.root, "generated"), "--frame", "2", "--threads", "2", "--openrender-home", r.home}
}

// run runs the launcher to its end and returns its exit code and stderr.
func (r *procRig) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	cmd, stderr := r.command(t, args...)
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, stderr.String()
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), stderr.String()
	}
	t.Fatalf("running the launcher: %v", err)
	return -1, ""
}

// privateDirs lists the private directories the launcher left in its TMPDIR.
func (r *procRig) privateDirs(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(r.tmp, "orender-dispatch-launch-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func waitForRecord(t *testing.T, path string) teststub.Record {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if records := teststub.ReadRecords(t, path); len(records) > 0 {
			return records[0]
		}
	}
	t.Fatal("the stub never started")
	return teststub.Record{}
}

func gone(pid int) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
	}
	return false
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

func TestLaunchForwardsATerminationSignalToTheTool(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			rig := newProcRig(t, teststub.Script{Hang: true, HangSeconds: 60})
			cmd, stderr := rig.command(t, rig.renderArgs()...)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			cmd.WaitDelay = 2 * time.Second // the stub holds stderr open: do not wait for it forever
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			record := waitForRecord(t, rig.record)
			t.Cleanup(func() { _ = syscall.Kill(record.PID, syscall.SIGKILL) }) // a stub the launcher did not stop
			if dirs := rig.privateDirs(t); len(dirs) != 1 || dirs[0] != record.OrenderHome {
				t.Fatalf("while the tool runs the private directories are %v, the tool's ORENDERHOME is %q", dirs, record.OrenderHome)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			// The tool would hang for a minute: a launcher that does not forward the signal is
			// still waiting for it after the ten seconds a forwarded one needs.
			timer := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
			err := cmd.Wait()
			if !timer.Stop() {
				t.Fatalf("the launcher was still running ten seconds after the signal: it was not forwarded\n%s", stderr)
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != launcher.ExitCancelled {
				t.Fatalf("the launcher ended with %v, want exit %d\n%s", err, launcher.ExitCancelled, stderr)
			}
			if !gone(record.PID) {
				t.Error("the tool outlived the launcher: the signal was not forwarded")
			}
			if dirs := rig.privateDirs(t); len(dirs) != 0 {
				t.Errorf("the private directory survived the cancellation: %v", dirs)
			}
			if line := lastLine(stderr.String()); !strings.HasPrefix(line, "orender-dispatch launch: cancelled") {
				t.Errorf("the last line is %q", line)
			}
		})
	}
}

func TestLaunchOfAToolThatExits255IsExit22AndTidiesUp(t *testing.T) {
	rig := newProcRig(t, teststub.Script{Exit: 255, Stderr: "severe error in the scene\n"})
	code, stderr := rig.run(t, rig.renderArgs()...)
	if code != launcher.ExitExit255 {
		t.Fatalf("exit %d, want 22\n%s", code, stderr)
	}
	if dirs := rig.privateDirs(t); len(dirs) != 0 {
		t.Errorf("the private directory survived: %v", dirs)
	}
	if !strings.Contains(stderr, "severe error in the scene") {
		t.Errorf("the tool's own stderr did not reach the launcher's:\n%s", stderr)
	}
}

func TestLaunchGivesTheToolAPrivateHomeAndAScrubbedEnvironment(t *testing.T) {
	rig := newProcRig(t, teststub.Script{})
	code, stderr := rig.run(t, rig.renderArgs()...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	records := teststub.ReadRecords(t, rig.record)
	if len(records) != 1 {
		t.Fatalf("%d records, want 1", len(records))
	}
	rec := records[0]
	if rel, err := filepath.Rel(rig.root, rec.OrenderHome); err == nil && !strings.HasPrefix(rel, "..") {
		t.Errorf("ORENDERHOME %s lies inside the bundle", rec.OrenderHome)
	}
	if filepath.Dir(rec.OrenderHome) != rig.tmp || rec.OrenderHome == rig.worker {
		t.Errorf("ORENDERHOME = %q, want a directory made under the launcher's TMPDIR %s", rec.OrenderHome, rig.tmp)
	}
	if !slices.Equal(rec.OrenderHomeFiles, []string{".orenderrc"}) {
		t.Errorf("the private directory held %v, want only .orenderrc", rec.OrenderHomeFiles)
	}
	if strings.Contains(rec.OrenderRC, "WORKER-MARKER") || strings.Count(rec.OrenderRC, "\n") != 6 {
		t.Errorf("the .orenderrc the tool read:\n%s", rec.OrenderRC)
	}
	for _, line := range strings.Split(strings.TrimSpace(rec.OrenderRC), "\n") {
		if !strings.HasPrefix(line, `Option "searchpath" "`) {
			t.Errorf("a line that is not a search path: %q", line)
		}
	}
	for name, value := range rec.Env {
		if name != "ORENDERHOME" {
			t.Errorf("the tool saw %s=%s although the launcher removes it", name, value)
		}
	}
	if rec.Env["ORENDERHOME"] != rec.OrenderHome {
		t.Errorf("ORENDERHOME = %q", rec.Env["ORENDERHOME"])
	}
	if rec.Stdin != "eof" {
		t.Errorf("stdin = %q, want eof", rec.Stdin)
	}
	cwd, _ := filepath.EvalSymlinks(rec.Cwd)
	want, _ := filepath.EvalSymlinks(rig.root)
	if cwd != want {
		t.Errorf("working directory %q, want the bundle %q", cwd, want)
	}
	for _, arg := range rec.Argv {
		if arg == "sh" || arg == "-c" || strings.Contains(arg, "/bin/sh") {
			t.Errorf("a shell appears in the tool's argv: %v", rec.Argv)
		}
	}
	if want := []string{"orender", "-t:2", "scene/shot.0002.rib"}; !slices.Equal(rec.Argv, want) {
		t.Errorf("argv = %v, want %v", rec.Argv, want)
	}
	if !strings.HasPrefix(lastLine(stderr), "orender-dispatch launch: ok") {
		t.Errorf("the last line is %q", lastLine(stderr))
	}
	if dirs := rig.privateDirs(t); len(dirs) != 0 {
		t.Errorf("the private directory survived: %v", dirs)
	}
}

// TestLaunchOfAnIncompleteInstallIsExit20AndStartsNothing is the remaining case of T026: the
// stub install is complete only when its shaders, displays and geometry directories exist, and
// without them the launcher stops before it starts any process.
func TestLaunchOfAnIncompleteInstallIsExit20AndStartsNothing(t *testing.T) {
	t.Run("a missing directory of the install", func(t *testing.T) {
		for _, missing := range []string{"shaders", "displays", "geometry"} {
			rig := newProcRig(t, teststub.Script{})
			if err := os.RemoveAll(filepath.Join(rig.home, missing)); err != nil {
				t.Fatal(err)
			}
			code, stderr := rig.run(t, rig.renderArgs()...)
			if code != launcher.ExitNotFound || !strings.Contains(stderr, missing) {
				t.Errorf("without %s: exit %d, want 20 and a message naming it\n%s", missing, code, stderr)
			}
			if records := teststub.ReadRecords(t, rig.record); len(records) != 0 {
				t.Errorf("without %s: %d processes were started", missing, len(records))
			}
			if dirs := rig.privateDirs(t); len(dirs) != 0 {
				t.Errorf("without %s: a private directory was made: %v", missing, dirs)
			}
		}
	})
	t.Run("an orender on the PATH with no install around it", func(t *testing.T) {
		rig := newProcRig(t, teststub.Script{})
		bare := t.TempDir()
		teststub.LinkTools(t, bare, "orender")
		args := rig.renderArgs()
		args[len(args)-1] = launcher.HomeAuto
		cmd, stderr := rig.command(t, args...)
		cmd.Env = slices.DeleteFunc(cmd.Env, func(e string) bool { return strings.HasPrefix(e, "ORENDERHOME=") })
		for i, entry := range cmd.Env {
			if strings.HasPrefix(entry, "PATH=") {
				cmd.Env[i] = "PATH=" + bare + ":" + rig.tools
			}
		}
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != launcher.ExitNotFound {
			t.Fatalf("the launcher ended with %v, want exit 20\n%s", err, stderr)
		}
		if records := teststub.ReadRecords(t, rig.record); len(records) != 0 {
			t.Errorf("%d processes were started", len(records))
		}
	})
}

func TestLaunchUsageErrorIsExit2(t *testing.T) {
	rig := newProcRig(t, teststub.Script{})
	code, stderr := rig.run(t, "launch", "render", "--bundle", rig.root)
	if code != launcher.ExitUsage || !strings.Contains(stderr, "--frame") {
		t.Fatalf("exit %d, want 2\n%s", code, stderr)
	}
}

// executorStarter adapts the real Executor to the starter of the process contract.
type executorStarter struct{ exec launcher.Executor }

type executorProc struct{ p launcher.Process }

func (s executorStarter) Start(spec teststub.Spec) (teststub.Proc, error) {
	p, err := s.exec.Start(launcher.ExecSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, procexec.ErrNotFound) {
		return nil, errors.Join(teststub.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return executorProc{p}, nil
}

func (e executorProc) Wait() (teststub.Result, error) {
	r, err := e.p.Wait()
	if err != nil {
		return teststub.Result{}, err
	}
	if !r.Exited {
		return teststub.Result{Signal: r.Signal}, nil
	}
	return teststub.Result{Exited: true, ExitCode: r.ExitCode}, nil
}

func (e executorProc) Terminate(grace time.Duration) error { return e.p.Terminate(grace) }

func TestRealExecutorMeetsTheProcessContract(t *testing.T) {
	teststub.ProcessContract(t, func(*testing.T, teststub.Behaviour) teststub.Starter { return executorStarter{launcher.NewExecutor()} })
}

func TestRealExecutorKeepsTheToolInTheCallersProcessGroup(t *testing.T) {
	dir := t.TempDir()
	teststub.LinkTools(t, dir, "orender")
	record := filepath.Join(t.TempDir(), "record.jsonl")
	env := []string{"PATH=" + dir, teststub.EnvScript + "=" + teststub.NewScript(t, teststub.Script{Hang: true, HangSeconds: 30}), teststub.EnvRecord + "=" + record}
	p, err := launcher.NewExecutor().Start(launcher.ExecSpec{Argv: []string{"orender"}, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Terminate(0) })
	rec := waitForRecord(t, record)
	group, err := syscall.Getpgid(rec.PID)
	if err != nil {
		t.Fatal(err)
	}
	if own, _ := syscall.Getpgid(os.Getpid()); group != own {
		t.Errorf("the tool is in process group %d, want the launcher's own %d: a group signal from the runner must reach it", group, own)
	}
	if strconv.Itoa(p.Pid()) != strconv.Itoa(rec.PID) {
		t.Errorf("Pid() = %d, the tool is %d", p.Pid(), rec.PID)
	}
}
