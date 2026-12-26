package bundle

import (
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// ruleIDs returns the sorted, distinct rule ids of the report's rule violations.
func ruleIDs(report Report) []string {
	var ids []string
	for _, v := range report.RuleViolations {
		ids = append(ids, v.Rule)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// verifyFiles verifies an in-memory bundle.
func verifyFiles(t *testing.T, files map[string]string) Report {
	t.Helper()
	report, err := Verify(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	return report
}

// perFrameBundle is a valid per-frame bundle whose frame 1 RIB is replaced by rib1.
func perFrameBundle(t *testing.T, rib1 string, mutate func(*Manifest)) map[string]string {
	t.Helper()
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = rib1
	return withManifest(t, files, mutate)
}

// sequenceBundle is a bundle in the sequence layout around the RIB scene/scene.rib.
func sequenceBundle(t *testing.T, scene, frames string) map[string]string {
	t.Helper()
	job := jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "seq", Frames: frames, ThreadsPerTask: 1})
	template, err := jobmodel.Encode(job)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"template.json":         string(template),
		"parameter_values.json": `{"parameterValues": [{"name": "Frames", "value": "` + frames + `"}]}` + "\n",
		"scene/scene.rib":       scene,
		"scene/set.rib":         readTestdata(t, "scene-sequence/set.rib"),
	}
	return withManifest(t, files, func(m *Manifest) {
		m.Scene = Scene{Layout: LayoutSequence, File: "scene/scene.rib"}
		m.Frames = frames
		m.Presteps = Presteps{}
		m.Outputs = map[string][]string{}
		list, _ := parseFrames(frames)
		for _, f := range list {
			m.Outputs[itoa(f)] = []string{"output/seq." + pad3(f) + ".tif"}
		}
	})
}

func TestVerifyFixturesFailTheRuleTheyAreNamedFor(t *testing.T) {
	t.Run("display-outside", func(t *testing.T) {
		report := verifyFiles(t, perFrameBundle(t, readTestdata(t, "display-outside/shot.0001.rib"), nil))
		if got := ruleIDs(report); !slices.Equal(got, []string{RuleDisplayOutsideOutput}) {
			t.Fatalf("rules = %v, want [display-outside-output]\n%+v", got, report)
		}
		v := report.RuleViolations[0]
		if v.File != "scene/shot.0001.rib" || v.Line != 3 || !strings.Contains(v.Statement, `Display "/tmp/x.tif"`) {
			t.Fatalf("the violation does not locate the statement: %+v", v)
		}
		if len(report.AbsolutePaths) != 0 {
			t.Fatalf("the Display name is reported twice: %+v", report.AbsolutePaths)
		}
	})
	t.Run("sequence-no-framebegin", func(t *testing.T) {
		report := verifyFiles(t, sequenceBundle(t, readTestdata(t, "sequence-no-framebegin/scene.rib"), "1-3"))
		if got := ruleIDs(report); !slices.Equal(got, []string{RuleSequenceWithoutFrameBegin}) {
			t.Fatalf("rules = %v, want [sequence-without-framebegin]\n%+v", got, report)
		}
	})
	t.Run("absolute-path", func(t *testing.T) {
		report := verifyFiles(t, perFrameBundle(t, readTestdata(t, "absolute-path/shot.0001.rib"), nil))
		if len(report.RuleViolations) != 0 || len(report.AbsolutePaths) != 1 {
			t.Fatalf("want one absolute path and no rule violation:\n%+v", report)
		}
		got := report.AbsolutePaths[0]
		if got.File != "scene/shot.0001.rib" || got.Line != 5 || got.Path != "/var/log/orender-stats.txt" || !strings.HasPrefix(got.Statement, "Option") {
			t.Fatalf("absolute path = %+v", got)
		}
		if report.Valid() {
			t.Fatal("a bundle with an absolute path is valid")
		}
	})
	t.Run("the valid fixtures pass", func(t *testing.T) {
		if report := verifyFiles(t, perFrameBundle(t, readTestdata(t, "scene-per-frame/shot.0001.rib"), nil)); !report.Valid() {
			t.Fatalf("per-frame fixture failed:\n%+v", report)
		}
		if report := verifyFiles(t, sequenceBundle(t, readTestdata(t, "scene-sequence/scene.rib"), "1-3")); !report.Valid() {
			t.Fatalf("sequence fixture failed:\n%+v", report)
		}
	})
}

func TestVerifyAbsolutePathsUnderSharedRootsAreAccepted(t *testing.T) {
	rib := readTestdata(t, "absolute-path/shot.0001.rib")
	for _, tc := range []struct {
		name  string
		roots []string
		valid bool
	}{
		{"a root that holds the path", []string{"/var/log"}, true},
		{"the path is the root itself", []string{"/var/log/orender-stats.txt"}, true},
		{"a root that is only a name prefix", []string{"/var/lo"}, false},
		{"a root elsewhere", []string{"/mnt/render"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := verifyFiles(t, perFrameBundle(t, rib, func(m *Manifest) { m.SharedRoots = tc.roots }))
			if report.Valid() != tc.valid {
				t.Fatalf("Valid = %v, want %v\n%+v", report.Valid(), tc.valid, report.AbsolutePaths)
			}
		})
	}
}

func TestVerifyScansTheTemplateAndTheParameterValuesForAbsolutePaths(t *testing.T) {
	files := fixtureFiles(t)
	files["parameter_values.json"] = "{\n  \"parameterValues\": [\n    {\"name\": \"OpenRenderHome\", \"value\": \"/opt/openrender\"}\n  ]\n}\n"
	files["template.json"] = replaceOnce(t, files["template.json"], `"shot"`, `"/mnt/shot"`)
	report := verifyFiles(t, withManifest(t, files, nil))
	byFile := map[string]AbsolutePath{}
	for _, p := range report.AbsolutePaths {
		byFile[p.File] = p
	}
	if p := byFile["parameter_values.json"]; p.Path != "/opt/openrender" || p.Line != 3 || p.Statement == "" {
		t.Errorf("parameter_values.json: %+v", p)
	}
	if p := byFile["template.json"]; p.Path != "/mnt/shot" || p.Line == 0 || !strings.Contains(p.Statement, "name") {
		t.Errorf("template.json: %+v", p)
	}
	for _, root := range []string{"/opt", "/mnt"} {
		_ = root
	}
	accepted := verifyFiles(t, withManifest(t, files, func(m *Manifest) { m.SharedRoots = []string{"/opt", "/mnt"} }))
	if len(accepted.AbsolutePaths) != 0 {
		t.Errorf("paths under shared_roots were reported: %+v", accepted.AbsolutePaths)
	}
}

func TestVerifyOnlyTheSearchpathElementsThatAreAbsoluteAreReported(t *testing.T) {
	rib := "FrameBegin 1\n  Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n" +
		"  Option \"searchpath\" \"string shader\" [\"/opt/shaders:@:&:.:%HOME%/s:/srv/more\"]\n  WorldBegin\n  WorldEnd\nFrameEnd\n"
	report := verifyFiles(t, perFrameBundle(t, rib, nil))
	var got []string
	for _, p := range report.AbsolutePaths {
		got = append(got, p.Path)
	}
	if want := []string{"/opt/shaders", "/srv/more"}; !slices.Equal(got, want) {
		t.Fatalf("absolute paths = %v, want %v", got, want)
	}
	for _, p := range report.AbsolutePaths {
		if p.Line != 3 {
			t.Errorf("%q is at line %d, want 3", p.Path, p.Line)
		}
	}
}

func TestVerifyDisplayRules(t *testing.T) {
	frame := func(display string) string {
		return "FrameBegin 1\n" + display + "  WorldBegin\n  WorldEnd\nFrameEnd\n"
	}
	tests := []struct {
		name string
		rib  string
		want []string
	}{
		{"a stub that differs", frame("  Display \"output/a.#h.tif\" \"file\" \"rgba\"\n"), []string{RuleDisplayStub}},
		{"the sequence stub", frame("  Display \"output/a.#s.tif\" \"file\" \"rgba\"\n"), []string{RuleDisplayStub}},
		{"a framebuffer", frame("  Display \"screen\" \"framebuffer\" \"rgb\"\n"), []string{RuleDisplayFramebuffer}},
		{"no Display", frame(""), []string{RuleNoDisplay}},
		{"#f with no FrameBegin", "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\nWorldBegin\nWorldEnd\n", []string{RuleDisplayStub}},
		{"a plain output name with no FrameBegin", "Display \"output/shot.0001.tif\" \"file\" \"rgba\"\nWorldBegin\nWorldEnd\n", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := verifyFiles(t, perFrameBundle(t, tc.rib, nil))
			if got := ruleIDs(report); !slices.Equal(got, tc.want) {
				t.Fatalf("rules = %v, want %v\n%+v", got, tc.want, report.RuleViolations)
			}
			for _, v := range report.RuleViolations {
				if v.File != "scene/shot.0001.rib" || v.Message == "" {
					t.Errorf("the violation does not name its file or has no message: %+v", v)
				}
			}
		})
	}
}

