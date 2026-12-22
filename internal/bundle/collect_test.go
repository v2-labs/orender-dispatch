package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

func absTestdata(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// collectOptions returns the options of a collect of the per-frame fixture into a new directory.
func collectOptions(t *testing.T) CollectOptions {
	t.Helper()
	return CollectOptions{
		Out: filepath.Join(t.TempDir(), "bundle"),
		Scenes: []string{
			absTestdata(t, "scene-per-frame/shot.0001.rib"),
			absTestdata(t, "scene-per-frame/shot.0002.rib"),
			absTestdata(t, "scene-per-frame/shot.0003.rib"),
		},
		Name:              "shot",
		OpenRenderVersion: "1.0.0-dev",
	}
}

func mustCollect(t *testing.T, opts CollectOptions) Report {
	t.Helper()
	report, err := Collect(opts)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	return report
}

func readManifest(t *testing.T, out string) Manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, ManifestFile))
	if err != nil {
		t.Fatalf("no manifest: %v", err)
	}
	m, err := DecodeManifest(data)
	if err != nil {
		t.Fatalf("DecodeManifest: %v", err)
	}
	return m
}

func TestCollectPerFrameFixture(t *testing.T) {
	opts := collectOptions(t)
	opts.Shaders = []string{absTestdata(t, "scene-per-frame/wood.sl")}
	report := mustCollect(t, opts)
	if !report.Valid() {
		t.Fatalf("the collected bundle fails verification:\n%+v", report)
	}
	wantTree := []string{
		"manifest.json", "parameter_values.json", "scene/set.rib", "scene/shot.0001.rib", "scene/shot.0002.rib", "scene/shot.0003.rib",
		"shaders/wood.sl", "template.json", "textures/wood.tex",
	}
	if got := treeFiles(t, opts.Out); !slices.Equal(got, wantTree) {
		t.Fatalf("the bundle holds %v, want %v", got, wantTree)
	}
	m := readManifest(t, opts.Out)
	if m.Scene != (Scene{Layout: LayoutPerFrame, Pattern: "scene/shot.####.rib", Padding: 4}) {
		t.Errorf("scene = %+v", m.Scene)
	}
	if m.Frames != "1-3" || m.OpenRenderVersion != "1.0.0-dev" || m.Format != ManifestFormat || m.Version != ManifestVersion {
		t.Errorf("manifest header = %q %q %q %q", m.Format, m.Version, m.OpenRenderVersion, m.Frames)
	}
	for _, frame := range []string{"1", "2", "3"} {
		if want := []string{"output/shot.000" + frame + ".tif"}; !slices.Equal(m.Outputs[frame], want) {
			t.Errorf("outputs[%s] = %v, want %v", frame, m.Outputs[frame], want)
		}
	}
	if len(m.Outputs) != 3 {
		t.Errorf("outputs = %v", m.Outputs)
	}
	var listed []string
	for _, f := range m.Files {
		listed = append(listed, f.Path)
	}
	if want := slices.DeleteFunc(slices.Clone(wantTree), func(s string) bool { return s == ManifestFile }); !slices.Equal(listed, want) {
		t.Errorf("manifest files = %v, want %v", listed, want)
	}
	if len(m.Presteps.Shaders) != 1 || m.Presteps.Shaders[0].Source != "wood.sl" || m.Presteps.Shaders[0].Output != "wood.rslo" ||
		m.Presteps.Shaders[0].Format != FormatRslo || len(m.Presteps.Shaders[0].Includes) != 0 {
		t.Errorf("shader presteps = %+v", m.Presteps.Shaders)
	}
	if len(m.Procedurals) != 0 || len(m.Native) != 0 || len(m.SharedRoots) != 0 {
		t.Errorf("procedurals, native and shared roots must be empty: %+v %+v %+v", m.Procedurals, m.Native, m.SharedRoots)
	}
}

func TestCollectTemplateAndParameterValues(t *testing.T) {
	opts := collectOptions(t)
	opts.Shaders = []string{absTestdata(t, "scene-per-frame/wood.sl")}
	opts.Threads = 3
	mustCollect(t, opts)
	want, err := jobmodel.Encode(jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "shot", Frames: "1-3", ThreadsPerTask: 3, WithShaders: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(opts.Out, "template.json")); got != string(want) {
		t.Fatalf("template.json is not NewRenderJob's output:\n got: %s\nwant: %s", got, want)
	}
	var values struct {
		ParameterValues []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"parameterValues"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(opts.Out, "parameter_values.json"))), &values); err != nil {
		t.Fatalf("parameter_values.json: %v", err)
	}
	got := map[string]any{}
	for _, v := range values.ParameterValues {
		got[v.Name] = v.Value
	}
	if want := (map[string]any{"Frames": "1-3", "ThreadsPerTask": 3.0, "OpenRenderHome": "auto"}); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("parameter values = %v, want %v", got, want)
	}
}

