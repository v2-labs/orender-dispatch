package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// simExec is a launcher.Executor that runs nothing: it answers from the stub script in the
// environment it is given, and lets a test act when a tool "starts".
type simExec struct {
	mu      sync.Mutex
	started [][]string
	onStart func(launcher.ExecSpec)
}

type simProc struct{ teststub.Proc }

func (s *simExec) Start(spec launcher.ExecSpec) (launcher.Process, error) {
	s.mu.Lock()
	s.started = append(s.started, spec.Argv)
	s.mu.Unlock()
	if s.onStart != nil {
		s.onStart(spec)
	}
	proc, err := teststub.StartSimulated(teststub.Spec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, teststub.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", procexec.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return simProc{proc}, nil
}

func (simProc) Pid() int { return 1 }
func (p simProc) Signal(sig os.Signal) error {
	name := map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT"}[sig]
	p.Proc.(interface{ Deliver(string) }).Deliver(name)
	return nil
}
func (p simProc) Wait() (launcher.ExecResult, error) {
	r, err := p.Proc.Wait()
	return launcher.ExecResult{Exited: r.Exited, ExitCode: r.ExitCode, Signal: r.Signal}, err
}

// launchBundle writes a bundle with a manifest of frames 1 to 3 and returns its root.
func launchBundle(t *testing.T) string {
	t.Helper()
	m := bundle.Manifest{
		Format: bundle.ManifestFormat, Version: bundle.ManifestVersion, OpenRenderVersion: "1.0.0-dev",
		Scene:  bundle.Scene{Layout: bundle.LayoutPerFrame, Pattern: "scene/shot.####.rib", Padding: 4},
		Frames: "1-3",
		Outputs: map[string][]string{
			"1": {"output/shot.0001.tif"}, "2": {"output/shot.0002.tif"}, "3": {"output/shot.0003.tif"},
		},
		Directories: []bundle.DirEntry{
			{Path: bundle.OutputDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.GeneratedDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.RunDir, Contents: bundle.ContentsIgnored},
		},
		Presteps: bundle.Presteps{
			Shaders:  []bundle.ShaderJob{{Source: "wood.sl", Output: "wood.rslo", Format: bundle.FormatRslo, Includes: []string{}}},
			Textures: []bundle.TextureJob{{Input: "wood.tif", Output: "wood.tx", Mode: bundle.ModeTexture, Options: []string{}}},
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

type launchRig struct {
	exec *simExec
	deps Deps
	home string
	root string
}

func newLaunchRig(t *testing.T, script teststub.Script) *launchRig {
	t.Helper()
	exec := &simExec{}
	tmp := t.TempDir()
	scriptPath := teststub.NewScript(t, script)
	rig := &launchRig{exec: exec, home: teststub.FakeInstall(t, teststub.SelfContained), root: launchBundle(t)}
	rig.deps = Deps{
		Getenv:    func(string) string { return "" },
		LookPath:  func(string, string) (string, error) { return "", errors.New("not on PATH") },
		Stat:      OSStat{},
		Executor:  exec,
		MkdirTemp: func(dir, pattern string) (string, error) { return os.MkdirTemp(tmp, pattern) },
		Environ:   func() []string { return []string{"PATH=/usr/bin", teststub.EnvScript + "=" + scriptPath} },
	}
	return rig
}

func (r *launchRig) renderArgs(extra ...string) []string {
	return append([]string{"launch", "render", "--bundle", r.root, "--output", filepath.Join(r.root, "output"),
		"--generated", filepath.Join(r.root, "generated"), "--frame", "2", "--threads", "2", "--openrender-home", r.home}, extra...)
}

func (r *launchRig) run(t *testing.T, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(append([]string{"orender-dispatch"}, args...), Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, r.deps)
	return result{code: code, stdout: stdout.String(), err: stderr.String()}
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

func TestLaunchRenderExitCodesAreTheLaunchers(t *testing.T) {
	tests := []struct {
		name   string
		script teststub.Script
		write  []string
		want   int
		result string
	}{
		{"success", teststub.Script{}, []string{"output/shot.0002.tif"}, 0, "ok"},
		{"exit 1", teststub.Script{Exit: 1}, nil, 21, "exit-1"},
		{"exit 255", teststub.Script{Exit: 255}, nil, 22, "exit-255"},
		{"another status", teststub.Script{Exit: 9}, nil, 23, "exit-other"},
		{"a signal", teststub.Script{DieBySignal: "SIGKILL"}, nil, 24, "signal"},
		{"a missing output", teststub.Script{}, nil, 25, "missing-output"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newLaunchRig(t, tc.script)
			rig.exec.onStart = func(spec launcher.ExecSpec) {
				for _, name := range tc.write {
					os.MkdirAll(filepath.Join(spec.Dir, filepath.Dir(name)), 0o755)
					os.WriteFile(filepath.Join(spec.Dir, name), []byte("image"), 0o644)
				}
			}
			got := rig.run(t, rig.renderArgs()...)
			if got.code != tc.want {
				t.Fatalf("exit %d, want %d; stderr:\n%s", got.code, tc.want, got.err)
			}
			if line := lastLine(got.err); !strings.HasPrefix(line, "orender-dispatch launch: "+tc.result) {
				t.Errorf("the last line of stderr is %q, want the result %s", line, tc.result)
			}
			if got.stdout != "" {
				t.Errorf("stdout = %q: launch has no output of its own", got.stdout)
			}
		})
	}
}

func TestLaunchEmptyOutputIsExit26(t *testing.T) {
	rig := newLaunchRig(t, teststub.Script{})
	rig.exec.onStart = func(spec launcher.ExecSpec) {
		os.MkdirAll(filepath.Join(spec.Dir, "output"), 0o755)
		os.WriteFile(filepath.Join(spec.Dir, "output/shot.0002.tif"), nil, 0o644)
	}
	if got := rig.run(t, rig.renderArgs()...); got.code != 26 {
		t.Fatalf("exit %d, want 26; stderr:\n%s", got.code, got.err)
	}
}

func TestLaunchEnvironmentAndConfigurationErrors(t *testing.T) {
	t.Run("openRender is not found: 20", func(t *testing.T) {
		rig := newLaunchRig(t, teststub.Script{})
		args := rig.renderArgs()
		args[len(args)-1] = filepath.Join(t.TempDir(), "no-such-home")
		got := rig.run(t, args...)
		if got.code != 20 || len(rig.exec.started) != 0 {
			t.Fatalf("exit %d, %d tools started; stderr:\n%s", got.code, len(rig.exec.started), got.err)
		}
	})
	t.Run("an install with no displays directory: 20", func(t *testing.T) {
		rig := newLaunchRig(t, teststub.Script{})
		if err := os.RemoveAll(filepath.Join(rig.home, "displays")); err != nil {
			t.Fatal(err)
		}
		got := rig.run(t, rig.renderArgs()...)
		if got.code != 20 || len(rig.exec.started) != 0 || !strings.Contains(got.err, "displays") {
			t.Fatalf("exit %d, %d tools started; stderr:\n%s", got.code, len(rig.exec.started), got.err)
		}
	})
	t.Run("a bundle with no manifest: 3", func(t *testing.T) {
		rig := newLaunchRig(t, teststub.Script{})
		rig.root = t.TempDir()
		if got := rig.run(t, rig.renderArgs()...); got.code != 3 {
			t.Fatalf("exit %d; stderr:\n%s", got.code, got.err)
		}
	})
	t.Run("a frame that is not in the manifest: 3", func(t *testing.T) {
		rig := newLaunchRig(t, teststub.Script{})
		args := rig.renderArgs()
		for i, arg := range args {
			if arg == "--frame" {
				args[i+1] = "9"
			}
		}
		if got := rig.run(t, args...); got.code != 3 || len(rig.exec.started) != 0 {
			t.Fatalf("exit %d; stderr:\n%s", got.code, got.err)
		}
	})
}

func TestLaunchShadersAndTexturesModes(t *testing.T) {
	for _, mode := range []string{"shaders", "textures"} {
		t.Run(mode, func(t *testing.T) {
			rig := newLaunchRig(t, teststub.Script{})
			rig.exec.onStart = func(spec launcher.ExecSpec) {
				out := spec.Argv[len(spec.Argv)-1]
				if mode == "shaders" {
					for i, arg := range spec.Argv {
						if arg == "-o" {
							out = spec.Argv[i+1]
						}
					}
				}
				os.MkdirAll(filepath.Join(spec.Dir, filepath.Dir(out)), 0o755)
				os.WriteFile(filepath.Join(spec.Dir, out), []byte("object"), 0o644)
			}
			got := rig.run(t, "launch", mode, "--bundle", rig.root, "--generated", filepath.Join(rig.root, "generated"), "--openrender-home", rig.home)
			if got.code != 0 || len(rig.exec.started) != 1 {
				t.Fatalf("exit %d, %d tools started; stderr:\n%s", got.code, len(rig.exec.started), got.err)
			}
			if tool := filepath.Base(rig.exec.started[0][0]); (mode == "shaders") != (tool == "oshader") {
				t.Errorf("mode %s started %s", mode, tool)
			}
		})
	}
}

func TestLaunchOpenRenderHomeAutoUsesTheEnvironment(t *testing.T) {
	rig := newLaunchRig(t, teststub.Script{})
	rig.deps.Getenv = func(name string) string {
		if name == "ORENDERHOME" {
			return rig.home
		}
		return ""
	}
	rig.exec.onStart = func(spec launcher.ExecSpec) {
		os.MkdirAll(filepath.Join(spec.Dir, "output"), 0o755)
		os.WriteFile(filepath.Join(spec.Dir, "output/shot.0002.tif"), []byte("x"), 0o644)
	}
	args := rig.renderArgs()
	args[len(args)-1] = launcher.HomeAuto
	if got := rig.run(t, args...); got.code != 0 {
		t.Fatalf("exit %d; stderr:\n%s", got.code, got.err)
	}
	var _ openrender.Getenv = rig.deps.Getenv
}

func TestLaunchUsageErrorsExitTwo(t *testing.T) {
	rig := newLaunchRig(t, teststub.Script{})
	tests := []struct {
		name string
		args []string
		say  string
	}{
		{"no mode", []string{"launch"}, "subcommand"},
		{"an unknown mode", []string{"launch", "bake"}, "bake"},
		{"a missing option", []string{"launch", "shaders", "--bundle", "/b", "--generated", "/b/g"}, "--openrender-home"},
		{"render options in a pre-step mode", []string{"launch", "shaders", "--bundle", "/b", "--generated", "/b/g", "--openrender-home", "auto", "--frame", "1"}, "frame"},
		{"a json form launch does not have", append(rig.renderArgs(), "--json"), "json"},
		{"an operand", append(rig.renderArgs(), "extra"), "extra"},
		{"a mode after its options", []string{"launch", "--bundle", "/b", "render"}, "options come after"},
		{"a threads value of zero", append(rig.renderArgs(), "--threads", "0"), "threads"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := rig.run(t, tc.args...)
			if got.code != ExitUsage || got.stdout != "" || !strings.Contains(got.err, tc.say) {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2 and a message with %q", got.code, got.stdout, got.err, tc.say)
			}
			if len(rig.exec.started) != 0 {
				t.Error("a usage error started a tool")
			}
		})
	}
}

func TestLaunchHelpListsTheModes(t *testing.T) {
	got := runMain(t, "dev", "launch", "--help")
	if got.code != 0 {
		t.Fatalf("exit %d", got.code)
	}
	for _, mode := range []string{"render", "shaders", "textures"} {
		if !strings.Contains(got.stdout, mode) {
			t.Errorf("the help of launch does not list %s:\n%s", mode, got.stdout)
		}
	}
	help := runMain(t, "dev", "launch", "render", "--help")
	if help.code != 0 || !strings.Contains(help.stdout, "--openrender-home") || strings.Contains(help.stdout, "--json") {
		t.Errorf("render help (exit %d):\n%s", help.code, help.stdout)
	}
}

func TestLaunchLogRecordHoldsTheArgumentsAsGiven(t *testing.T) {
	rig := newLaunchRig(t, teststub.Script{})
	args := []string{"launch", "render", "--threads=2", "--frame", "2", "--bundle", rig.root, "--output", filepath.Join(rig.root, "output"),
		"--generated", filepath.Join(rig.root, "generated"), "--openrender-home", rig.home}
	got := rig.run(t, args...)
	want := `args: "launch" "render" "--threads=2" "--frame" "2" "--bundle" "` + rig.root + `"`
	if !strings.Contains(got.err, want) {
		t.Errorf("the record does not hold the arguments in the order and the form they were given (%s):\n%s", want, got.err)
	}
}
