package bundle

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// addScene collects one RIB with a fresh asset set and returns the bundle root.
func addScene(t *testing.T, src, scene string) (string, error) {
	t.Helper()
	root := newBundleRoot(t)
	return root, newAssets(root, nil).addRIB(filepath.Join(src, scene), "scene/shot.0001.rib")
}

func TestAssetsRewriteRelativeNamesThatHoldADirectory(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"main.rib":             "ReadArchive \"archives/set.rib\"\nReadArchive \"bare.rib\"\nSurface \"w\" \"string t\" [\"wood/a.tex\"] \"string u\" [\"b.tex\"]\n",
		"archives/set.rib":     "ReadArchive \"inner/x.rib\"\nReadArchive \"y.rib\"\n",
		"archives/inner/x.rib": "# x\n",
		"archives/y.rib":       "# y\n",
		"bare.rib":             "# bare\n",
		"wood/a.tex":           "a",
		"b.tex":                "b",
	})
	root, err := addScene(t, src, "main.rib")
	if err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := "ReadArchive \"scene/archives/set.rib\"\nReadArchive \"bare.rib\"\nSurface \"w\" \"string t\" [\"textures/wood/a.tex\"] \"string u\" [\"b.tex\"]\n"
	if got := readFile(t, filepath.Join(root, "scene/shot.0001.rib")); got != want {
		t.Fatalf("the scene was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/archives/set.rib")), "ReadArchive \"scene/inner/x.rib\"\nReadArchive \"y.rib\"\n"; got != want {
		t.Fatalf("the archive was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	wantFiles := []string{
		"scene/archives/set.rib", "scene/bare.rib", "scene/inner/x.rib", "scene/shot.0001.rib", "scene/y.rib",
		"textures/b.tex", "textures/wood/a.tex",
	}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
}

func TestAssetsStillRefuseARelativeNameThatEscapesWithDotDot(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"scene/main.rib": "ReadArchive \"../lib/x.rib\"\n",
		"lib/x.rib":      "# x\n",
	})
	if _, err := addScene(t, src, "scene/main.rib"); err == nil || !strings.Contains(err.Error(), "../lib/x.rib") {
		t.Fatalf("error = %v, want one that names ../lib/x.rib", err)
	}
}

func TestAssetsLookUpARelativeNameInTheMainSceneDirectoryFirst(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"main/shot.0001.rib": "ReadArchive \"sub/inc.rib\"\n",
		"main/x.rib":         "main x\n",
		"main/sub/inc.rib":   "ReadArchive \"x.rib\"\nReadArchive \"y.rib\"\n",
		"main/sub/x.rib":     "sub x\n",
		"main/sub/y.rib":     "sub y\n",
	})
	root, err := addScene(t, src, "main/shot.0001.rib")
	if err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	if got := readFile(t, filepath.Join(root, "scene/x.rib")); got != "main x\n" {
		t.Errorf("x.rib was taken from beside the including file, not from the main scene's directory: %q", got)
	}
	if got := readFile(t, filepath.Join(root, "scene/y.rib")); got != "sub y\n" {
		t.Errorf("y.rib, found only beside the including file, = %q", got)
	}
}