func TestCollectDefaultsTheJobNameAndTheThreads(t *testing.T) {
	opts := collectOptions(t)
	opts.Name = ""
	mustCollect(t, opts)
	job, err := jobmodel.Decode([]byte(readFile(t, filepath.Join(opts.Out, "template.json"))))
	if err != nil {
		t.Fatal(err)
	}
	if job.Name != "shot.0001" {
		t.Errorf("job name = %q, want the first RIB's base name, shot.0001", job.Name)
	}
	if !strings.Contains(readFile(t, filepath.Join(opts.Out, "parameter_values.json")), `"value": 2`) {
		t.Errorf("the default of ThreadsPerTask is not 2: %s", readFile(t, filepath.Join(opts.Out, "parameter_values.json")))
	}
}

func TestCollectSequenceFixture(t *testing.T) {
	opts := CollectOptions{
		Out:               filepath.Join(t.TempDir(), "bundle"),
		Layout:            LayoutSequence,
		Scenes:            []string{absTestdata(t, "scene-sequence/scene.rib")},
		OpenRenderVersion: "1.0.0-dev",
	}
	report := mustCollect(t, opts)
	if !report.Valid() {
		t.Fatalf("the collected bundle fails verification:\n%+v", report)
	}
	m := readManifest(t, opts.Out)
	if m.Scene != (Scene{Layout: LayoutSequence, File: "scene/scene.rib"}) {
		t.Errorf("scene = %+v", m.Scene)
	}
	if m.Frames != "1-3" {
		t.Errorf("frames = %q", m.Frames)
	}
	for _, frame := range []string{"1", "2", "3"} {
		if want := []string{"output/seq.00" + frame + ".tif"}; !slices.Equal(m.Outputs[frame], want) {
			t.Errorf("outputs[%s] = %v, want %v", frame, m.Outputs[frame], want)
		}
	}
}

func TestCollectFramesRestrictsTheRecordedFrames(t *testing.T) {
	src := t.TempDir()
	var scenes []string
	for frame := 1; frame <= 9; frame++ {
		name := filepath.Join(src, fmt.Sprintf("g.%03d.rib", frame))
		text := fmt.Sprintf("FrameBegin %d\n  Display \"output/g.#3f.tif\" \"file\" \"rgba\"\nFrameEnd\n", frame)
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		scenes = append(scenes, name)
	}
	opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), Scenes: scenes, Frames: "1-9:2", OpenRenderVersion: "1.0.0-dev"}
	if report := mustCollect(t, opts); !report.Valid() {
		t.Fatalf("verification failed:\n%+v", report)
	}
	m := readManifest(t, opts.Out)
	if m.Frames != "1-9:2" || len(m.Outputs) != 5 {
		t.Fatalf("frames = %q, outputs = %v", m.Frames, m.Outputs)
	}
	for _, frame := range []int{1, 3, 5, 7, 9} {
		if want := []string{fmt.Sprintf("output/g.%03d.tif", frame)}; !slices.Equal(m.Outputs[fmt.Sprint(frame)], want) {
			t.Errorf("outputs[%d] = %v, want %v", frame, m.Outputs[fmt.Sprint(frame)], want)
		}
	}
	var ribs []string
	for _, f := range treeFiles(t, opts.Out) {
		if strings.HasPrefix(f, "scene/") {
			ribs = append(ribs, f)
		}
	}
	if want := []string{"scene/g.001.rib", "scene/g.003.rib", "scene/g.005.rib", "scene/g.007.rib", "scene/g.009.rib"}; !slices.Equal(ribs, want) {
		t.Errorf("the scene holds %v, want %v", ribs, want)
	}
	bad := opts
	bad.Out = filepath.Join(t.TempDir(), "bundle")
	bad.Frames = "1-12"
	if _, err := Collect(bad); err == nil || !strings.Contains(err.Error(), "10") {
		t.Errorf("frames with no RIB: error = %v, want one that names frame 10", err)
	}
}

