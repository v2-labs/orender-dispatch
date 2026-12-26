package bundle

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestShowSummarisesACollectedBundle(t *testing.T) {
	opts := collectOptions(t)
	opts.Shaders = []string{absTestdata(t, "scene-per-frame/wood.sl")}
	opts.Threads = 4
	mustCollect(t, opts)
	got, err := Show(os.DirFS(opts.Out), nil)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Job != "shot" || got.Layout != LayoutPerFrame || got.Scene != "scene/shot.####.rib" || got.Frames != "1-3" || got.FrameCount != 3 || got.OpenRenderVersion != "1.0.0-dev" {
		t.Errorf("header = %+v", got)
	}
	if want := []string{"CompileShaders", "Render"}; !slices.Equal(got.Steps, want) {
		t.Errorf("steps = %v, want %v", got.Steps, want)
	}
	if len(got.Presteps.Shaders) != 1 || got.Presteps.Shaders[0].Output != "wood.rslo" {
		t.Errorf("presteps = %+v", got.Presteps)
	}
	values := map[string]any{}
	for _, p := range got.Parameters {
		values[p.Name] = p.Value
	}
	if values["Frames"] != "1-3" || values["ThreadsPerTask"] != int64(4) || values["OpenRenderHome"] != "auto" {
		t.Errorf("parameters = %+v", got.Parameters)
	}
	if _, has := values["BundleRoot"]; !has {
		t.Errorf("the parameters with a default of their own are missing: %+v", got.Parameters)
	}
	m := readManifest(t, opts.Out)
	var size int64
	for _, f := range m.Files {
		size += f.Size
	}
	if got.FileCount != len(m.Files) || got.TotalSize != size || size == 0 {
		t.Errorf("file count %d, total size %d; want %d and %d", got.FileCount, got.TotalSize, len(m.Files), size)
	}
	if len(got.Procedurals) != 0 || len(got.Native) != 0 {
		t.Errorf("flags = %+v %+v", got.Procedurals, got.Native)
	}
}

func TestShowRendersTextAndJSON(t *testing.T) {
	files := withManifest(t, fixtureFiles(t), func(m *Manifest) {
		m.Procedurals = []ProceduralFlag{{Kind: KindRunProgram, File: "scene/set.rib", Line: 42, Statement: `Procedural "RunProgram" ["gen" ""]`}}
		m.SharedRoots = []string{"/mnt/render"}
	})
	summary, err := Show(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	text := summary.Text()
	for _, want := range []string{
		"shot", "per-frame", "scene/shot.####.rib", "1-3", "3 frames", "1.0.0-dev", "wood.sl", "wood.rslo",
		"Frames", "ThreadsPerTask", "OpenRenderHome", "RunProgram", "scene/set.rib:42", "/mnt/render",
		"8 files",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not hold %q:\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "\n") {
		t.Error("the text does not end with a newline")
	}
	data, err := summary.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var back Summary
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("the JSON does not decode: %v\n%s", err, data)
	}
	if back.Job != "shot" || back.FrameCount != 3 || len(back.Procedurals) != 1 || back.FileCount != 8 {
		t.Errorf("the JSON lost something: %+v", back)
	}
	if strings.Count(strings.TrimSpace(string(data)), "\n") == 0 && len(data) > 0 && data[0] != '{' {
		t.Errorf("the JSON is not one object: %s", data)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"native", "shared_roots", "procedurals", "parameters", "steps"} {
		if string(raw[key]) == "null" {
			t.Errorf("%s is null, want a list", key)
		}
	}
}

func TestShowOfAnUnreadableBundleIsAnError(t *testing.T) {
	valid := validBundle(t)
	noTemplate := map[string]string{}
	for name, content := range valid {
		if name != TemplateFile {
			noTemplate[name] = content
		}
	}
	noManifest := map[string]string{TemplateFile: valid[TemplateFile]}
	for name, files := range map[string]map[string]string{"no manifest": noManifest, "no template": noTemplate} {
		if _, err := Show(mapFS(files), nil); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: error = %v, want ErrUnreadable", name, err)
		}
	}
	broken := map[string]string{}
	for name, content := range valid {
		broken[name] = content
	}
	broken[TemplateFile] = "not json"
	if _, err := Show(mapFS(broken), nil); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a template that is not JSON: error = %v, want ErrUnreadable", err)
	}
}

func TestShowDoesNotNeedTheFilesToVerify(t *testing.T) {
	files := validBundle(t)
	files["scene/set.rib"] += "# changed after the manifest\n"
	if _, err := Show(mapFS(files), nil); err != nil {
		t.Fatalf("Show of a bundle that fails verification: %v", err)
	}
}
