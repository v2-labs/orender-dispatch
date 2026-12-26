package e2e_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// The end-to-end test (FR-051, P-22): it renders the ten-frame scene of testdata with a real
// openRender through the local runner, renders the same frames directly with orender in the
// environment the launcher gives it, and compares every pixel. It is a characterisation test of
// the finished tool, not a red-first one. Where no openRender is installed it is skipped, visibly.

// TestMain makes the test binary the tool itself when a task's launcher starts it under the name
// orender-dispatch. Only that tool is a stub here: orender, oshader and otexmake are the install's
// own.
func TestMain(m *testing.M) {
	mains := map[string]func([]string) int{
		"orender-dispatch": func(args []string) int {
			streams := cli.Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
			deps := cli.SystemDeps("e2e")
			// The path the tool was started as, never os.Executable(): on Linux that is the test
			// binary, which would run the whole suite again in every task.
			if self, err := filepath.Abs(os.Args[0]); err == nil {
				deps.Executable = self
			}
			return cli.Main(append([]string{os.Args[0]}, args...), streams, deps)
		},
	}
	if handled, code := teststub.Dispatch(mains); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

const (
	// frameCount is the number of frames of the scene, in both layouts.
	frameCount = 10
	// processes and threads are P and T of the runner (spec US3 scenario 7): P times T is 4.
	processes, threads = 2, 2
	// otherThreads is the second thread count the direct renders are repeated at (SC-003).
	otherThreads = 1
	// renderTimeout bounds one direct orender run and the whole of one run of the runner.
	renderTimeout = 10 * time.Minute
)

// layoutCase is one of the two layouts of the scene: one RIB per frame, and one RIB for the sequence.
type layoutCase struct {
	name   string
	layout string
	scenes func(t *testing.T) []string
}

func layouts() []layoutCase {
	glob := func(pattern string) func(t *testing.T) []string {
		return func(t *testing.T) []string {
			t.Helper()
			files, err := filepath.Glob(filepath.Join("testdata", pattern))
			if err != nil || len(files) == 0 {
				t.Fatalf("no fixture matches testdata/%s (%v)", pattern, err)
			}
			slices.Sort(files)
			for i, f := range files {
				abs, err := filepath.Abs(f)
				if err != nil {
					t.Fatal(err)
				}
				files[i] = abs
			}
			return files
		}
	}
	return []layoutCase{
		{"per-frame", bundle.LayoutPerFrame, glob("per-frame/frame.*.rib")},
		{"sequence", bundle.LayoutSequence, glob("sequence/scene.rib")},
	}
}

// findInstall locates the openRender the test renders with, or skips. It reads the environment
// and the PATH as the tool does and installs nothing.
func findInstall(t *testing.T) openrender.Install {
	t.Helper()
	install, err := openrender.Locate("auto", os.Getenv, procexec.LookPath, cli.OSStat{})
	switch {
	case errors.Is(err, openrender.ErrNotFound):
		t.Skip("no openRender installation found: " + err.Error())
	case err != nil:
		t.Fatalf("an openRender was found but cannot be used: %v", err)
	}
	return install
}

// pixels is a decoded image: its bounds and the colour of every pixel.
type pixels struct {
	img image.Image
}

func readPNG(t *testing.T, file string) pixels {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the image was not written: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s is not a PNG: %v", file, err)
	}
	if b := img.Bounds(); b.Dx() == 0 || b.Dy() == 0 {
		t.Fatalf("%s has no pixels: %v", file, b)
	}
	return pixels{img}
}

// equal reports whether two images have the same bounds and the same colour at every pixel, and
// otherwise says where they first differ.
func (p pixels) equal(q pixels) (bool, string) {
	if p.img.Bounds() != q.img.Bounds() {
		return false, fmt.Sprintf("the bounds differ: %v and %v", p.img.Bounds(), q.img.Bounds())
	}
	b := p.img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, a1 := p.img.At(x, y).RGBA()
			r2, g2, b2, a2 := q.img.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				return false, fmt.Sprintf("the pixel (%d, %d) differs: (%d,%d,%d,%d) and (%d,%d,%d,%d)", x, y, r1, g1, b1, a1, r2, g2, b2, a2)
			}
		}
	}
	return true, ""
}

// copyTree copies the files and directories of src to dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copying %s to %s: %v", src, dst, err)
	}
}

// scenario is one layout's collected bundle, with the manifest it was collected with.
type scenario struct {
	install  openrender.Install
	version  string
	pristine string // the bundle as collect wrote it; every use takes a copy
	loaded   bundle.Loaded
	tools    string // holds the symlink orender-dispatch that a task's launcher starts
}