func TestCollectAddsShadersAndTextures(t *testing.T) {
	opts := collectOptions(t)
	opts.Shaders = []string{absTestdata(t, "scene-per-frame/wood.sl")}
	opts.ShaderFormat = FormatSlo
	opts.Textures = []TextureSpec{{Input: absTestdata(t, "scene-per-frame/wood.tex"), Output: "wood.tx", Mode: ModeTexture}}
	opts.TextureOptions = []string{"-filter", "box"}
	opts.SharedRoots = []string{"/mnt/render"}
	if report := mustCollect(t, opts); !report.Valid() {
		t.Fatalf("verification failed:\n%+v", report)
	}
	m := readManifest(t, opts.Out)
	if len(m.Presteps.Shaders) != 1 || m.Presteps.Shaders[0].Output != "wood.slo" || m.Presteps.Shaders[0].Format != FormatSlo {
		t.Errorf("shader presteps = %+v", m.Presteps.Shaders)
	}
	if len(m.Presteps.Textures) != 1 || m.Presteps.Textures[0].Input != "wood.tex" || m.Presteps.Textures[0].Output != "wood.tx" ||
		!slices.Equal(m.Presteps.Textures[0].Options, []string{"-filter", "box"}) {
		t.Errorf("texture presteps = %+v", m.Presteps.Textures)
	}
	if !slices.Equal(m.SharedRoots, []string{"/mnt/render"}) {
		t.Errorf("shared roots = %v", m.SharedRoots)
	}
	job, err := jobmodel.Decode([]byte(readFile(t, filepath.Join(opts.Out, "template.json"))))
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, step := range job.Steps {
		steps = append(steps, step.Name)
	}
	if want := []string{"CompileShaders", "BakeTextures", "Render"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
}

func TestCollectIncludesAreRecordedInThePrestep(t *testing.T) {
	fixture := absTestdata(t, "shader-includes")
	opts := collectOptions(t)
	opts.Scenes = opts.Scenes[:1]
	opts.Shaders = []string{filepath.Join(fixture, "main.sl")}
	opts.ShaderIncludes = []string{filepath.Join(fixture, "inc")}
	mustCollect(t, opts)
	m := readManifest(t, opts.Out)
	want := []string{"shaders/base.slh", "shaders/common.slh", "shaders/sub/util.slh"}
	if len(m.Presteps.Shaders) != 1 || !slices.Equal(m.Presteps.Shaders[0].Includes, want) {
		t.Fatalf("shader presteps = %+v, want includes %v", m.Presteps.Shaders, want)
	}
}

func TestCollectFaultFixturesFailTheRuleTheyAreNamedFor(t *testing.T) {
	tests := []struct {
		name   string
		opts   func(*CollectOptions)
		rule   string
		absent bool
	}{
		{"display-outside", func(o *CollectOptions) { o.Scenes = []string{absTestdata(t, "display-outside/shot.0001.rib")} }, RuleDisplayOutsideOutput, false},
		{"absolute-path", func(o *CollectOptions) { o.Scenes = []string{absTestdata(t, "absolute-path/shot.0001.rib")} }, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := collectOptions(t)
			tc.opts(&opts)
			report := mustCollect(t, opts)
			if report.Valid() {
				t.Fatal("the fault was not found")
			}
			if tc.rule != "" && !slices.Contains(ruleIDs(report), tc.rule) {
				t.Fatalf("rules = %v, want %s", ruleIDs(report), tc.rule)
			}
			if tc.absent && len(report.AbsolutePaths) != 1 {
				t.Fatalf("absolute paths = %+v, want one", report.AbsolutePaths)
			}
			if _, err := os.Stat(filepath.Join(opts.Out, ManifestFile)); err != nil {
				t.Fatalf("the failing bundle was not left to inspect: %v", err)
			}
		})
	}
}

func TestCollectRefusesAnOutDirectoryThatIsNotEmpty(t *testing.T) {
	opts := collectOptions(t)
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(opts.Out, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(opts); !errors.Is(err, ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
	if got := readFile(t, filepath.Join(opts.Out, "keep.txt")); got != "x" {
		t.Fatalf("the directory was touched: %q", got)
	}
	empty := collectOptions(t)
	if err := os.MkdirAll(empty.Out, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(empty); err != nil {
		t.Fatalf("an empty --out was refused: %v", err)
	}
}

func TestCollectUsageErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*CollectOptions)
	}{
		{"no out", func(o *CollectOptions) { o.Out = "" }},
		{"no scene", func(o *CollectOptions) { o.Scenes = nil }},
		{"an unknown layout", func(o *CollectOptions) { o.Layout = "chunked" }},
		{"an unknown shader format", func(o *CollectOptions) { o.ShaderFormat = "dxil" }},
		{"a negative thread count", func(o *CollectOptions) { o.Threads = -1 }},
		{"frames that do not parse", func(o *CollectOptions) { o.Frames = "1,,2" }},
		{"a relative shared root", func(o *CollectOptions) { o.SharedRoots = []string{"mnt/render"} }},
		{"two scene files for a sequence", func(o *CollectOptions) { o.Layout = LayoutSequence }},
		{"an option and no texture", func(o *CollectOptions) { o.TextureOptions = []string{"-x"} }},
		{"an empty option", func(o *CollectOptions) {
			o.Textures = []TextureSpec{{Input: "a", Output: "b", Mode: ModeTexture}}
			o.TextureOptions = []string{""}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := collectOptions(t)
			tc.mutate(&opts)
			if _, err := Collect(opts); !errors.Is(err, ErrUsage) {
				t.Fatalf("error = %v, want ErrUsage", err)
			}
		})
	}
}

