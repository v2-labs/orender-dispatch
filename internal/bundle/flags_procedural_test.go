package bundle

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// editManifest rewrites the manifest.json of the bundle at dir: it decodes it, lets mutate change
// it and writes it back, as a person editing the file would. The file list is left as it was.
func editManifest(t *testing.T, dir string, mutate func(*Manifest)) {
	t.Helper()
	path := filepath.Join(dir, ManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := DecodeManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	mutate(&m)
	data, err = m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// lineOf is the 1-based line of the first line of text that holds substr.
func lineOf(t *testing.T, text, substr string) int {
	t.Helper()
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, substr) {
			return i + 1
		}
	}
	t.Fatalf("no line holds %q", substr)
	return 0
}

// collectSequence collects the sequence fixture dir/scene.rib with no install.
func collectSequence(t *testing.T, fixture string) (CollectOptions, Report) {
	t.Helper()
	opts := CollectOptions{
		Out:               filepath.Join(t.TempDir(), "bundle"),
		Layout:            LayoutSequence,
		Scenes:            []string{absTestdata(t, fixture+"/scene.rib")},
		Name:              fixture,
		OpenRenderVersion: "1.0.0-dev",
	}
	return opts, mustCollect(t, opts)
}

func TestCollectFlagsEveryRunProgramAndDynamicLoad(t *testing.T) {
	tests := []struct {
		fixture, kind, marker string
	}{
		{"runprogram", KindRunProgram, `"RunProgram"`},
		{"dynamicload", KindDynamicLoad, `"DynamicLoad"`},
	}
	for _, tc := range tests {
		t.Run(tc.fixture, func(t *testing.T) {
			opts, report := collectSequence(t, tc.fixture)
			if !report.Valid() {
				t.Fatalf("a flagged bundle fails verification (the flags are information, FR-047):\n%+v", report)
			}
			line := lineOf(t, readTestdata(t, tc.fixture+"/scene.rib"), tc.marker)
			m := readManifest(t, opts.Out)
			if len(m.Procedurals) != 1 {
				t.Fatalf("manifest procedurals = %+v, want the one use of %s", m.Procedurals, tc.kind)
			}
			got := m.Procedurals[0]
			if got.Kind != tc.kind || got.File != "scene/scene.rib" || got.Line != line || !strings.Contains(got.Statement, `Procedural `+tc.marker) {
				t.Errorf("flag = %+v, want %s at scene/scene.rib:%d", got, tc.kind, line)
			}
			if !slices.Equal(report.Procedurals, m.Procedurals) {
				t.Errorf("verify reports %+v, the manifest holds %+v", report.Procedurals, m.Procedurals)
			}
			if len(report.Notes) != 0 {
				t.Errorf("an untouched bundle has notes: %+v", report.Notes)
			}
			if !strings.Contains(report.Text(), "procedural "+tc.kind+" scene/scene.rib:") {
				t.Errorf("the text report does not show the flag:\n%s", report.Text())
			}
		})
	}
}

func TestCollectFlagsAreFoundInsideArchivesAndDelayedArchivesAreNotFlagged(t *testing.T) {
	src := t.TempDir()
	files := map[string]string{
		"main.rib": "FrameBegin 1\n" +
			"  Display \"output/m.#3f.tif\" \"file\" \"rgba\"\n" +
			"  WorldBegin\n" +
			"    ReadArchive \"inner.rib\"\n" +
			"    Procedural \"DelayedReadArchive\" [\"later.rib\"] [0 1 0 1 0 1]\n" +
			"  WorldEnd\n" +
			"FrameEnd\n",
		"inner.rib": "# the archive\nAttributeBegin\n  Procedural \"RunProgram\" [\"gen\" \"\"] [0 1 0 1 0 1]\nAttributeEnd\n",
		"later.rib": "Procedural \"DynamicLoad\" [\"gen.so\" \"\"] [0 1 0 1 0 1]\n",
	}
	writeTree(t, src, files)
	opts := CollectOptions{
		Out: filepath.Join(t.TempDir(), "bundle"), Layout: LayoutSequence, Scenes: []string{filepath.Join(src, "main.rib")},
		Name: "main", OpenRenderVersion: "1.0.0-dev",
	}
	report := mustCollect(t, opts)
	if !report.Valid() {
		t.Fatalf("verification fails:\n%+v", report)
	}
	m := readManifest(t, opts.Out)
	want := []ProceduralFlag{
		{Kind: KindDynamicLoad, File: "scene/later.rib", Line: 1},
		{Kind: KindRunProgram, File: "scene/inner.rib", Line: 3},
	}
	if len(m.Procedurals) != len(want) {
		t.Fatalf("procedurals = %+v, want %d (RunProgram in an archive, DynamicLoad in a delayed one)", m.Procedurals, len(want))
	}
	for _, w := range want {
		found := false
		for _, got := range m.Procedurals {
			found = found || (got.Kind == w.Kind && got.File == w.File && got.Line == w.Line)
		}
		if !found {
			t.Errorf("no flag for %+v in %+v", w, m.Procedurals)
		}
	}
	for _, got := range m.Procedurals {
		if strings.Contains(got.Statement, "DelayedReadArchive") {
			t.Errorf("DelayedReadArchive is an archive, not a flagged procedural: %+v", got)
		}
	}
	if !slices.Equal(report.Procedurals, m.Procedurals) || len(report.Notes) != 0 {
		t.Errorf("verify: %+v with notes %+v, want the manifest's flags and no note", report.Procedurals, report.Notes)
	}
}