func newScenario(t *testing.T, install openrender.Install, version string, lc layoutCase) *scenario {
	t.Helper()
	root := t.TempDir()
	pristine := filepath.Join(root, "pristine")
	_, err := bundle.Collect(bundle.CollectOptions{
		Out:               pristine,
		Layout:            lc.layout,
		Scenes:            lc.scenes(t),
		OpenRenderVersion: version,
		Threads:           threads,
		Install:           &install,
	})
	if err != nil {
		t.Fatalf("collecting the %s scene: %v", lc.name, err)
	}
	loaded, err := bundle.Load(os.DirFS(pristine))
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= frameCount; n++ {
		if len(loaded.Manifest.FrameOutputs(n)) == 0 {
			t.Fatalf("the manifest lists no output for frame %d", n)
		}
	}
	tools := t.TempDir()
	teststub.LinkTools(t, tools, "orender-dispatch")
	return &scenario{install: install, version: version, pristine: pristine, loaded: loaded, tools: tools}
}

// bundleCopy is a fresh copy of the collected bundle.
func (s *scenario) bundleCopy(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bundle")
	copyTree(t, s.pristine, dir)
	return dir
}

// runnerEnv is the environment the runner and its tasks get: this process's, with ORENDERHOME
// set to extra when it is not empty.
func runnerEnv(extra string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "ORENDERHOME=") {
			env = append(env, kv)
		}
	}
	if extra != "" {
		env = append(env, "ORENDERHOME="+extra)
	}
	return env
}

// runRunner runs the bundle through the runner at P times T, with --oversubscribe where the host
// has fewer cores than that (A-3), and returns the exit code and what it wrote to stderr.
func (s *scenario) runRunner(t *testing.T, dir, workerHome string, extra ...string) (int, string) {
	t.Helper()
	args := []string{"orender-dispatch", "run", "--processes", fmt.Sprint(processes), "--threads", fmt.Sprint(threads)}
	if runtime.NumCPU() < processes*threads {
		t.Logf("running with --oversubscribe: %d cores for %d processes of %d threads", runtime.NumCPU(), processes, threads)
		args = append(args, "--oversubscribe")
	}
	args = append(args, "--openrender-home", s.install.Home)
	args = append(args, extra...)
	args = append(args, dir)

	env := runnerEnv(workerHome)
	deps := cli.SystemDeps("e2e")
	deps.Executable = filepath.Join(s.tools, "orender-dispatch")
	deps.Environ = func() []string { return slices.Clone(env) }
	deps.Getenv = func(name string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if v, ok := strings.CutPrefix(env[i], name+"="); ok {
				return v
			}
		}
		return ""
	}
	var stdout, stderr bytes.Buffer
	streams := cli.Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
	done := make(chan int, 1)
	go func() { done <- cli.Main(args, streams, deps) }()
	select {
	case code := <-done:
		return code, stderr.String()
	case <-time.After(renderTimeout):
		t.Fatalf("the run did not end within %v", renderTimeout)
		return 0, ""
	}
}

// renderDirect renders one frame of the bundle in dir with orender itself, as the launcher would
// run it: the same working directory, argument vector, environment and generated .orenderrc.
func (s *scenario) renderDirect(t *testing.T, dir string, frame, threadCount int, scene string, environ []string) {
	t.Helper()
	req := launcher.Request{
		Mode:           launcher.ModeRender,
		BundleRoot:     dir,
		OutputDir:      filepath.Join(dir, "output"),
		GeneratedDir:   filepath.Join(dir, "generated"),
		Frame:          frame,
		Threads:        threadCount,
		OpenRenderHome: s.install.Home,
	}
	direct, err := launcher.DirectRun(req, s.install, environ, cli.OSStat{})
	if err != nil {
		t.Fatalf("DirectRun: %v", err)
	}
	// orender creates no directory for a Display: the launcher makes OutputDir for the
	// runner, so a direct render makes it here.
	if err := os.MkdirAll(filepath.Join(dir, "output"), 0o755); err != nil {
		t.Fatal(err)
	}
	private := t.TempDir()
	if err := os.WriteFile(filepath.Join(private, ".orenderrc"), []byte(direct.RC), 0o600); err != nil {
		t.Fatal(err)
	}
	argv := []string{"-t:" + fmt.Sprint(threadCount)}
	if s.loaded.Manifest.Scene.Layout == bundle.LayoutSequence {
		argv = append(argv, "-f", fmt.Sprint(frame))
	}
	argv = append(argv, scene)
	ctx, cancel := context.WithTimeout(context.Background(), renderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.install.Orender, argv...)
	cmd.Dir = dir
	cmd.Env = append(slices.Clone(direct.Env), "ORENDERHOME="+private)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("orender %s: %v\n%s", strings.Join(argv, " "), err, out)
	}
}