func TestCollectWithNoVersionIsErrNoVersion(t *testing.T) {
	opts := collectOptions(t)
	opts.OpenRenderVersion = ""
	if _, err := Collect(opts); !errors.Is(err, ErrNoVersion) {
		t.Fatalf("error = %v, want ErrNoVersion", err)
	}
}

func TestCollectPerFrameNamesMustFollowOnePattern(t *testing.T) {
	src := t.TempDir()
	for _, name := range []string{"a.0001.rib", "b.0002.rib", "c.rib"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte("FrameBegin 1\nFrameEnd\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, names := range [][]string{{"a.0001.rib", "b.0002.rib"}, {"a.0001.rib", "c.rib"}, {"a.0001.rib", "a.0001.rib"}} {
		var scenes []string
		for _, n := range names {
			scenes = append(scenes, filepath.Join(src, n))
		}
		opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), Scenes: scenes, OpenRenderVersion: "1.0.0-dev"}
		if _, err := Collect(opts); err == nil {
			t.Errorf("%v: names that do not follow one pattern were accepted", names)
		}
	}
}

// fakeRunner answers orender -v.
type fakeRunner struct {
	output string
	calls  int
}

func (f *fakeRunner) Output(_ context.Context, _ []string, _ time.Duration) ([]byte, error) {
	f.calls++
	return []byte(f.output), nil
}

const versionBanner = "Open Rendering Tools\nOpen Rendering Tools 1.2.3-dev.4 (built today)\n"

func TestResolveVersion(t *testing.T) {
	stat := statFunc(os.Stat)
	noEnv := func(string) string { return "" }
	noPath := func(string, string) (string, error) { return "", errors.New("not on PATH") }
	t.Run("an override is used and nothing is probed", func(t *testing.T) {
		run := &fakeRunner{output: versionBanner}
		got, err := ResolveVersion(context.Background(), VersionRequest{Version: "9.9.9", Home: "/no/such/home"}, noEnv, noPath, stat, run)
		if err != nil || got != "9.9.9" || run.calls != 0 {
			t.Fatalf("got %q, %v, %d probes; want 9.9.9 and no probe", got, err, run.calls)
		}
	})
	t.Run("the install is located and probed", func(t *testing.T) {
		home := teststub.FakeInstall(t, teststub.SelfContained)
		run := &fakeRunner{output: versionBanner}
		got, err := ResolveVersion(context.Background(), VersionRequest{Home: home}, noEnv, noPath, stat, run)
		if err != nil || got != "1.2.3-dev.4" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	t.Run("an install with no shaders directory is still probed", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "openRender")
		if err := os.MkdirAll(filepath.Join(home, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "bin", "orender"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		run := &fakeRunner{output: versionBanner}
		got, err := ResolveVersion(context.Background(), VersionRequest{Home: home}, noEnv, noPath, stat, run)
		if err != nil || got != "1.2.3-dev.4" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	t.Run("a home given that holds no orender is ErrNoVersion", func(t *testing.T) {
		_, err := ResolveVersion(context.Background(), VersionRequest{Home: t.TempDir()}, noEnv, noPath, stat, &fakeRunner{output: versionBanner})
		if !errors.Is(err, ErrNoVersion) || !errors.Is(err, openrender.ErrNotFound) {
			t.Fatalf("error = %v, want ErrNoVersion wrapping ErrNotFound", err)
		}
	})
	t.Run("no install anywhere is ErrNoVersion", func(t *testing.T) {
		_, err := ResolveVersion(context.Background(), VersionRequest{}, noEnv, noPath, stat, &fakeRunner{output: versionBanner})
		if !errors.Is(err, ErrNoVersion) {
			t.Fatalf("error = %v, want ErrNoVersion", err)
		}
	})
	t.Run("a probe that prints no version is ErrNoVersion", func(t *testing.T) {
		home := teststub.FakeInstall(t, teststub.SelfContained)
		_, err := ResolveVersion(context.Background(), VersionRequest{Home: home}, noEnv, noPath, stat, &fakeRunner{output: "nothing useful\n"})
		if !errors.Is(err, ErrNoVersion) {
			t.Fatalf("error = %v, want ErrNoVersion", err)
		}
	})
}

// statFunc adapts a function to openrender.StatFS.
type statFunc func(string) (os.FileInfo, error)

func (f statFunc) Stat(name string) (os.FileInfo, error) { return f(name) }