func TestVerifyOutputCollision(t *testing.T) {
	files := fixtureFiles(t)
	for _, name := range []string{"scene/shot.0001.rib", "scene/shot.0002.rib"} {
		files[name] = strings.ReplaceAll(files[name], `"output/shot.#4f.tif"`, `"output/same.tif"`)
	}
	report := verifyFiles(t, withManifest(t, files, nil))
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleOutputCollision}) {
		t.Fatalf("rules = %v, want [output-collision]\n%+v", got, report.RuleViolations)
	}
	if v := report.RuleViolations[0]; !strings.Contains(v.Message, "output/same.tif") || !strings.Contains(v.Message, "1") || !strings.Contains(v.Message, "2") {
		t.Fatalf("the message does not name the file and the two frames: %q", v.Message)
	}
}

func TestVerifyASequenceDisplayWithNoFrameStubCollidesAcrossFrames(t *testing.T) {
	scene := "Display \"output/fixed.tif\" \"file\" \"rgba\"\nFrameBegin 1\nFrameEnd\nFrameBegin 2\nFrameEnd\n"
	report := verifyFiles(t, sequenceBundle(t, scene, "1-2"))
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleOutputCollision}) {
		t.Fatalf("rules = %v, want [output-collision]\n%+v", got, report.RuleViolations)
	}
}

