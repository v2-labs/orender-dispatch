package bundle

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

func TestManifestAcceptsTheNoDisplayPlaceholderForSeveralFrames(t *testing.T) {
	m := fixtureManifest()
	m.Outputs = map[string][]string{"1": {noDisplayOutput}, "2": {noDisplayOutput}, "3": {noDisplayOutput}}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// collectSources writes files under a new directory and collects the named scenes of it.
func collectSources(t *testing.T, files map[string]string, mutate func(*CollectOptions), scenes ...string) (CollectOptions, Report, error) {
	t.Helper()
	src := sourceTree(t, files)
	opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), OpenRenderVersion: "1.0.0-dev"}
	for _, scene := range scenes {
		opts.Scenes = append(opts.Scenes, filepath.Join(src, scene))
	}
	if mutate != nil {
		mutate(&opts)
	}
	report, err := Collect(opts)
	return opts, report, err
}

func TestCollectOfPerFrameScenesWithNoDisplayReportsNoDisplay(t *testing.T) {
	opts, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nFrameEnd\n",
		"shot.0002.rib": "FrameBegin 2\nFrameEnd\n",
	}, nil, "shot.0001.rib", "shot.0002.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleNoDisplay}) {
		t.Fatalf("rules = %v, want [no-display]", got)
	}
	data, err := os.ReadFile(filepath.Join(opts.Out, ManifestFile))
	if err != nil {
		t.Fatalf("the bundle was not left to inspect: %v", err)
	}
	if _, err := DecodeManifest(data); err != nil {
		t.Fatalf("the manifest does not decode: %v", err)
	}
}

func TestCollectFindsADisplayInAnArchive(t *testing.T) {
	opts, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nReadArchive \"disp.rib\"\nFrameEnd\n",
		"shot.0002.rib": "FrameBegin 2\nReadArchive \"disp.rib\"\nFrameEnd\n",
		"disp.rib":      "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n",
	}, nil, "shot.0001.rib", "shot.0002.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("the bundle fails verification: %+v", report)
	}
	m := readManifest(t, opts.Out)
	want := map[string][]string{"1": {"output/shot.0001.tif"}, "2": {"output/shot.0002.tif"}}
	for frame, outputs := range want {
		if !slices.Equal(m.Outputs[frame], outputs) {
			t.Errorf("outputs[%s] = %v, want %v", frame, m.Outputs[frame], outputs)
		}
	}
}

func TestCollectSequenceWithItsFrameBeginsInAnArchive(t *testing.T) {
	opts, report, err := collectSources(t, map[string]string{
		"scene.rib":  "ReadArchive \"frames.rib\"\n",
		"frames.rib": "FrameBegin 1\nDisplay \"output/s.#3f.tif\" \"file\" \"rgba\"\nFrameEnd\nFrameBegin 2\nDisplay \"output/s.#3f.tif\" \"file\" \"rgba\"\nFrameEnd\n",
	}, func(o *CollectOptions) { o.Layout = LayoutSequence }, "scene.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("the bundle fails verification: %+v", report)
	}
	m := readManifest(t, opts.Out)
	if m.Frames != "1-2" || !slices.Equal(m.Outputs["2"], []string{"output/s.002.tif"}) {
		t.Fatalf("frames = %q, outputs = %v", m.Frames, m.Outputs)
	}
}

func TestCollectNamesTheArchiveThatHoldsAFaultyDisplay(t *testing.T) {
	_, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nReadArchive \"set.rib\"\nFrameEnd\n",
		"set.rib":       "# the display\nDisplay \"/tmp/x.tif\" \"file\" \"rgba\"\n",
	}, nil, "shot.0001.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleDisplayOutsideOutput}) {
		t.Fatalf("rules = %v, want [display-outside-output]", got)
	}
	if v := report.RuleViolations[0]; v.File != "scene/set.rib" || v.Line != 2 {
		t.Fatalf("the finding is at %s:%d, want scene/set.rib:2", v.File, v.Line)
	}
}

