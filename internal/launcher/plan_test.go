package launcher

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// osStat is the file system the plan looks at.
type osStat struct{}

func (osStat) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

// fakeInstall locates a stub install of the layout, as the launcher does.
func fakeInstall(t *testing.T, layout teststub.Layout) openrender.Install {
	t.Helper()
	home := teststub.FakeInstall(t, layout)
	install, err := openrender.Locate(home, func(string) string { return "" }, func(string, string) (string, error) { return "", errors.New("no PATH") }, osStat{})
	if err != nil {
		t.Fatalf("locating the fake install %s: %v", home, err)
	}
	return install
}

// only returns the one command of a plan, failing the test when there is not exactly one.
func only(t *testing.T, plan Plan) Command {
	t.Helper()
	if len(plan.Commands) != 1 {
		t.Fatalf("the plan has %d commands, want 1", len(plan.Commands))
	}
	return plan.Commands[0]
}

var scrubbed = teststub.ScrubbedVariables()

// workerEnv is a worker's environment that sets everything the launcher must remove.
func workerEnv() []string {
	env := []string{"PATH=/usr/bin:/bin", "HOME=/home/worker", "TMPDIR=/var/tmp", "LANG=en_US.UTF-8", "ORENDERHOME=/worker/openRender"}
	for _, name := range scrubbed {
		env = append(env, name+"=/worker/"+strings.ToLower(name))
	}
	return env
}

var rcLine = regexp.MustCompile(`^Option "searchpath" "([a-z]+)" +\["([^"]*)"\]$`)

// parseRC reads the six lines, failing on any other line.
func parseRC(t *testing.T, lines []string) map[string]string {
	t.Helper()
	var kinds []string
	values := map[string]string{}
	for _, line := range lines {
		match := rcLine.FindStringSubmatch(line)
		if match == nil {
			t.Fatalf("the generated .orenderrc holds a line that is not an Option \"searchpath\" line: %q", line)
		}
		kinds = append(kinds, match[1])
		values[match[1]] = match[2]
	}
	if want := []string{"shader", "texture", "archive", "display", "procedural", "geometry"}; !slices.Equal(kinds, want) {
		t.Fatalf("the lines are for %v, want exactly %v in that order", kinds, want)
	}
	return values
}