func TestVerifyMakeStatements(t *testing.T) {
	for _, name := range []string{"MakeTexture", "MakeShadow", "MakeLatLongEnvironment", "MakeCubeFaceEnvironment", "MakeBrickMap"} {
		t.Run(name, func(t *testing.T) {
			rib := "FrameBegin 1\n  Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n  " + name + " \"in.tif\" \"out.tx\"\n  WorldBegin\n  WorldEnd\nFrameEnd\n"
			report := verifyFiles(t, perFrameBundle(t, rib, nil))
			if got := ruleIDs(report); !slices.Equal(got, []string{RuleMakeStatement}) {
				t.Fatalf("rules = %v, want [make-statement]", got)
			}
			if v := report.RuleViolations[0]; v.Line != 3 || !strings.HasPrefix(v.Statement, name) || v.File != "scene/shot.0001.rib" {
				t.Fatalf("the violation does not locate the statement: %+v", v)
			}
		})
	}
}

func TestVerifyPathCharacter(t *testing.T) {
	base := validBundle(t)
	tests := []struct {
		name  string
		extra string
		bad   bool
	}{
		{"a colon", "scene/a:b.rib", true},
		{"a control character", "scene/a\x07b.rib", true},
		{"a path that is not UTF-8", "scene/\xff.rib", true},
		{"NFC and NFD are plain names", "textures/\u00e9.tex", false},
		{"NFD", "textures/e\u0301.tex", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			for k, v := range base {
				files[k] = v
			}
			files[tc.extra] = "x"
			report := verifyFiles(t, files)
			var found bool
			for _, v := range report.RuleViolations {
				if v.Rule == RulePathCharacter && v.File == tc.extra {
					found = true
				}
			}
			if found != tc.bad {
				t.Fatalf("path-character reported = %v, want %v for %q\n%+v", found, tc.bad, tc.extra, report.RuleViolations)
			}
		})
	}
}

