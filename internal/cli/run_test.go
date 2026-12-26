package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/runner"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// TestMain is the one TestMain of the package, internal tests and external alike: a test binary
// started through a symlink named after a tool runs that tool. orender-dispatch is the tool
// itself, as the launcher of a task runs it.
func TestMain(m *testing.M) {
	mains := map[string]func([]string) int{
		"orender":  teststub.Orender,
		"oshader":  teststub.Oshader,
		"otexmake": teststub.Otexmake,
		"orender-dispatch": func(args []string) int {
			streams := cli.Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
			deps := cli.SystemDeps("test")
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

// runRig is a collected bundle, a fake openRender install and the tools linked as the stub.
type runRig struct {
	dir    string // the bundle
	home   string // the fake install
	tools  string // holds the symlink orender-dispatch
	record string
	gauge  string
	env    []string
}

// collectOptions is a collect of the per-frame fixture with one shader and one texture.
func collectOptions(t *testing.T, out string) bundle.CollectOptions {
	t.Helper()
	data, err := filepath.Abs(filepath.Join("..", "bundle", "testdata", "scene-per-frame"))
	if err != nil {
		t.Fatal(err)
	}
	texture := filepath.Join(t.TempDir(), "wood.src")
	if err := os.WriteFile(texture, []byte("source of a texture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return bundle.CollectOptions{
		Out:               out,
		Scenes:            []string{filepath.Join(data, "shot.0001.rib"), filepath.Join(data, "shot.0002.rib"), filepath.Join(data, "shot.0003.rib")},
		Shaders:           []string{filepath.Join(data, "wood.sl")},
		Textures:          []bundle.TextureSpec{{Input: texture, Output: "wood.tx", Mode: bundle.ModeTexture}},
		Name:              "shot",
		OpenRenderVersion: "1.0.0", // the version the stub reports by default
		Threads:           2,
	}
}

// newRunRig collects a bundle in a directory called bundleName and prepares the stub with script.
// The script gets the gauge and writes the manifest's outputs unless it says otherwise.
func newRunRig(t *testing.T, bundleName string, script teststub.Script, mutate func(*bundle.CollectOptions)) *runRig {
	t.Helper()
	root := t.TempDir()
	opts := collectOptions(t, filepath.Join(root, "collected"))
	if mutate != nil {
		mutate(&opts)
	}
	if _, err := bundle.Collect(opts); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	dir := filepath.Join(root, bundleName)
	if err := os.Rename(opts.Out, dir); err != nil {
		t.Fatal(err)
	}
	r := &runRig{dir: dir, home: teststub.FakeInstall(t, teststub.SelfContained), tools: t.TempDir(), record: filepath.Join(root, "records.jsonl"), gauge: filepath.Join(root, "gauge")}
	teststub.LinkTools(t, r.tools, "orender-dispatch")
	script.Gauge = r.gauge
	r.setScript(t, script)
	return r
}

func (r *runRig) setScript(t *testing.T, script teststub.Script) {
	t.Helper()
	script.Gauge = r.gauge
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TESTSTUB_") && !strings.HasPrefix(kv, "ORENDERHOME=") {
			env = append(env, kv)
		}
	}
	r.env = append(env, teststub.EnvScript+"="+teststub.NewScript(t, script), teststub.EnvRecord+"="+r.record)
}

func (r *runRig) getenv(name string) string {
	for i := len(r.env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(r.env[i], name+"="); ok {
			return v
		}
	}
	return ""
}

// deps are the dependencies of a real run over this rig's environment.
func (r *runRig) deps() cli.Deps {
	deps := cli.SystemDeps("test")
	deps.Executable = filepath.Join(r.tools, "orender-dispatch")
	deps.Environ = func() []string { return slices.Clone(r.env) }
	deps.Getenv = r.getenv
	deps.Runner = procexec.NewOpenRenderRunner(r.env)
	return deps
}

type outcome struct {
	code           int
	stdout, stderr string
}

func (r *runRig) run(t *testing.T, deps cli.Deps, args ...string) outcome {
	t.Helper()
	var stdout, stderr bytes.Buffer
	streams := cli.Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
	code := cli.Main(append([]string{"orender-dispatch", "run"}, args...), streams, deps)
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// capacity is --processes and --threads, with --oversubscribe when the machine has fewer cores
// than their product (A-3).
func capacity(t *testing.T, processes, threads int) []string {
	t.Helper()
	args := []string{"--processes", fmt.Sprint(processes), "--threads", fmt.Sprint(threads)}
	if runtime.NumCPU() < processes*threads {
		t.Logf("running with --oversubscribe: %d cores for %d processes of %d threads", runtime.NumCPU(), processes, threads)
		args = append(args, "--oversubscribe")
	}
	return args
}

// withoutProbes are the records of the tools, minus the preflight's orender -v.
func withoutProbes(records []teststub.Record) []teststub.Record {
	var out []teststub.Record
	for _, rec := range records {
		if !slices.Contains(rec.Argv, "-v") {
			out = append(out, rec)
		}
	}
	return out
}

func hasArgPrefix(argv []string, prefixes ...string) bool {
	for _, a := range argv {
		for _, p := range prefixes {
			if strings.HasPrefix(a, p) {
				return true
			}
		}
	}
	return false
}

func okScript() teststub.Script { return teststub.Script{WriteManifestOutputs: true} }

func TestRunStartsNoFrameBeforeEveryPreStepSucceeded(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	args := append(capacity(t, 2, 2), "--openrender-home", r.home, r.dir)
	got := r.run(t, r.deps(), args...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	records := withoutProbes(teststub.ReadRecords(t, r.record))
	var tools []string
	for _, rec := range records {
		tools = append(tools, rec.Argv[0])
	}
	if len(tools) != 5 {
		t.Fatalf("tools started: %q, want oshader, otexmake and three orender", tools)
	}
	for i, name := range tools {
		if (i < 2) != (name != "orender") {
			t.Errorf("tool %d is %s: a frame started before a pre-step, or a pre-step after (order %q)", i, name, tools)
		}
	}
	for _, line := range []string{"run started", "run succeeded: 5 succeeded, 0 failed, 0 cancelled, 0 skipped"} {
		if !strings.Contains(got.stderr, line) {
			t.Errorf("stderr lacks %q:\n%s", line, got.stderr)
		}
	}
	for _, frame := range []int{1, 2, 3} {
		out := filepath.Join(r.dir, fmt.Sprintf("output/shot.%04d.tif", frame))
		if info, err := os.Stat(out); err != nil || info.Size() == 0 {
			t.Errorf("the output of frame %d: %v", frame, err)
		}
	}
}

func TestRunNeverHasMoreThanPProcessesAndGivesEachTThreads(t *testing.T) {
	script := okScript()
	script.WorkMillis = 400
	r := newRunRig(t, "bundle", script, nil)
	args := append(capacity(t, 2, 2), "--openrender-home", r.home, r.dir)
	got := r.run(t, r.deps(), args...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	if g := teststub.ReadGauge(t, r.gauge); g.Max != 2 || g.Current != 0 {
		t.Errorf("gauge = %+v, want at most 2 at once and none left", g)
	}
	renders := 0
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] != "orender" {
			continue
		}
		renders++
		if !slices.Contains(rec.Argv, "-t:2") {
			t.Errorf("orender argv %q lacks -t:2", rec.Argv)
		}
		for _, a := range rec.Argv {
			if a == "-P" || strings.HasPrefix(a, "-P:") || a == "-s" || strings.HasPrefix(a, "-s:") {
				t.Errorf("orender argv %q holds %q: a task never parallelises itself or splits", rec.Argv, a)
			}
		}
	}
	if renders != 3 {
		t.Errorf("%d orender started, want 3", renders)
	}
}

func TestRunDefaultsDegradeOnOneCoreWithoutAnError(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	deps := r.deps()
	deps.NumCPU = func() int { return 1 }
	got := r.run(t, deps, "--openrender-home", r.home, r.dir)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	if !strings.Contains(got.stderr, "1 process x 1 thread") {
		t.Errorf("stderr:\n%s", got.stderr)
	}
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" && !slices.Contains(rec.Argv, "-t:1") {
			t.Errorf("orender argv %q lacks -t:1", rec.Argv)
		}
	}
}

func TestRunRefusesAUserSuppliedProductAboveTheCoresUnlessOversubscribed(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	deps := r.deps()
	deps.NumCPU = func() int { return 4 }
	got := r.run(t, deps, "--processes", "4", "--threads", "4", "--openrender-home", r.home, r.dir)
	if got.code != 2 || !strings.Contains(got.stderr, "--oversubscribe") {
		t.Errorf("exit %d, stderr:\n%s", got.code, got.stderr)
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started before the usage error", n)
	}
	got = r.run(t, deps, "--processes", "4", "--threads", "4", "--oversubscribe", "--openrender-home", r.home, r.dir)
	if got.code != 0 || !strings.Contains(got.stderr, "warning oversubscribed") {
		t.Errorf("with --oversubscribe: exit %d, stderr:\n%s", got.code, got.stderr)
	}
}

func TestRunFailedTasksAreNeverSuccesses(t *testing.T) {
	frame := func(n int) *int { return &n }
	tests := []struct {
		name   string
		script teststub.Script
		extra  []string
		reason string
	}{
		{"exit 0 with the output missing", teststub.Script{Cases: []teststub.Case{{Frame: frame(2), Script: teststub.Script{NoWrites: true}}}, WriteManifestOutputs: true}, nil, "missing_output"},
		{"exit 255", teststub.Script{Cases: []teststub.Case{{Frame: frame(2), Script: teststub.Script{Exit: 255}}}, WriteManifestOutputs: true}, nil, "exit_255"},
		{"exit 1", teststub.Script{Cases: []teststub.Case{{Frame: frame(2), Script: teststub.Script{Exit: 1}}}, WriteManifestOutputs: true}, nil, "exit_1"},
		{"death by a signal", teststub.Script{Cases: []teststub.Case{{Frame: frame(2), Script: teststub.Script{DieBySignal: "SIGKILL"}}}, WriteManifestOutputs: true}, nil, "signal"},
		{"a timeout", teststub.Script{Cases: []teststub.Case{{Frame: frame(2), Script: teststub.Script{Hang: true, HangSeconds: 30}}}, WriteManifestOutputs: true}, []string{"--timeout", "1500ms", "--grace", "1s"}, "timeout"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRunRig(t, "bundle", tc.script, nil)
			// --retries 0: these tests are about how one attempt ends, not about retrying it.
			args := append(capacity(t, 2, 2), "--retries", "0")
			args = append(args, tc.extra...)
			args = append(args, "--openrender-home", r.home, r.dir)
			got := r.run(t, r.deps(), args...)
			if got.code != 4 {
				t.Fatalf("exit %d, want 4\n%s", got.code, got.stderr)
			}
			var line string
			for _, l := range strings.Split(got.stderr, "\n") {
				if strings.HasPrefix(l, "task Render/frame=2 failed") {
					line = l
				}
				if strings.HasPrefix(l, "task Render/frame=2 succeeded") {
					t.Errorf("the failed task is reported as a success: %s", l)
				}
			}
			if line == "" || !strings.Contains(line, ": "+tc.reason) {
				t.Errorf("the line of frame 2 is %q, want the reason %s\n%s", line, tc.reason, got.stderr)
			}
			for _, ok := range []string{"task Render/frame=1 succeeded", "task Render/frame=3 succeeded"} {
				if !strings.Contains(got.stderr, ok) {
					t.Errorf("the independent task did not run to the end: %q is missing\n%s", ok, got.stderr)
				}
			}
			if !strings.Contains(got.stderr, "run failed: 4 succeeded, 1 failed") || !strings.Contains(got.stderr, "exit 4") {
				t.Errorf("closing line missing:\n%s", got.stderr)
			}
		})
	}
}