func TestACleanSceneHasNoProceduralFlags(t *testing.T) {
	opts := collectOptions(t)
	report := mustCollect(t, opts)
	m := readManifest(t, opts.Out)
	if len(m.Procedurals) != 0 || len(report.Procedurals) != 0 || len(report.Notes) != 0 {
		t.Fatalf("flags of a scene with none: %+v %+v %+v", m.Procedurals, report.Procedurals, report.Notes)
	}
}

func TestVerifyRecomputesProceduralsWhateverTheManifestSays(t *testing.T) {
	opts, _ := collectSequence(t, "runprogram")
	line := lineOf(t, readTestdata(t, "runprogram/scene.rib"), `"RunProgram"`)
	tests := []struct {
		name      string
		mutate    func(*Manifest)
		wantNotes int
	}{
		{"an untouched manifest", func(*Manifest) {}, 0},
		{"a manifest hand-edited to no procedurals", func(m *Manifest) { m.Procedurals = []ProceduralFlag{} }, 1},
		{"a manifest that lists a use the scene no longer holds", func(m *Manifest) {
			m.Procedurals = append(m.Procedurals, ProceduralFlag{Kind: KindDynamicLoad, File: "scene/scene.rib", Line: 99, Statement: "Procedural \"DynamicLoad\" [\"x.so\" \"\"]"})
		}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "copy")
			copyTree(t, opts.Out, dir)
			editManifest(t, dir, tc.mutate)
			report, err := Verify(os.DirFS(dir), nil)
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if !report.Valid() {
				t.Fatalf("flags and notes never fail a bundle:\n%+v", report)
			}
			if len(report.Procedurals) != 1 || report.Procedurals[0].Kind != KindRunProgram || report.Procedurals[0].Line != line {
				t.Fatalf("recomputed procedurals = %+v, want the RunProgram at line %d", report.Procedurals, line)
			}
			if len(report.Notes) != tc.wantNotes {
				t.Fatalf("notes = %+v, want %d", report.Notes, tc.wantNotes)
			}
			for _, note := range report.Notes {
				if note.Rule != RuleFlagsDivergence {
					t.Errorf("note %+v, want the rule %s", note, RuleFlagsDivergence)
				}
			}
			if tc.wantNotes > 0 && !strings.Contains(report.Text(), "note flags-divergence") {
				t.Errorf("the text report does not show the note:\n%s", report.Text())
			}
			if tc.wantNotes > 0 {
				data, err := report.JSON()
				if err != nil || !strings.Contains(string(data), `"rule":"flags-divergence"`) {
					t.Errorf("the JSON report does not hold the note: %v\n%s", err, data)
				}
			}
		})
	}
}

func TestShowReportsTheRecomputedProcedurals(t *testing.T) {
	opts, _ := collectSequence(t, "runprogram")
	editManifest(t, opts.Out, func(m *Manifest) { m.Procedurals = []ProceduralFlag{} })
	summary, err := Show(os.DirFS(opts.Out), nil)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if len(summary.Procedurals) != 1 || summary.Procedurals[0].Kind != KindRunProgram {
		t.Fatalf("show procedurals = %+v, want the recomputed RunProgram", summary.Procedurals)
	}
	if !strings.Contains(summary.Text(), "Procedural: RunProgram at scene/scene.rib:") {
		t.Errorf("the text summary does not show it:\n%s", summary.Text())
	}
}

// copyTree copies the regular files of a directory tree.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	files := map[string]string{}
	for _, name := range treeFiles(t, from) {
		files[name] = readFile(t, filepath.Join(from, filepath.FromSlash(name)))
	}
	if len(files) == 0 {
		t.Fatalf("%s holds no file", from)
	}
	writeTree(t, to, files)
}