func TestAssetsLookUpABareNameInTheScenesOwnSearchPath(t *testing.T) {
	first, second, other := t.TempDir(), t.TempDir(), t.TempDir()
	writeTree(t, first, map[string]string{"w.rib": "first w\n", "t.tex": "first t"})
	writeTree(t, second, map[string]string{"w.rib": "second w\n", "s.rib": "second s\n", "sub/q.rib": "q\n"})
	writeTree(t, other, map[string]string{"r.tex": "r"})
	src := sourceTree(t, map[string]string{
		"main.rib": "Option \"searchpath\" \"archive\" [\"" + first + ":&:" + second + "\"]\n" +
			"Option \"searchpath\" \"string texture\" [\"" + first + "\"]\n" +
			"ReadArchive \"w.rib\"\nReadArchive \"s.rib\"\n" +
			"Surface \"p\" \"string t\" [\"t.tex\"] \"string u\" [\"r.tex\"]\n",
	})
	root, err := addScene(t, src, "main.rib")
	if err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := "Option \"searchpath\" \"archive\" [\"scene:&:scene\"]\n" +
		"Option \"searchpath\" \"string texture\" [\"textures\"]\n" +
		"ReadArchive \"w.rib\"\nReadArchive \"s.rib\"\n" +
		"Surface \"p\" \"string t\" [\"t.tex\"] \"string u\" [\"r.tex\"]\n"
	if got := readFile(t, filepath.Join(root, "scene/shot.0001.rib")); got != want {
		t.Fatalf("the scene was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	if got := readFile(t, filepath.Join(root, "scene/w.rib")); got != "first w\n" {
		t.Errorf("the first match did not win: %q", got)
	}
	wantFiles := []string{"scene/s.rib", "scene/shot.0001.rib", "scene/w.rib", "textures/t.tex"}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
}

func TestAssetsDoNotSearchTheSearchPathForANameWithADirectory(t *testing.T) {
	other := t.TempDir()
	writeTree(t, other, map[string]string{"sub/q.rib": "q\n"})
	src := sourceTree(t, map[string]string{
		"main.rib": "Option \"searchpath\" \"archive\" [\"" + other + "\"]\nReadArchive \"sub/q.rib\"\n",
	})
	if _, err := addScene(t, src, "main.rib"); err == nil || !strings.Contains(err.Error(), "sub/q.rib") {
		t.Fatalf("error = %v, want one that names sub/q.rib", err)
	}
}

func TestAssetsLeaveABareNameFoundOnlyUnderASharedRootAsWritten(t *testing.T) {
	shared := t.TempDir()
	writeTree(t, shared, map[string]string{"z.rib": "z\n", "t.tex": "t"})
	src := sourceTree(t, map[string]string{
		"main.rib": "Option \"searchpath\" \"string archive\" [\"" + shared + "\"]\n" +
			"Option \"searchpath\" \"string texture\" [\"" + shared + "\"]\n" +
			"ReadArchive \"z.rib\"\nSurface \"p\" \"string t\" [\"t.tex\"]\n",
	})
	root := newBundleRoot(t)
	if err := newAssets(root, []string{shared}).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/shot.0001.rib")), readFile(t, filepath.Join(src, "main.rib")); got != want {
		t.Fatalf("the scene was changed:\n got: %q\nwant: %q", got, want)
	}
	if got := treeFiles(t, root); !slices.Equal(got, []string{"scene/shot.0001.rib"}) {
		t.Fatalf("the bundle holds %v, want the scene alone: nothing is copied from a shared root", got)
	}
}

func TestAssetsTheLookupStopsAtTheFirstMatchEvenUnderASharedRoot(t *testing.T) {
	shared, other := t.TempDir(), t.TempDir()
	writeTree(t, shared, map[string]string{"z.rib": "shared z\n"})
	writeTree(t, other, map[string]string{"z.rib": "other z\n"})
	src := sourceTree(t, map[string]string{
		"main.rib": "Option \"searchpath\" \"string archive\" [\"" + shared + ":" + other + "\"]\nReadArchive \"z.rib\"\n",
	})
	root := newBundleRoot(t)
	if err := newAssets(root, []string{shared}).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	if got := treeFiles(t, root); !slices.Equal(got, []string{"scene/shot.0001.rib"}) {
		t.Fatalf("the bundle holds %v: the shared-root match comes first and ends the lookup", got)
	}
}

func TestCollectOfANameFoundOnlyUnderASharedRootVerifiesClean(t *testing.T) {
	shared := t.TempDir()
	writeTree(t, shared, map[string]string{"z.rib": "Sphere 1 -1 1 360\n", "t.tex": "t"})
	_, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "Option \"searchpath\" \"string archive\" [\"" + shared + "\"]\n" +
			"Option \"searchpath\" \"string texture\" [\"" + shared + "\"]\n" +
			"FrameBegin 1\nDisplay \"output/s.#4f.tif\" \"file\" \"rgba\"\nReadArchive \"z.rib\"\n" +
			"Surface \"p\" \"string t\" [\"t.tex\"]\nFrameEnd\n",
	}, func(o *CollectOptions) { o.SharedRoots = []string{shared} }, "shot.0001.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !report.Valid() || len(report.RuleViolations) != 0 || len(report.AbsolutePaths) != 0 {
		t.Fatalf("verify reports something: %+v", report)
	}
}