func TestRunAFrameThatWritesNothingFailsOnItsMissingOutput(t *testing.T) {
	// The stub exits 0 and writes nothing for every frame, as an orender whose -f range matched
	// no frame does (spec edge case).
	r := newRunRig(t, "bundle", teststub.Script{}, nil)
	// --retries 0: the test is about how one attempt ends, not about retrying it.
	got := r.run(t, r.deps(), append(capacity(t, 2, 2), "--retries", "0", "--openrender-home", r.home, r.dir)...)
	if got.code != 4 || strings.Count(got.stderr, "): missing_output") != 3 || !strings.Contains(got.stderr, "output/shot.0001.tif") {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestRunChecksTheBundleBeforeAnythingStarts(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	if err := os.WriteFile(filepath.Join(r.dir, "scene", "shot.0001.rib"), []byte("# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// There is no install either: step 2 (exit 3) comes before step 4 (exit 7).
	deps := r.deps()
	r.env = append(r.env, "PATH=")
	deps.Getenv = r.getenv
	got := r.run(t, deps, r.dir)
	if got.code != 3 {
		t.Errorf("exit %d, want 3\n%s", got.code, got.stderr)
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started for an invalid bundle", n)
	}
}

func TestRunNamesTheThreePlacesWhenOrenderIsFoundNowhere(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	r.env = append(r.env, "PATH="+t.TempDir())
	deps := r.deps()
	got := r.run(t, deps, r.dir)
	if got.code != 7 {
		t.Fatalf("exit %d, want 7\n%s", got.code, got.stderr)
	}
	for _, place := range []string{"--openrender-home", "ORENDERHOME", "PATH"} {
		if !strings.Contains(got.stderr, place) {
			t.Errorf("stderr does not name %s:\n%s", place, got.stderr)
		}
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started without an install", n)
	}
}

func TestRunRefusesWhatItCannotUse(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	tests := []struct {
		name string
		args []string
	}{
		{"an unknown parameter", []string{"--param", "Nope=1"}},
		{"a parameter without a value", []string{"--param", "Frames"}},
		{"a value the definition refuses", []string{"--param", "ThreadsPerTask=0"}},
		{"a range that is not one", []string{"--param", "Frames=banana"}},
		{"a negative timeout", []string{"--timeout", "-1s"}},
		{"a grace of a millisecond", []string{"--grace", "1ms"}},
		{"no bundle", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--openrender-home", r.home}, tc.args...)
			if tc.args != nil {
				args = append(args, r.dir)
			}
			if got := r.run(t, r.deps(), args...); got.code != 2 {
				t.Errorf("exit %d, want 2\n%s", got.code, got.stderr)
			}
		})
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started for a usage error", n)
	}
}

func TestRunParamAndThreadsOverridesReachTheTasks(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	args := append(capacity(t, 1, 2), "--param", "Frames=2", "--openrender-home", r.home, r.dir)
	got := r.run(t, r.deps(), args...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	var frames []int
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" {
			frames = append(frames, rec.Frame)
		}
	}
	if !slices.Equal(frames, []int{2}) {
		t.Errorf("frames rendered = %v, want only 2", frames)
	}
}

func TestRunReadsTheBundlesOwnTemplateAndValues(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), func(o *bundle.CollectOptions) { o.Threads = 3 })
	args := []string{"--processes", "1"}
	if runtime.NumCPU() < 3 {
		t.Logf("running with --oversubscribe: %d cores for 3 threads", runtime.NumCPU())
		args = append(args, "--oversubscribe")
	}
	got := r.run(t, r.deps(), append(args, "--openrender-home", r.home, r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	seen := 0
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" {
			seen++
			if !slices.Contains(rec.Argv, "-t:3") {
				t.Errorf("orender argv %q lacks -t:3, the bundle's own ThreadsPerTask", rec.Argv)
			}
		}
	}
	if seen != 3 {
		t.Errorf("%d orender started", seen)
	}
}