func TestEndToEnd(t *testing.T) {
	install := findInstall(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	version, err := openrender.ProbeVersion(ctx, procexec.NewOpenRenderRunner(os.Environ()), install.Orender)
	if err != nil {
		t.Fatalf("asking %s for its version: %v", install.Orender, err)
	}
	t.Logf("rendering with %s, openRender %s", install.Orender, version)

	for _, lc := range layouts() {
		t.Run(lc.name, func(t *testing.T) {
			s := newScenario(t, install, version, lc)

			// The runner renders the ten frames at P times T.
			runDir := s.bundleCopy(t)
			if code, stderr := s.runRunner(t, runDir, ""); code != 0 {
				t.Fatalf("the run exited %d\n%s", code, stderr)
			}
			ran := map[int]pixels{}
			for n := 1; n <= frameCount; n++ {
				outputs := s.loaded.Manifest.FrameOutputs(n)
				ran[n] = readPNG(t, filepath.Join(runDir, filepath.FromSlash(outputs[0])))
			}

			// The ten frames differ from each other, so a blank output cannot pass.
			for i := 1; i <= frameCount; i++ {
				for j := i + 1; j <= frameCount; j++ {
					if same, _ := ran[i].equal(ran[j]); same {
						t.Errorf("frames %d and %d are the same image", i, j)
					}
				}
			}

			// Each frame rendered directly, at two thread counts, equals the runner's.
			for _, threadCount := range []int{threads, otherThreads} {
				t.Run(fmt.Sprintf("direct at -t:%d", threadCount), func(t *testing.T) {
					dir := s.bundleCopy(t)
					equal := 0
					for n := 1; n <= frameCount; n++ {
						s.renderDirect(t, dir, n, threadCount, s.loaded.Manifest.FrameScene(n), os.Environ())
						outputs := s.loaded.Manifest.FrameOutputs(n)
						got := readPNG(t, filepath.Join(dir, filepath.FromSlash(outputs[0])))
						if same, why := got.equal(ran[n]); !same {
							t.Errorf("frame %d, direct at -t:%d, differs from the runner's: %s", n, threadCount, why)
							continue
						}
						equal++
					}
					t.Logf("%d of %d frames equal at -t:%d", equal, frameCount, threadCount)
				})
			}

			t.Run("a worker .orenderrc under a fake ORENDERHOME changes nothing", func(t *testing.T) {
				fake := t.TempDir()
				rc := "# a worker's own configuration, which the launcher must keep out of the render\n"
				for _, kind := range []string{"shader", "texture", "archive", "display", "procedural", "geometry"} {
					rc += fmt.Sprintf("Option \"searchpath\" %q [%q]\n", kind, filepath.Join(fake, "no-"+kind))
				}
				if err := os.WriteFile(filepath.Join(fake, ".orenderrc"), []byte(rc), 0o644); err != nil {
					t.Fatal(err)
				}
				dir := s.bundleCopy(t)
				if code, stderr := s.runRunner(t, dir, fake, "--param", "Frames=1"); code != 0 {
					t.Fatalf("the run exited %d\n%s", code, stderr)
				}
				outputs := s.loaded.Manifest.FrameOutputs(1)
				got := readPNG(t, filepath.Join(dir, filepath.FromSlash(outputs[0])))
				if same, why := got.equal(ran[1]); !same {
					t.Errorf("frame 1 with a worker .orenderrc differs from frame 1 without one: %s", why)
				}
			})

			t.Run("a shipped Display type loads from the install's display directory", func(t *testing.T) {
				displays := s.install.SearchDirs[openrender.SearchDisplay][0]
				entries, err := os.ReadDir(displays)
				if err != nil {
					t.Fatalf("the install's display directory %s: %v", displays, err)
				}
				var driver string
				for _, e := range entries {
					if name, ok := strings.CutSuffix(e.Name(), ".dsply"); ok && !e.IsDir() {
						driver = name
						break
					}
				}
				if driver == "" {
					t.Skipf("the install's display directory %s holds no *.dsply driver to load", displays)
				}
				dir := s.bundleCopy(t)
				scene := filepath.Join(dir, "scene", "display-driver.rib")
				source, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(s.loaded.Manifest.FrameScene(1))))
				if err != nil {
					t.Fatal(err)
				}
				var lines []string
				replaced := false
				for _, line := range strings.Split(string(source), "\n") {
					if strings.HasPrefix(strings.TrimSpace(line), "Display ") && !replaced {
						line = fmt.Sprintf("  Display \"output/driver.out\" %q \"rgb\"", driver)
						replaced = true
					}
					lines = append(lines, line)
				}
				if !replaced {
					t.Fatal("the first frame's scene has no Display statement")
				}
				if err := os.WriteFile(scene, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
					t.Fatal(err)
				}
				// The private ORENDERHOME holds only the generated .orenderrc, so the driver can
				// come from nowhere but the install's own display directory.
				s.renderDirect(t, dir, 1, threads, "scene/display-driver.rib", os.Environ())
				info, err := os.Stat(filepath.Join(dir, "output", "driver.out"))
				if err != nil || info.Size() == 0 {
					t.Fatalf("the %q display wrote no output (%v)", driver, err)
				}
			})
		})
	}
}