func TestCollectEndsOnArchiveCycles(t *testing.T) {
	opts, report, err := collectSources(t, map[string]string{
		"shot.0001.rib": "FrameBegin 1\nReadArchive \"a.rib\"\nFrameEnd\n",
		"a.rib":         "ReadArchive \"b.rib\"\nDisplay \"output/x.#f.tif\" \"file\" \"rgba\"\n",
		"b.rib":         "ReadArchive \"a.rib\"\n",
	}, nil, "shot.0001.rib")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("the bundle fails verification: %+v", report)
	}
	if m := readManifest(t, opts.Out); !slices.Equal(m.Outputs["1"], []string{"output/x.1.tif"}) {
		t.Fatalf("outputs = %v", m.Outputs)
	}
}

func TestVerifyFindsADisplayInAnArchiveAndNamesIt(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = "FrameBegin 1\nReadArchive \"set.rib\"\nFrameEnd\n"
	files["scene/set.rib"] = "# the display\nDisplay \"/tmp/x.tif\" \"file\" \"rgba\"\n"
	report := verifyFiles(t, withManifest(t, files, nil))
	// The other two frames read the same archive, so the three frames also share the output.
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleDisplayOutsideOutput, RuleOutputCollision}) {
		t.Fatalf("rules = %v, want [display-outside-output output-collision]\n%+v", got, report)
	}
	for _, v := range report.RuleViolations {
		if v.Rule == RuleDisplayOutsideOutput && (v.File != "scene/set.rib" || v.Line != 2) {
			t.Fatalf("the finding is at %s:%d, want scene/set.rib:2", v.File, v.Line)
		}
	}
}

func TestVerifyFindsADisplayInAnArchiveThatIsGood(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = "FrameBegin 1\nReadArchive \"set.rib\"\nFrameEnd\n"
	files["scene/set.rib"] = "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n"
	if report := verifyFiles(t, withManifest(t, files, nil)); !report.Valid() || len(report.RuleViolations) != 0 {
		t.Fatalf("the bundle fails: %+v", report)
	}
}

func TestVerifySequenceWithFrameBeginsInAnArchive(t *testing.T) {
	job := jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "seq", Frames: "1-2", ThreadsPerTask: 1})
	template, err := jobmodel.Encode(job)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"template.json":         string(template),
		"parameter_values.json": `{"parameterValues": [{"name": "Frames", "value": "1-2"}]}` + "\n",
		"scene/scene.rib":       "ReadArchive \"frames.rib\"\n",
		"scene/frames.rib":      "FrameBegin 1\nDisplay \"output/seq.#3f.tif\" \"file\" \"rgba\"\nFrameEnd\nFrameBegin 2\nDisplay \"output/seq.#3f.tif\" \"file\" \"rgba\"\nFrameEnd\n",
	}
	bundle := withManifest(t, files, func(m *Manifest) {
		m.Scene = Scene{Layout: LayoutSequence, File: "scene/scene.rib"}
		m.Frames = "1-2"
		m.Presteps = Presteps{}
		m.Outputs = map[string][]string{"1": {"output/seq.001.tif"}, "2": {"output/seq.002.tif"}}
	})
	if report := verifyFiles(t, bundle); !report.Valid() || len(report.RuleViolations) != 0 {
		t.Fatalf("the bundle fails: %+v", report)
	}
}

func TestVerifyEndsOnArchiveCycles(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = "FrameBegin 1\nReadArchive \"a.rib\"\nFrameEnd\n"
	files["scene/a.rib"] = "ReadArchive \"b.rib\"\nDisplay \"output/shot.#4f.tif\" \"file\" \"rgba\"\n"
	files["scene/b.rib"] = "ReadArchive \"a.rib\"\n"
	if report := verifyFiles(t, withManifest(t, files, nil)); !report.Valid() || len(report.RuleViolations) != 0 {
		t.Fatalf("the bundle fails: %+v", report)
	}
}