func TestSceneReaderStopsPastItsBudgetWithASceneRuleError(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"main.rib": "ReadArchive \"a.rib\"\nReadArchive \"a.rib\"\n",
		"a.rib":    "Sphere 1 -1 1 360\nSphere 1 -1 1 360\nSphere 1 -1 1 360\n",
	})
	reader := newSceneReader(src, nil)
	reader.limit = 4
	_, err := reader.expand(filepath.Join(src, "main.rib"))
	if !errors.Is(err, ErrSceneRule) {
		t.Fatalf("error = %v, want ErrSceneRule", err)
	}
	var rule *SceneRuleError
	if !errors.As(err, &rule) || rule.Rule != RuleArchiveExpansion {
		t.Fatalf("error = %v, want the rule %s", err, RuleArchiveExpansion)
	}
	for _, want := range []string{"a.rib:", "4", RuleArchiveExpansion} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message does not hold %q: %s", want, err)
		}
	}
	reader.limit = 6
	if _, err := reader.expand(filepath.Join(src, "main.rib")); err != nil {
		t.Fatalf("within the budget: %v", err)
	}
}

func TestCollectOutputsUseTheSameLookupAsTheCopy(t *testing.T) {
	other := t.TempDir()
	writeTree(t, other, map[string]string{"disp.rib": "Display \"output/s.#3f.tif\" \"file\" \"rgba\"\n"})
	src := sourceTree(t, map[string]string{
		"shot.0001.rib": "Option \"searchpath\" \"archive\" [\"" + other + "\"]\nFrameBegin 1\nReadArchive \"disp.rib\"\nFrameEnd\n",
	})
	opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), OpenRenderVersion: "1.0.0-dev", Scenes: []string{filepath.Join(src, "shot.0001.rib")}}
	report := mustCollect(t, opts)
	if !report.Valid() {
		t.Fatalf("the bundle fails: %+v", report)
	}
	if m := readManifest(t, opts.Out); !slices.Equal(m.Outputs["1"], []string{"output/s.001.tif"}) {
		t.Fatalf("outputs = %v", m.Outputs)
	}
}

func TestAssetsHandleDelayedReadArchiveLikeReadArchive(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"archives/d.rib": "Surface \"w\" \"string t\" [\"" + src + "/tex/c.tex\"]\n",
		"abs/e.rib":      "# e\n",
		"bare.rib":       "# bare\n",
		"tex/c.tex":      "c",
		"main.rib": "Procedural \"DelayedReadArchive\" [\"archives/d.rib\"] [0 1 0 1 0 1]\n" +
			"Procedural \"DelayedReadArchive\" [\"" + src + "/abs/e.rib\"] [0 1 0 1 0 1]\n" +
			"Procedural \"DelayedReadArchive\" [\"bare.rib\"] [0 1 0 1 0 1]\n" +
			"Procedural \"DynamicLoad\" [\"" + src + "/tex/c.tex\" \"x\"] [0 1 0 1 0 1]\n",
	})
	root, err := addScene(t, src, "main.rib")
	if err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := "Procedural \"DelayedReadArchive\" [\"scene/archives/d.rib\"] [0 1 0 1 0 1]\n" +
		"Procedural \"DelayedReadArchive\" [\"scene/e.rib\"] [0 1 0 1 0 1]\n" +
		"Procedural \"DelayedReadArchive\" [\"bare.rib\"] [0 1 0 1 0 1]\n" +
		"Procedural \"DynamicLoad\" [\"" + src + "/tex/c.tex\" \"x\"] [0 1 0 1 0 1]\n"
	if got := readFile(t, filepath.Join(root, "scene/shot.0001.rib")); got != want {
		t.Fatalf("the scene was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/archives/d.rib")), "Surface \"w\" \"string t\" [\"textures/c.tex\"]\n"; got != want {
		t.Fatalf("the delayed archive was not followed and rewritten:\n got: %q\nwant: %q", got, want)
	}
	wantFiles := []string{"scene/archives/d.rib", "scene/bare.rib", "scene/e.rib", "scene/shot.0001.rib", "textures/c.tex"}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
}