// editTemplate changes the bundle's template.json and records the new size and hash in the
// manifest, so that the bundle still verifies.
func editTemplate(t *testing.T, dir string, edit func(string) string) {
	t.Helper()
	path := filepath.Join(dir, bundle.TemplateFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := edit(string(data))
	if changed == string(data) {
		t.Fatal("the edit changed nothing")
	}
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, bundle.ManifestFile)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := bundle.DecodeManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for i, f := range manifest.Files {
		if f.Path == bundle.TemplateFile {
			sum := sha256.Sum256([]byte(changed))
			manifest.Files[i].Size, manifest.Files[i].SHA256, found = int64(len(changed)), hex.EncodeToString(sum[:]), true
		}
	}
	if !found {
		t.Fatalf("the manifest does not list %s", bundle.TemplateFile)
	}
	if raw, err = manifest.Encode(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunReadsTheTemplateOfTheBundleItselfAndNoOther(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	// Only this bundle's template.json says 4: parameter_values.json says 2, and a template made
	// again from the parameters would too.
	editTemplate(t, r.dir, func(s string) string {
		return strings.ReplaceAll(s, `"{{Param.ThreadsPerTask}}"`, `"4"`)
	})
	got := r.run(t, r.deps(), append(capacity(t, 1, 4), "--openrender-home", r.home, r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	seen := 0
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" {
			seen++
			if !slices.Contains(rec.Argv, "-t:4") {
				t.Errorf("orender argv %q lacks -t:4, which only the bundle's template.json says", rec.Argv)
			}
		}
	}
	if seen != 3 {
		t.Errorf("%d orender started", seen)
	}
}

func TestRunAPathWithASpaceAndANonASCIICharacterIsUsedAsWritten(t *testing.T) {
	const name = "my bundle é"
	r := newRunRig(t, name, okScript(), nil)
	got := r.run(t, r.deps(), append(capacity(t, 2, 2), "--openrender-home", r.home, r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	want, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		seen++
		cwd, err := filepath.EvalSymlinks(rec.Cwd)
		if err != nil || cwd != want {
			t.Errorf("%s ran in %q (%v), want %q", rec.Argv[0], rec.Cwd, err, want)
		}
		// Byte for byte, nothing normalised: a Unicode normalisation of the é would differ here.
		if filepath.Base(rec.Cwd) != name {
			t.Errorf("%s ran in a directory called %q, want %q byte for byte", rec.Argv[0], filepath.Base(rec.Cwd), name)
		}
		// The tools' own argument vectors hold only bundle-relative paths: the bundle's path
		// reaches them as their working directory, which the check above compares.
		for _, a := range rec.Argv[1:] {
			if filepath.IsAbs(a) || strings.Contains(a, "bundle") {
				t.Errorf("%s argv %q holds the bundle path in %q", rec.Argv[0], rec.Argv, a)
			}
		}
	}
	if seen != 5 {
		t.Errorf("%d tools started, want 5", seen)
	}
	if !strings.Contains(got.stderr, name) {
		t.Errorf("the run event does not carry the path as written:\n%s", got.stderr)
	}
}

func TestRunInterruptedCancelsAndExitsFive(t *testing.T) {
	one := func(n int) teststub.Case {
		return teststub.Case{Frame: &n, Script: teststub.Script{Hang: true, HangSeconds: 30}}
	}
	script := teststub.Script{WriteManifestOutputs: true, Cases: []teststub.Case{one(1), one(2), one(3)}}
	r := newRunRig(t, "bundle", script, nil)
	signals := make(chan os.Signal, 1)
	deps := r.deps()
	deps.Notify = func(...os.Signal) (<-chan os.Signal, func()) { return signals, func() {} }
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			for _, rec := range withoutProbes(readRecordsQuietly(r.record)) {
				// A record being written may read back whole or as nothing: skip an empty one.
				if len(rec.Argv) > 0 && rec.Argv[0] == "orender" {
					signals <- syscall.SIGINT
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	began := time.Now()
	got := r.run(t, deps, append(capacity(t, 2, 2), "--grace", "1s", "--openrender-home", r.home, r.dir)...)
	if got.code != 5 {
		t.Fatalf("exit %d, want 5\n%s", got.code, got.stderr)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("the run took %v to end after the interrupt", took)
	}
	if !strings.Contains(got.stderr, "run cancelled:") {
		t.Errorf("stderr:\n%s", got.stderr)
	}
}

// readRecordsQuietly reads the records from a goroutine of the test, where t cannot be used.
func readRecordsQuietly(path string) []teststub.Record {
	rt := &quietT{}
	return teststub.ReadRecords(rt, path)
}

// quietT is a testing.TB that records a failure instead of ending the test.
type quietT struct{ testing.TB }

func (q *quietT) Helper()               {}
func (q *quietT) Fatalf(string, ...any) {}
func (q *quietT) Errorf(string, ...any) {}

func TestRunWithoutOpenrenderHomeLooksTheInstallUp(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	r.env = append(r.env, "ORENDERHOME="+r.home)
	got := r.run(t, r.deps(), append(capacity(t, 2, 2), r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestRunWarnsOfAVersionThatDiffersAndContinues(t *testing.T) {
	r := newRunRig(t, "bundle", teststub.Script{WriteManifestOutputs: true, Version: "1.1.0"}, nil)
	got := r.run(t, r.deps(), append(capacity(t, 2, 2), "--openrender-home", r.home, r.dir)...)
	if got.code != 0 || !strings.Contains(got.stderr, "installed openRender 1.1.0 differs from the bundle's 1.0.0") {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestTheProcessStarterMeetsTheProcessContract(t *testing.T) {
	teststub.ProcessContract(t, func(*testing.T, teststub.Behaviour) teststub.Starter { return starterAdapter{cli.NewProcessStarter()} })
}

// starterAdapter adapts the runner's ProcessStarter to the process contract's Starter.
type starterAdapter struct{ s runner.ProcessStarter }

type procAdapter struct{ p runner.Process }

func (a starterAdapter) Start(spec teststub.Spec) (teststub.Proc, error) {
	p, err := a.s.Start(runner.StartSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, runner.ErrNotFound) {
		return nil, errors.Join(teststub.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return procAdapter{p}, nil
}

func (a procAdapter) Wait() (teststub.Result, error) {
	r, err := a.p.Wait()
	if err != nil {
		return teststub.Result{}, err
	}
	if !r.Exited {
		return teststub.Result{Signal: r.Signal}, nil
	}
	return teststub.Result{Exited: true, ExitCode: r.ExitCode}, nil
}

func (a procAdapter) Terminate(grace time.Duration) error { return a.p.Terminate(grace) }

func TestRunParamThreadsPerTaskIsUserSuppliedLikeThreads(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	deps := r.deps()
	deps.NumCPU = func() int { return 4 }
	got := r.run(t, deps, "--param", "ThreadsPerTask=8", "--openrender-home", r.home, r.dir)
	if got.code != 2 || !strings.Contains(got.stderr, "--oversubscribe") {
		t.Errorf("exit %d, want 2 naming --oversubscribe\n%s", got.code, got.stderr)
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started before the usage error", n)
	}
	got = r.run(t, deps, "--param", "ThreadsPerTask=8", "--oversubscribe", "--openrender-home", r.home, r.dir)
	if got.code != 0 || !strings.Contains(got.stderr, "warning oversubscribed") {
		t.Errorf("with --oversubscribe: exit %d\n%s", got.code, got.stderr)
	}
}

func TestRunTheBundlesOwnThreadsAboveTheCoresDegradesWithoutAnError(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), func(o *bundle.CollectOptions) { o.Threads = 8 })
	deps := r.deps()
	deps.NumCPU = func() int { return 4 }
	got := r.run(t, deps, "--openrender-home", r.home, r.dir)
	if got.code != 0 || strings.Contains(got.stderr, "warning") {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" && !slices.Contains(rec.Argv, "-t:4") {
			t.Errorf("orender argv %q lacks -t:4", rec.Argv)
		}
	}
}

// failingRunner is an openrender.Runner whose program fails.
type failingRunner struct{}

func (failingRunner) Output(context.Context, []string, time.Duration) ([]byte, error) {
	return nil, errors.New("orender -v exited with status 3")
}

func TestRunWarnsOnceWhenTheVersionCannotBeReadAndContinues(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	deps := r.deps()
	deps.Runner = failingRunner{}
	got := r.run(t, deps, append(capacity(t, 2, 2), "--openrender-home", r.home, r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	if n := strings.Count(got.stderr, "warning openrender_version_unreadable: could not read the openRender version: "); n != 1 || !strings.Contains(got.stderr, "orender -v exited with status 3") {
		t.Errorf("%d warnings of the unreadable version\n%s", n, got.stderr)
	}
	if strings.Contains(got.stderr, "openrender_version_mismatch") {
		t.Errorf("a mismatch is reported although no version was read:\n%s", got.stderr)
	}
}
