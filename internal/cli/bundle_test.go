package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// bundleTestdata is the absolute path of a fixture of internal/bundle.
func bundleTestdata(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "bundle", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func perFrameScenes(t *testing.T) []string {
	t.Helper()
	return []string{
		bundleTestdata(t, "scene-per-frame/shot.0001.rib"),
		bundleTestdata(t, "scene-per-frame/shot.0002.rib"),
		bundleTestdata(t, "scene-per-frame/shot.0003.rib"),
	}
}

func runWith(t *testing.T, deps Deps, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(append([]string{"orender-dispatch"}, args...), Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, deps)
	return result{code: code, stdout: stdout.String(), err: stderr.String()}
}

// collectArgs is a collect of the per-frame fixture into out.
func collectArgs(t *testing.T, out string, more ...string) []string {
	t.Helper()
	args := []string{"bundle", "collect", "--openrender-version", "1.0.0-dev", "--out", out}
	args = append(args, more...)
	return append(args, perFrameScenes(t)...)
}

func collected(t *testing.T, more ...string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "b1")
	if r := runMain(t, "t", collectArgs(t, out, more...)...); r.code != ExitOK {
		t.Fatalf("collect: code %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	return out
}

func TestBundleCollectVerifyShowFixture(t *testing.T) {
	out := collected(t, "--shader", bundleTestdata(t, "scene-per-frame/wood.sl"), "--name", "shot")
	if r := runMain(t, "t", "bundle", "verify", out); r.code != ExitOK || strings.Contains(r.stdout, "missing") {
		t.Fatalf("verify: code %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	r := runMain(t, "t", "bundle", "show", "--json", out)
	if r.code != ExitOK {
		t.Fatalf("show: code %d, stderr %s", r.code, r.err)
	}
	var summary struct {
		Job        string `json:"job"`
		Frames     string `json:"frames"`
		Layout     string `json:"layout"`
		Presteps   struct{ Shaders []struct{ Source string } }
		FileCount  int   `json:"file_count"`
		Procedural []any `json:"procedurals"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &summary); err != nil {
		t.Fatalf("show --json is not one JSON object: %v\n%s", err, r.stdout)
	}
	if summary.Job != "shot" || summary.Frames != "1-3" || summary.Layout != "per-frame" || len(summary.Presteps.Shaders) != 1 || summary.FileCount == 0 {
		t.Errorf("summary = %+v", summary)
	}
	text := runMain(t, "t", "bundle", "show", out)
	if text.code != ExitOK || !strings.Contains(text.stdout, "shot") || !strings.Contains(text.stdout, "1-3") {
		t.Errorf("show text: code %d\n%s", text.code, text.stdout)
	}
}

// TestBundleIndependentUS1 is the independent test of user story 1 (SC-006, SC-009).
func TestBundleIndependentUS1(t *testing.T) {
	out := collected(t, "--shader", bundleTestdata(t, "scene-per-frame/wood.sl"))
	if r := runMain(t, "t", "bundle", "verify", out); r.code != ExitOK {
		t.Fatalf("verify of a fresh bundle: code %d\n%s%s", r.code, r.stdout, r.err)
	}
	set, wood := filepath.Join(out, "scene", "set.rib"), filepath.Join(out, "textures", "wood.tex")
	setBytes, err := os.ReadFile(set)
	if err != nil {
		t.Fatal(err)
	}
	woodBytes, err := os.ReadFile(wood)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(set, append(setBytes, "x\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(wood); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(out, "scene", "extra.rib")
	if err := os.WriteFile(extra, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := runMain(t, "t", "bundle", "verify", out)
	if r.code != ExitInvalid {
		t.Fatalf("verify of a faulted bundle: code %d, want 3\n%s%s", r.code, r.stdout, r.err)
	}
	for _, want := range []string{"changed scene/set.rib", "missing textures/wood.tex", "unreferenced scene/extra.rib"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the report does not hold %q:\n%s", want, r.stdout)
		}
	}
	js := runMain(t, "t", "bundle", "verify", "--json", out)
	var report struct {
		Valid   bool     `json:"valid"`
		Missing []string `json:"missing"`
	}
	if js.code != ExitInvalid || json.Unmarshal([]byte(js.stdout), &report) != nil || report.Valid || !slices.Equal(report.Missing, []string{"textures/wood.tex"}) {
		t.Errorf("verify --json: code %d, %+v\n%s", js.code, report, js.stdout)
	}
	if err := os.WriteFile(set, setBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wood, woodBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(filepath.Dir(out), "moved")
	if err := os.Rename(out, moved); err != nil {
		t.Fatal(err)
	}
	if r := runMain(t, "t", "bundle", "verify", moved); r.code != ExitOK {
		t.Fatalf("verify after restore and move: code %d\n%s%s", r.code, r.stdout, r.err)
	}
}

func TestBundleCollectOfAFaultFixtureExitsInvalidAndLeavesTheBundle(t *testing.T) {
	out := filepath.Join(t.TempDir(), "b")
	r := runMain(t, "t", "bundle", "collect", "--openrender-version", "1.0.0-dev", "--out", out, bundleTestdata(t, "display-outside/shot.0001.rib"))
	if r.code != ExitInvalid || !strings.Contains(r.stdout, "display-outside-output") {
		t.Fatalf("code %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); err != nil {
		t.Errorf("the bundle was not left to inspect: %v", err)
	}
}

func TestBundleCollectOfASceneThatBreaksARuleExitsInvalidWithNoManifest(t *testing.T) {
	scene := bundleTestdata(t, "sequence-no-framebegin/scene.rib")
	for _, frames := range [][]string{nil, {"--frames", "1-3"}} {
		out := filepath.Join(t.TempDir(), "b")
		args := append([]string{"bundle", "collect", "--openrender-version", "1.0.0-dev", "--layout", "sequence", "--out", out}, frames...)
		r := runMain(t, "t", append(args, scene)...)
		if r.code != ExitInvalid || !strings.Contains(r.err, "sequence-without-framebegin") || !strings.Contains(r.err, scene) {
			t.Fatalf("frames %v: code %d\nstdout: %s\nstderr: %s", frames, r.code, r.stdout, r.err)
		}
		if strings.Contains(r.err, "--frames") {
			t.Errorf("frames %v: the message suggests --frames: %s", frames, r.err)
		}
		if _, err := os.Stat(filepath.Join(out, "manifest.json")); err == nil {
			t.Errorf("frames %v: a manifest was written", frames)
		}
	}
}

func TestBundleCollectTakesRepeatableOptions(t *testing.T) {
	fixture := bundleTestdata(t, "shader-includes")
	out := filepath.Join(t.TempDir(), "b")
	args := []string{
		"bundle", "collect", "--openrender-version", "1.0.0-dev", "--out", out,
		"--shader", filepath.Join(fixture, "main.sl"),
		"--shader-include", filepath.Join(fixture, "inc2"), "--shader-include", filepath.Join(fixture, "inc"),
		"--shader-format", "slo",
		"--texture", bundleTestdata(t, "scene-per-frame/wood.tex") + "=wood.tx,mode=shadow",
		"--texture-option", "-filter", "--texture-option", "box",
		"--shared-root", "/mnt/a", "--shared-root", "/mnt/b",
		"--threads", "3",
		bundleTestdata(t, "scene-per-frame/shot.0001.rib"),
	}
	if r := runMain(t, "t", args...); r.code != ExitOK {
		t.Fatalf("code %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	r := runMain(t, "t", "bundle", "show", "--json", out)
	var summary struct {
		Presteps struct {
			Shaders  []struct{ Output, Format string }
			Textures []struct {
				Output, Mode string
				Options      []string
			}
		}
		SharedRoots []string `json:"shared_roots"`
		Parameters  []struct {
			Name  string
			Value any
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Presteps.Shaders) != 1 || summary.Presteps.Shaders[0].Output != "main.slo" {
		t.Errorf("shaders = %+v", summary.Presteps.Shaders)
	}
	if len(summary.Presteps.Textures) != 1 || summary.Presteps.Textures[0].Mode != "shadow" || !slices.Equal(summary.Presteps.Textures[0].Options, []string{"-filter", "box"}) {
		t.Errorf("textures = %+v", summary.Presteps.Textures)
	}
	if !slices.Equal(summary.SharedRoots, []string{"/mnt/a", "/mnt/b"}) {
		t.Errorf("shared roots = %v", summary.SharedRoots)
	}
	for _, p := range summary.Parameters {
		if p.Name == "ThreadsPerTask" && p.Value != 3.0 {
			t.Errorf("ThreadsPerTask = %v", p.Value)
		}
	}
}

// namedScene writes a one-line RIB called name into a temporary directory and returns its path.
func namedScene(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("FrameBegin 1\nFrameEnd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBundleUsageErrorsExitTwo(t *testing.T) {
	scene := bundleTestdata(t, "scene-per-frame/shot.0001.rib")
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := func() string { return filepath.Join(t.TempDir(), "b") }
	tests := []struct {
		name string
		args []string
	}{
		{"no subcommand", []string{"bundle"}},
		{"an unknown subcommand", []string{"bundle", "pack"}},
		{"verify with no operand", []string{"bundle", "verify"}},
		{"verify with two operands", []string{"bundle", "verify", "a", "b"}},
		{"show with no operand", []string{"bundle", "show"}},
		{"collect with no scene", []string{"bundle", "collect", "--openrender-version", "1", "--out", out()}},
		{"collect with no out", []string{"bundle", "collect", "--openrender-version", "1", scene}},
		{"an option after an operand", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), scene, "--name", "x"}},
		{"an out that is not empty", []string{"bundle", "collect", "--openrender-version", "1", "--out", nonEmpty, scene}},
		{"a texture with no equals", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--texture", "wood.tif", scene}},
		{"a texture option and no texture", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--texture-option", "-x", scene}},
		{"an empty texture option", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--texture", "a=b", "--texture-option", "", scene}},
		{"an unknown layout", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--layout", "chunked", scene}},
		{"a relative shared root", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--shared-root", "mnt", scene}},
		{"a per-frame scene file with no frame number in its name", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), bundleTestdata(t, "sequence-no-framebegin/scene.rib")}},
		{"a scene file that does not follow the first file's pattern", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), scene, namedScene(t, "other.0002.rib")}},
		{"a frame number written with another width than the other scene files", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), scene, namedScene(t, "shot.02.rib")}},
		{"two scene files that name the same frame", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), scene, namedScene(t, "shot.0001.rib")}},
		{"a frame number too large to use", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), namedScene(t, "shot.99999999999999999999.rib")}},
		{"a frame range that asks for a frame with no scene file", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--frames", "1-5", scene}},
		{"a frame range that asks for a frame with no FrameBegin block", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--layout", "sequence", "--frames", "99", bundleTestdata(t, "scene-sequence/scene.rib")}},
		{"a bad frame range", []string{"bundle", "collect", "--openrender-version", "1", "--out", out(), "--frames", "x", scene}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := runMain(t, "t", tc.args...)
			if r.code != ExitUsage {
				t.Fatalf("code %d, want 2\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
			}
			if r.err == "" {
				t.Error("a usage error writes nothing to stderr")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(nonEmpty, "manifest.json")); err == nil {
		t.Error("collect wrote into a directory that was not empty")
	}
}

func TestBundleVerifyAndShowOfAnUnreadableBundle(t *testing.T) {
	empty := t.TempDir()
	if r := runMain(t, "t", "bundle", "verify", empty); r.code != ExitInvalid || r.err == "" {
		t.Errorf("verify: code %d, stderr %q, want 3 and a message", r.code, r.err)
	}
	if r := runMain(t, "t", "bundle", "show", empty); r.code != ExitInvalid || r.err == "" {
		t.Errorf("show: code %d, stderr %q, want 3 and a message", r.code, r.err)
	}
	if r := runMain(t, "t", "bundle", "verify", filepath.Join(empty, "nowhere")); r.code != ExitInvalid {
		t.Errorf("verify of a missing directory: code %d, want 3", r.code)
	}
}

func TestBundleHelpListsTheSubcommands(t *testing.T) {
	r := runMain(t, "t", "bundle", "--help")
	if r.code != ExitOK {
		t.Fatalf("code %d", r.code)
	}
	for _, name := range []string{"collect", "verify", "show"} {
		if !strings.Contains(r.stdout, name) {
			t.Errorf("the help does not list %q:\n%s", name, r.stdout)
		}
	}
	r = runMain(t, "t", "bundle", "collect", "--help")
	if r.code != ExitOK {
		t.Fatalf("code %d", r.code)
	}
	for _, option := range []string{"--out", "--layout", "--frames", "--shared-root", "--shader", "--shader-include", "--shader-format", "--texture", "--texture-option", "--openrender-version", "--openrender-home", "--threads", "--name"} {
		if !strings.Contains(r.stdout, option) {
			t.Errorf("the collect help does not list %s:\n%s", option, r.stdout)
		}
	}
}

// versionRunner answers orender -v and records what it was asked to run.
type versionRunner struct{ argv [][]string }

func (v *versionRunner) Output(_ context.Context, argv []string, _ time.Duration) ([]byte, error) {
	v.argv = append(v.argv, argv)
	return []byte("banner\nOpen Rendering Tools 4.5.6 (built)\n"), nil
}

func TestBundleCollectWithNoVersionProbesTheInstall(t *testing.T) {
	home := t.TempDir()
	orender := filepath.Join(home, "bin", "orender")
	if err := os.MkdirAll(filepath.Dir(orender), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orender, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &versionRunner{}
	deps := Deps{Version: "t", Runner: runner, Stat: OSStat{}}
	out := filepath.Join(t.TempDir(), "b")
	args := append([]string{"bundle", "collect", "--openrender-home", home, "--out", out}, perFrameScenes(t)...)
	if r := runWith(t, deps, args...); r.code != ExitOK {
		t.Fatalf("code %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	if len(runner.argv) != 1 || runner.argv[0][0] != orender {
		t.Fatalf("probes = %v, want one run of %s", runner.argv, orender)
	}
	if data, err := os.ReadFile(filepath.Join(out, "manifest.json")); err != nil || !strings.Contains(string(data), `"4.5.6"`) {
		t.Errorf("the manifest does not carry the probed version: %v\n%s", err, data)
	}
}

func TestBundleCollectWithNoVersionAndNoInstallExitsSeven(t *testing.T) {
	out := filepath.Join(t.TempDir(), "b")
	args := append([]string{"bundle", "collect", "--out", out}, perFrameScenes(t)...)
	r := runMain(t, "t", args...)
	if r.code != ExitEnvironment || !strings.Contains(r.err, "openrender-version") {
		t.Fatalf("code %d, stderr %q, want 7 and a message that names --openrender-version", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); err == nil {
		t.Error("a manifest was written with no version")
	}
}

func TestDepsZeroValueIsHermetic(t *testing.T) {
	// A Deps with only a Version, as the older tests give, must not read the real environment.
	t.Setenv("ORENDERHOME", t.TempDir())
	out := filepath.Join(t.TempDir(), "b")
	args := append([]string{"bundle", "collect", "--out", out}, perFrameScenes(t)...)
	if r := runWith(t, Deps{Version: "t"}, args...); r.code != ExitEnvironment {
		t.Fatalf("code %d, want 7: the zero Deps looked at the real environment\n%s", r.code, r.err)
	}
}