func TestCollectDoesNotExpandADelayedReadArchiveForDisplays(t *testing.T) {
	_, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nProcedural \"DelayedReadArchive\" [\"disp.rib\"] [0 1 0 1 0 1]\nFrameEnd\n",
		"disp.rib":      "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n",
	}, nil, "shot.0001.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleNoDisplay}) {
		t.Fatalf("rules = %v, want [no-display]: orender reads a delayed archive at render time", got)
	}
}

func TestVerifyAcceptsTheRewrittenFormOfAnArchiveName(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = "FrameBegin 1\nReadArchive \"scene/archives/set.rib\"\nFrameEnd\n"
	files["scene/archives/set.rib"] = "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n"
	if report := verifyFiles(t, withManifest(t, files, nil)); !report.Valid() || len(report.RuleViolations) != 0 {
		t.Fatalf("the bundle fails: %+v", report)
	}
}

func TestVerifyAppliesTheArchiveRulesToADelayedReadArchive(t *testing.T) {
	tests := []struct {
		name string
		arch string
		rule string
	}{
		{"a name that is too long", strings.Repeat("a", 260) + ".rib", RuleArchiveNameLength},
		{"a name with a colon", "a:b.rib", RulePathCharacter},
		{"a name with a dot-dot component", "../b.rib", RulePathCharacter},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			files := fixtureFiles(t)
			files["scene/shot.0001.rib"] = readTestdata(t, "scene-per-frame/shot.0001.rib") +
				"Procedural \"DelayedReadArchive\" [\"" + tc.arch + "\"] [0 1 0 1 0 1]\n"
			report := verifyFiles(t, withManifest(t, files, nil))
			if !slices.Contains(ruleIDs(report), tc.rule) {
				t.Fatalf("rules = %v, want %s", ruleIDs(report), tc.rule)
			}
		})
	}
	t.Run("an absolute name", func(t *testing.T) {
		files := fixtureFiles(t)
		files["scene/shot.0001.rib"] = readTestdata(t, "scene-per-frame/shot.0001.rib") +
			"Procedural \"DelayedReadArchive\" [\"/lib/set.rib\"] [0 1 0 1 0 1]\n"
		report := verifyFiles(t, withManifest(t, files, nil))
		if len(report.AbsolutePaths) != 1 || report.AbsolutePaths[0].Path != "/lib/set.rib" {
			t.Fatalf("absolute paths = %+v, want /lib/set.rib", report.AbsolutePaths)
		}
	})
	t.Run("the archive is followed for the other rules", func(t *testing.T) {
		files := fixtureFiles(t)
		files["scene/shot.0001.rib"] = readTestdata(t, "scene-per-frame/shot.0001.rib") +
			"Procedural \"DelayedReadArchive\" [\"later.rib\"] [0 1 0 1 0 1]\n"
		files["scene/later.rib"] = "MakeTexture \"a\" \"b\" \"periodic\" \"periodic\" \"box\" 1 1\n"
		if report := verifyFiles(t, withManifest(t, files, nil)); !slices.Contains(ruleIDs(report), RuleMakeStatement) {
			t.Fatalf("rules = %v, want make-statement from the delayed archive", ruleIDs(report))
		}
	})
}