func TestPlanRenderPerFrame(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	root := writeBundle(t, testManifest())
	req := requestFor(root, 2)
	req.Threads = 3
	plan, err := NewPlan(req, testManifest(), install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Dir != root {
		t.Errorf("Dir = %q, want the bundle root %q", plan.Dir, root)
	}
	command := only(t, plan)
	if want := []string{install.Orender, "-t:3", "scene/shot.0002.rib"}; !slices.Equal(command.Argv, want) {
		t.Errorf("Argv = %q, want %q", command.Argv, want)
	}
	if want := []string{"output/shot.0002.tif", "output/shot.0002.z"}; !slices.Equal(command.ExpectedOutputs, want) {
		t.Errorf("ExpectedOutputs = %v, want %v", command.ExpectedOutputs, want)
	}
}

func TestPlanRenderSequence(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	m := testManifest()
	m.Scene = bundle.Scene{Layout: bundle.LayoutSequence, File: "scene/seq.rib"}
	m.Frames, m.Outputs = "1-10:3", map[string][]string{"1": {"output/a.tif"}, "4": {"output/b.tif"}, "7": {"output/c.tif"}, "10": {"output/d.tif"}}
	root := writeBundle(t, m)
	plan, err := NewPlan(requestFor(root, 4), m, install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{install.Orender, "-t:2", "-f", "4", "scene/seq.rib"}; !slices.Equal(only(t, plan).Argv, want) {
		t.Errorf("Argv = %q, want %q", only(t, plan).Argv, want)
	}
	if want := []string{"output/b.tif"}; !slices.Equal(only(t, plan).ExpectedOutputs, want) {
		t.Errorf("ExpectedOutputs = %v, want %v", only(t, plan).ExpectedOutputs, want)
	}
}

func TestPlanNeverPassesOtherOptions(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	root := writeBundle(t, testManifest())
	for _, layout := range []string{bundle.LayoutPerFrame, bundle.LayoutSequence} {
		m := testManifest()
		if layout == bundle.LayoutSequence {
			m.Scene = bundle.Scene{Layout: bundle.LayoutSequence, File: "scene/seq.rib"}
		}
		plan, err := NewPlan(requestFor(root, 1), m, install, workerEnv(), osStat{})
		if err != nil {
			t.Fatal(err)
		}
		for _, arg := range only(t, plan).Argv[1:] {
			if strings.HasPrefix(arg, "-") && arg != "-t:2" && arg != "-f" {
				t.Errorf("%s: unexpected option %q in %q", layout, arg, only(t, plan).Argv)
			}
			if arg == "-P" || arg == "-s" || strings.HasPrefix(arg, "-P:") {
				t.Errorf("%s: %q must never be passed", layout, arg)
			}
		}
	}
}

func TestPlanRCLinesAreExactlyTheSixSearchPaths(t *testing.T) {
	for _, layout := range []teststub.Layout{teststub.SelfContained, teststub.FHS} {
		install := fakeInstall(t, layout)
		plan, err := NewPlan(requestFor(writeBundle(t, testManifest()), 1), testManifest(), install, workerEnv(), osStat{})
		if err != nil {
			t.Fatal(err)
		}
		got := parseRC(t, plan.RCLines)
		dirs := install.SearchDirs
		want := map[string]string{
			"shader":     "generated/shaders:shaders:" + dirs[openrender.SearchShader][0],
			"texture":    "generated/textures:textures:" + dirs[openrender.SearchTexture][0],
			"archive":    "scene:" + dirs[openrender.SearchArchive][0],
			"display":    dirs[openrender.SearchDisplay][0],
			"procedural": dirs[openrender.SearchProcedural][0],
			"geometry":   dirs[openrender.SearchGeometry][0],
		}
		for kind, value := range want {
			if got[kind] != value {
				t.Errorf("%s: %s = %q, want %q", layout, kind, got[kind], value)
			}
		}
		for kind, value := range got {
			for _, element := range strings.Split(value, ":") {
				if element == "" || element == "." || element == "&" || element == "@" || strings.ContainsAny(element, "%&@") {
					t.Errorf("%s: %s holds the element %q, which the generated file never has", layout, kind, element)
				}
			}
		}
		// textures, ribs and procedurals are written although the stub install lacks them.
		for _, kind := range []openrender.SearchKind{openrender.SearchTexture, openrender.SearchArchive, openrender.SearchProcedural} {
			if _, err := os.Stat(dirs[kind][0]); err == nil {
				t.Logf("%s: %s exists in the fake install", layout, kind)
			}
		}
	}
}

func TestPlanEnvironment(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	plan, err := NewPlan(requestFor(writeBundle(t, testManifest()), 1), testManifest(), install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range plan.Env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "ORENDERHOME" || slices.Contains(scrubbed, name) {
			t.Errorf("Env holds %q", entry)
		}
	}
	for _, kept := range []string{"PATH=/usr/bin:/bin", "HOME=/home/worker", "TMPDIR=/var/tmp", "LANG=en_US.UTF-8"} {
		if !slices.Contains(plan.Env, kept) {
			t.Errorf("Env lost %q: nothing else may change", kept)
		}
	}
	if len(plan.Env) != 4 {
		t.Errorf("Env = %v", plan.Env)
	}
	wantRemoved := append([]string{"ORENDERHOME"}, scrubbed...)
	got := slices.Clone(plan.RemovedEnv)
	slices.Sort(got)
	slices.Sort(wantRemoved)
	if !slices.Equal(got, wantRemoved) {
		t.Errorf("RemovedEnv = %v, want %v", got, wantRemoved)
	}
	// With none of them set, nothing was removed.
	plan, err = NewPlan(requestFor(writeBundle(t, testManifest()), 1), testManifest(), install, []string{"PATH=/bin"}, osStat{})
	if err != nil || len(plan.RemovedEnv) != 0 || !slices.Equal(plan.Env, []string{"PATH=/bin"}) {
		t.Errorf("Env %v, removed %v, error %v", plan.Env, plan.RemovedEnv, err)
	}
}

func TestPlanRefusesAnIncompleteInstall(t *testing.T) {
	complete := fakeInstall(t, teststub.SelfContained)
	root := writeBundle(t, testManifest())
	tests := []struct {
		name   string
		mutate func(*openrender.Install)
	}{
		{"no home", func(i *openrender.Install) { i.Home = "" }},
		{"an unknown layout", func(i *openrender.Install) { i.Layout = openrender.LayoutUnknown }},
		{"no layout", func(i *openrender.Install) { i.Layout = "" }},
		{"no orender", func(i *openrender.Install) { i.Orender = "" }},
		{"no search directories", func(i *openrender.Install) { i.SearchDirs = nil }},
		{"no shaders directory", func(i *openrender.Install) { os.RemoveAll(i.SearchDirs[openrender.SearchShader][0]) }},
		{"no displays directory", func(i *openrender.Install) { os.RemoveAll(i.SearchDirs[openrender.SearchDisplay][0]) }},
		{"no geometry directory", func(i *openrender.Install) { os.RemoveAll(i.SearchDirs[openrender.SearchGeometry][0]) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			install := fakeInstall(t, teststub.SelfContained)
			tc.mutate(&install)
			before := dirListing(t, root)
			plan, err := NewPlan(requestFor(root, 1), testManifest(), install, workerEnv(), osStat{})
			if !errors.Is(err, openrender.ErrIncomplete) {
				t.Fatalf("error = %v, want openrender.ErrIncomplete", err)
			}
			if len(plan.Commands) != 0 || len(plan.RCLines) != 0 || plan.Dir != "" {
				t.Errorf("a refused plan holds %+v", plan)
			}
			if after := dirListing(t, root); !slices.Equal(before, after) {
				t.Errorf("the bundle changed: %v then %v", before, after)
			}
		})
	}
	_ = complete
}

// dirListing lists everything under dir.
func dirListing(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	if err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		names = append(names, path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestPlanRefusesInstallPathsThatCannotBeASearchPathElement(t *testing.T) {
	for _, bad := range []string{"a:b", `a"b`, `a\b`, "a\nb", "a\x01b", "a\x7fb"} {
		install := fakeInstall(t, teststub.SelfContained)
		install.SearchDirs[openrender.SearchTexture] = []string{"/opt/" + bad + "/textures"}
		plan, err := NewPlan(requestFor(writeBundle(t, testManifest()), 1), testManifest(), install, workerEnv(), osStat{})
		var cfg *ConfigError
		if !errors.As(err, &cfg) || errors.Is(err, openrender.ErrIncomplete) {
			t.Errorf("%q: error = %v, want a *ConfigError", bad, err)
		}
		if len(plan.RCLines) != 0 {
			t.Errorf("%q: a refused plan holds lines", bad)
		}
	}
}

func TestPlanUsesPathsAsWrittenWithSpacesAndNonASCII(t *testing.T) {
	// A precomposed e with an acute accent, used as written: nothing is normalised.
	odd := "caf\u00e9 bundle"
	root := filepath.Join(t.TempDir(), odd)
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := testManifest()
	m.Scene = bundle.Scene{Layout: bundle.LayoutPerFrame, Pattern: "scene/sc\u00e8ne ####.rib", Padding: 4}
	m.Outputs = map[string][]string{"1": {"output/im\u00e1ge 1.tif"}, "2": {"output/b.tif"}, "3": {"output/c.tif"}}
	install := fakeInstall(t, teststub.SelfContained)
	home := filepath.Join(t.TempDir(), "open Render \u00e9")
	for kind, dirs := range install.SearchDirs {
		install.SearchDirs[kind] = []string{filepath.Join(home, filepath.Base(dirs[0]))}
	}
	for _, kind := range []openrender.SearchKind{openrender.SearchShader, openrender.SearchDisplay, openrender.SearchGeometry} {
		if err := os.MkdirAll(install.SearchDirs[kind][0], 0o755); err != nil {
			t.Fatal(err)
		}
	}
	install.Orender = filepath.Join(home, "bin", "or ender")
	plan, err := NewPlan(requestFor(root, 1), m, install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Dir != root {
		t.Errorf("Dir = %q, want %q", plan.Dir, root)
	}
	want := []string{install.Orender, "-t:2", "scene/sc\u00e8ne 0001.rib"}
	if !slices.Equal(only(t, plan).Argv, want) {
		t.Errorf("Argv = %q, want %q", only(t, plan).Argv, want)
	}
	if got := only(t, plan).ExpectedOutputs; !slices.Equal(got, []string{"output/im\u00e1ge 1.tif"}) {
		t.Errorf("ExpectedOutputs = %q", got)
	}
	values := parseRC(t, plan.RCLines)
	if values["shader"] != "generated/shaders:shaders:"+install.SearchDirs[openrender.SearchShader][0] {
		t.Errorf("shader line = %q", values["shader"])
	}
	for _, line := range plan.RCLines {
		if strings.ContainsAny(strings.ReplaceAll(line, install.Home, ""), "'\\") {
			t.Errorf("a line holds quoting: %q", line)
		}
	}
}