func TestVerifyArchiveNames(t *testing.T) {
	archive := func(name string) string {
		return "FrameBegin 1\n  Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n  ReadArchive \"" + name + "\"\nFrameEnd\n"
	}
	tests := []struct {
		name string
		rib  string
		want []string
	}{
		{"255 bytes", archive(strings.Repeat("a", 251) + ".rib"), nil},
		{"256 bytes", archive(strings.Repeat("a", 252) + ".rib"), []string{RuleArchiveNameLength}},
		{"a name with .. in it", archive("../x.rib"), []string{RulePathCharacter}},
		{"a name with a colon", archive("a:b.rib"), []string{RulePathCharacter}},
		{"the shared archive", archive("set.rib"), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := verifyFiles(t, perFrameBundle(t, tc.rib, nil))
			if got := ruleIDs(report); !slices.Equal(got, tc.want) {
				t.Fatalf("rules = %v, want %v\n%+v", got, tc.want, report.RuleViolations)
			}
		})
	}
}

func TestVerifyArchivesAreFollowed(t *testing.T) {
	files := fixtureFiles(t)
	files["scene/set.rib"] = "ReadArchive \"deeper.rib\"\n"
	files["scene/deeper.rib"] = "MakeTexture \"a\" \"b\"\n"
	report := verifyFiles(t, withManifest(t, files, nil))
	if got := ruleIDs(report); !slices.Equal(got, []string{RuleMakeStatement}) {
		t.Fatalf("rules = %v, want [make-statement]", got)
	}
	if report.RuleViolations[0].File != "scene/deeper.rib" {
		t.Fatalf("the statement is in %s, want scene/deeper.rib", report.RuleViolations[0].File)
	}
	files["scene/set.rib"] = "ReadArchive \"set.rib\"\n" // a cycle ends
	files["scene/deeper.rib"] = "# nothing\n"
	if report := verifyFiles(t, withManifest(t, files, nil)); !report.Valid() {
		t.Fatalf("an archive that reads itself fails: %+v", report)
	}
}

func TestVerifyBinaryAndBrokenRIB(t *testing.T) {
	binary := verifyFiles(t, perFrameBundle(t, "FrameBegin 1\n\x80\x01\x02\n", nil))
	if got := ruleIDs(binary); !slices.Equal(got, []string{RuleBinaryRIB}) {
		t.Fatalf("binary: rules = %v, want [binary-rib]", got)
	}
	broken := verifyFiles(t, perFrameBundle(t, "FrameBegin 1\nDisplay \"unterminated\n", nil))
	if got := ruleIDs(broken); !slices.Equal(got, []string{RuleRIBSyntax}) {
		t.Fatalf("broken: rules = %v, want [rib-syntax]", got)
	}
	if broken.RuleViolations[0].File != "scene/shot.0001.rib" || broken.RuleViolations[0].Message == "" {
		t.Fatalf("the violation does not name its file: %+v", broken.RuleViolations[0])
	}
}

func TestVerifyFramesMismatch(t *testing.T) {
	t.Run("a per-frame frame with no RIB", func(t *testing.T) {
		files := fixtureFiles(t)
		delete(files, "scene/shot.0003.rib")
		report := verifyFiles(t, withManifest(t, files, nil))
		if got := ruleIDs(report); !slices.Equal(got, []string{RuleFramesMismatch}) {
			t.Fatalf("rules = %v, want [frames-mismatch]", got)
		}
		if !strings.Contains(report.RuleViolations[0].Message, "3") {
			t.Fatalf("the message does not name frame 3: %q", report.RuleViolations[0].Message)
		}
	})
	t.Run("a sequence frame with no FrameBegin block", func(t *testing.T) {
		report := verifyFiles(t, sequenceBundle(t, readTestdata(t, "scene-sequence/scene.rib"), "1-4"))
		if got := ruleIDs(report); !slices.Equal(got, []string{RuleFramesMismatch}) {
			t.Fatalf("rules = %v, want [frames-mismatch]", got)
		}
		if !strings.Contains(report.RuleViolations[0].Message, "4") {
			t.Fatalf("the message does not name frame 4: %q", report.RuleViolations[0].Message)
		}
	})
}