func TestCollectStopsOnASequenceWithNoFrameBegin(t *testing.T) {
	for _, frames := range []string{"", "1-3"} {
		scene := absTestdata(t, "sequence-no-framebegin/scene.rib")
		opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), Layout: LayoutSequence, Frames: frames, OpenRenderVersion: "1.0.0-dev", Scenes: []string{scene}}
		_, err := Collect(opts)
		if !errors.Is(err, ErrSceneRule) {
			t.Fatalf("frames %q: error = %v, want ErrSceneRule", frames, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, RuleSequenceWithoutFrameBegin) || !strings.Contains(msg, scene) || strings.Contains(msg, "--frames") {
			t.Errorf("frames %q: the message must name the rule and the file and not suggest --frames: %s", frames, msg)
		}
		if _, err := os.Stat(opts.Out); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("frames %q: collect wrote into --out: %v", frames, err)
		}
	}
}

func TestCollectStopsOnAnOutputThatTwoFramesShare(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nDisplay \"output/x.tif\" \"file\" \"rgba\"\nFrameEnd\n",
		"shot.0002.rib": "FrameBegin 2\nDisplay \"output/x.tif\" \"file\" \"rgba\"\nFrameEnd\n",
	})
	opts := CollectOptions{
		Out: filepath.Join(t.TempDir(), "bundle"), OpenRenderVersion: "1.0.0-dev",
		Scenes: []string{filepath.Join(src, "shot.0001.rib"), filepath.Join(src, "shot.0002.rib")},
	}
	_, err := Collect(opts)
	if !errors.Is(err, ErrSceneRule) {
		t.Fatalf("error = %v, want ErrSceneRule", err)
	}
	msg := err.Error()
	for _, want := range []string{RuleOutputCollision, "output/x.tif", "shot.0001.rib", "shot.0002.rib"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message does not hold %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "--frames") {
		t.Errorf("the message suggests --frames: %s", msg)
	}
	if _, err := os.Stat(opts.Out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("collect wrote into --out: %v", err)
	}
}

// chain makes the statements of archives a0 .. aN, each reading the next one twice.
func chain(t *testing.T, depth int) (map[string][]rib.Statement, []rib.Statement) {
	t.Helper()
	archives := map[string][]rib.Statement{}
	for i := 0; i < depth; i++ {
		next := "a" + string(rune('A'+i+1))
		archives["a"+string(rune('A'+i))] = scan(t, "ReadArchive \""+next+"\"\nReadArchive \""+next+"\"\n")
	}
	archives["a"+string(rune('A'+depth))] = scan(t, "Sphere 1 -1 1 360\n")
	return archives, scan(t, "ReadArchive \"aA\"\n")
}

type mapSource map[string][]rib.Statement

func (m mapSource) find(_, name string) (string, []rib.Statement, bool) {
	statements, ok := m[name]
	return name, statements, ok
}

func TestExpansionFailsPastItsBudget(t *testing.T) {
	archives, scene := chain(t, 12) // 2^12 statements
	if _, err := expandArchivesLimit("scene", scene, mapSource(archives).find, 1000); err == nil || !strings.Contains(err.Error(), "1000") {
		t.Fatalf("error = %v, want one that names the limit", err)
	}
	if got, err := expandArchivesLimit("scene", scene, mapSource(archives).find, 10000); err != nil || len(got) != 4096 {
		t.Fatalf("within the budget: %d statements, error %v, want 4096 and none", len(got), err)
	}
	if maxExpandedStatements != 10_000_000 {
		t.Fatalf("maxExpandedStatements = %d, want 10000000", maxExpandedStatements)
	}
}

func TestVerifyReportsAnExpansionPastItsBudget(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = "FrameBegin 1\nReadArchive \"set.rib\"\nReadArchive \"set.rib\"\nReadArchive \"set.rib\"\nFrameEnd\n"
	files["scene/set.rib"] = "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\nSphere 1 -1 1 360\nSphere 1 -1 1 360\n"
	report, err := verifyLimit(mapFS(withManifest(t, files, nil)), 5, nil)
	if err != nil {
		t.Fatalf("verifyLimit: %v", err)
	}
	var found bool
	for _, violation := range report.RuleViolations {
		if violation.Rule == RuleArchiveExpansion && violation.File == "scene/shot.0001.rib" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no archive-expansion violation for the scene: %+v", report.RuleViolations)
	}
}