func TestVerifyTemplateErrors(t *testing.T) {
	t.Run("a rule violation", func(t *testing.T) {
		job := jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "", Frames: "1-3", ThreadsPerTask: 2})
		template, err := jobmodel.Encode(job)
		if err != nil {
			t.Fatal(err)
		}
		files := fixtureFiles(t)
		files["template.json"] = string(template)
		report := verifyFiles(t, withManifest(t, files, func(m *Manifest) { m.Presteps = Presteps{} }))
		if len(report.TemplateErrors) == 0 {
			t.Fatalf("no template error:\n%+v", report)
		}
		if e := report.TemplateErrors[0]; e.Path != "name" || e.Rule != jobmodel.RuleName {
			t.Fatalf("template error = %+v, want path name and rule %s", e, jobmodel.RuleName)
		}
		if report.Valid() {
			t.Fatal("a bundle with a template error is valid")
		}
	})
	t.Run("a template that cannot be read", func(t *testing.T) {
		files := fixtureFiles(t)
		files["template.json"] = `{"specificationVersion": "jobtemplate-2023-09", "surprise": 1}`
		report := verifyFiles(t, withManifest(t, files, func(m *Manifest) { m.Presteps = Presteps{} }))
		if len(report.TemplateErrors) != 1 || !strings.Contains(report.TemplateErrors[0].Path+report.TemplateErrors[0].Message, "surprise") {
			t.Fatalf("template errors = %+v, want one that names the unknown field", report.TemplateErrors)
		}
	})
}

func TestVerifyReportsEveryViolationOfOneBundleInOnePass(t *testing.T) {
	rib := "FrameBegin 1\n  Display \"/tmp/x.#h.tif\" \"file\" \"rgba\"\n  MakeTexture \"a\" \"b\"\n" +
		"  Option \"statistics\" \"string filename\" [\"/var/log/s.txt\"]\n  ReadArchive \"" + strings.Repeat("a", 260) + "\"\nFrameEnd\n"
	files := fixtureFiles(t)
	files["scene/shot.0001.rib"] = rib
	delete(files, "scene/shot.0003.rib")
	bundle := withManifest(t, files, nil)
	bundle["scene/extra.rib"] = "x"
	bundle["scene/set.rib"] += "# changed\n"
	report := verifyFiles(t, bundle)
	want := []string{RuleArchiveNameLength, RuleDisplayStub, RuleFramesMismatch, RuleMakeStatement}
	got := ruleIDs(report)
	for _, rule := range want {
		if !slices.Contains(got, rule) {
			t.Errorf("rule %s not reported; rules = %v", rule, got)
		}
	}
	if len(report.AbsolutePaths) != 1 || len(report.Changed) != 1 || len(report.Unreferenced) != 1 {
		t.Errorf("file and path findings missing:\n%+v", report)
	}
}

func TestReportValidIgnoresInformation(t *testing.T) {
	report := Report{
		Procedurals: []ProceduralFlag{{Kind: KindRunProgram, File: "scene/a.rib", Line: 1, Statement: "x"}},
		Native:      []NativeFlag{{Path: "a.so", Kind: KindLibraryName}},
		Notes:       []Violation{{Rule: "flags-divergence", Message: "m"}},
	}
	if !report.Valid() {
		t.Fatal("information made the report invalid")
	}
	for name, failing := range map[string]Report{
		"missing":      {Missing: []string{"a"}},
		"changed":      {Changed: []string{"a"}},
		"unreferenced": {Unreferenced: []string{"a"}},
		"absolute":     {AbsolutePaths: []AbsolutePath{{Path: "/a"}}},
		"rule":         {RuleViolations: []Violation{{Rule: "x"}}},
		"template":     {TemplateErrors: []jobmodel.ValidationError{{Path: "a"}}},
	} {
		if failing.Valid() {
			t.Errorf("a report with %s is valid", name)
		}
	}
}

func TestReportWithEmptyListsHasNoNil(t *testing.T) {
	r := (Report{}).withEmptyLists()
	if r.Missing == nil || r.Changed == nil || r.Unreferenced == nil || r.AbsolutePaths == nil ||
		r.RuleViolations == nil || r.TemplateErrors == nil || r.Procedurals == nil || r.Native == nil || r.Notes == nil {
		t.Fatalf("a list is nil: %+v", r)
	}
}
