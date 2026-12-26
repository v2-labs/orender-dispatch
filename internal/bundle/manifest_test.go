package bundle

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const hashA = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // SHA-256 of "abc"

// validManifest is the example of contracts/bundle-format.md, reduced to two frames.
func validManifest() Manifest {
	return Manifest{
		Format:            "orender-dispatch.manifest",
		Version:           "1.0.0",
		OpenRenderVersion: "1.0.0-dev",
		Scene:             Scene{Layout: "per-frame", Pattern: "scene/shot.####.rib", Padding: 4},
		Frames:            "1-2",
		Outputs: map[string][]string{
			"1": {"output/shot.0001.tif"},
			"2": {"output/shot.0002.tif"},
		},
		Directories: []DirEntry{
			{Path: "output", Contents: "ignored"},
			{Path: "generated", Contents: "ignored"},
			{Path: "run", Contents: "ignored"},
		},
		Files: []FileEntry{
			{Path: "parameter_values.json", Size: 141, SHA256: hashA},
			{Path: "scene/set.rib", Size: 20480, SHA256: hashA},
			{Path: "scene/shot.0001.rib", Size: 812, SHA256: hashA},
			{Path: "scene/shot.0002.rib", Size: 812, SHA256: hashA},
			{Path: "shaders/common.slh", Size: 512, SHA256: hashA},
			{Path: "shaders/wood.sl", Size: 3010, SHA256: hashA},
			{Path: "template.json", Size: 2650, SHA256: hashA},
			{Path: "textures/wood.tex", Size: 1048576, SHA256: hashA},
		},
		Procedurals: []ProceduralFlag{},
		Native:      []NativeFlag{},
		SharedRoots: []string{},
		Presteps: Presteps{
			Shaders:  []ShaderJob{{Source: "wood.sl", Output: "wood.rslo", Format: "rslo", Includes: []string{"shaders/common.slh"}}},
			Textures: []TextureJob{{Input: "wood.tex", Output: "wood.tx", Mode: "texture", Options: []string{}}},
		},
	}
}

func TestManifestRoundTripsAndWritesEmptyListsAsEmptyArrays(t *testing.T) {
	sequence := validManifest()
	sequence.Scene = Scene{Layout: "sequence", File: "scene/shot.rib"}
	sequence.Files[2].Path = "scene/shot.rib"
	sequence.Files = append(sequence.Files[:3:3], sequence.Files[4:]...)
	for _, tc := range []struct {
		name     string
		manifest Manifest
	}{
		{"per-frame", validManifest()},
		{"sequence", sequence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.manifest.Validate(); err != nil {
				t.Fatalf("the test manifest is invalid: %v", err)
			}
			data, err := tc.manifest.Encode()
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if len(data) == 0 {
				t.Fatal("Encode wrote nothing")
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatalf("the manifest is not JSON: %v", err)
			}
			for _, name := range []string{"procedurals", "native", "shared_roots"} {
				if got := string(bytes.TrimSpace(fields[name])); got != "[]" {
					t.Errorf("%s is %q, want []", name, got)
				}
			}
			var presteps struct {
				Textures []struct {
					Options json.RawMessage `json:"options"`
				} `json:"textures"`
			}
			if err := json.Unmarshal(fields["presteps"], &presteps); err != nil {
				t.Fatal(err)
			}
			if len(presteps.Textures) != 1 || string(presteps.Textures[0].Options) != "[]" {
				t.Errorf("a texture job's options are %+v, want [] and not null", presteps.Textures)
			}
			got, err := DecodeManifest(data)
			if err != nil {
				t.Fatalf("DecodeManifest: %v", err)
			}
			if !reflect.DeepEqual(got, tc.manifest) {
				t.Fatalf("round trip changed the manifest:\n got %+v\nwant %+v", got, tc.manifest)
			}
		})
	}
}

func TestManifestEncodeWritesNilListsAsEmptyArrays(t *testing.T) {
	m := validManifest()
	m.Procedurals, m.Native, m.SharedRoots = nil, nil, nil
	m.Presteps.Textures[0].Options = nil
	data, err := m.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(string(data), "null") {
		t.Fatalf("the manifest holds a null:\n%s", data)
	}
}

func TestManifestDirectoriesAreOutputGeneratedAndRunIgnored(t *testing.T) {
	m := validManifest()
	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []DirEntry{{"output", "ignored"}, {"generated", "ignored"}, {"run", "ignored"}}
	if !reflect.DeepEqual(got.Directories, want) {
		t.Fatalf("directories = %+v, want %+v", got.Directories, want)
	}
}

func TestDecodeManifestRefusesUnknownFields(t *testing.T) {
	data, err := validManifest().Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for name, mutate := range map[string]func(string) string{
		"top level": func(s string) string { return strings.Replace(s, `"frames"`, `"surprise": 1, "frames"`, 1) },
		"scene":     func(s string) string { return strings.Replace(s, `"layout"`, `"colour": "red", "layout"`, 1) },
		"file":      func(s string) string { return strings.Replace(s, `"size"`, `"mode": 420, "size"`, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			changed := mutate(string(data))
			if changed == string(data) {
				t.Fatal("the mutation changed nothing")
			}
			if _, err := DecodeManifest([]byte(changed)); err == nil {
				t.Fatal("DecodeManifest accepted an unknown field")
			}
		})
	}
	if _, err := DecodeManifest([]byte(`{"format": "orender-dispatch.manifest"} {}`)); err == nil {
		t.Error("DecodeManifest accepted trailing data")
	}
	if _, err := DecodeManifest([]byte(`not json`)); err == nil {
		t.Error("DecodeManifest accepted text that is not JSON")
	}
}

func TestManifestValidateRefusesEachConstrainedField(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		field  string
	}{
		{"format", func(m *Manifest) { m.Format = "other" }, "format"},
		{"version of another major", func(m *Manifest) { m.Version = "2.0.0" }, "version"},
		{"version that is not SemVer", func(m *Manifest) { m.Version = "one" }, "version"},
		{"empty openRender version", func(m *Manifest) { m.OpenRenderVersion = "" }, "openrender_version"},
		{"openRender version with a space", func(m *Manifest) { m.OpenRenderVersion = "1.0 dev" }, "openrender_version"},
		{"unknown layout", func(m *Manifest) { m.Scene.Layout = "chunked" }, "scene.layout"},
		{"per-frame without a pattern", func(m *Manifest) { m.Scene.Pattern = "" }, "scene.pattern"},
		{"pattern outside scene", func(m *Manifest) { m.Scene.Pattern = "shot.####.rib" }, "scene.pattern"},
		{"pattern with two runs of #", func(m *Manifest) { m.Scene.Pattern = "scene/a.##.b.##.rib" }, "scene.pattern"},
		{"padding that does not match the pattern", func(m *Manifest) { m.Scene.Padding = 3 }, "scene.padding"},
		{"per-frame with a file", func(m *Manifest) { m.Scene.File = "scene/shot.rib" }, "scene.file"},
		{"sequence without a file", func(m *Manifest) { m.Scene = Scene{Layout: "sequence"} }, "scene.file"},
		{"sequence with a pattern", func(m *Manifest) {
			m.Scene = Scene{Layout: "sequence", File: "scene/shot.rib", Pattern: "scene/shot.####.rib"}
		}, "scene.pattern"},
		{"sequence file with a colon", func(m *Manifest) { m.Scene = Scene{Layout: "sequence", File: "scene/a:b.rib"} }, "scene.file"},
		{"frames that do not parse", func(m *Manifest) { m.Frames = "1,,2" }, "frames"},
		{"frames that are not canonical", func(m *Manifest) { m.Frames = "1,2" }, "frames"},
		{"empty frames", func(m *Manifest) { m.Frames = "" }, "frames"},
		{"a frame with no outputs entry", func(m *Manifest) { delete(m.Outputs, "2") }, "outputs"},
		{"a frame with an empty outputs entry", func(m *Manifest) { m.Outputs["2"] = []string{} }, "outputs"},
		{"an empty output path", func(m *Manifest) { m.Outputs["2"] = []string{""} }, "outputs"},
		{"an outputs entry for a frame outside frames", func(m *Manifest) { m.Outputs["7"] = []string{"output/x.tif"} }, "outputs"},
		{"an outputs key that is not a frame number", func(m *Manifest) { m.Outputs["two"] = []string{"output/x.tif"} }, "outputs"},
		{"one output path under two frames", func(m *Manifest) { m.Outputs["2"] = []string{"output/shot.0001.tif"} }, "outputs"},
		{"a missing directory entry", func(m *Manifest) { m.Directories = m.Directories[:2] }, "directories"},
		{"a directory whose contents are not ignored", func(m *Manifest) { m.Directories[1].Contents = "listed" }, "directories"},
		{"an extra directory", func(m *Manifest) { m.Directories = append(m.Directories, DirEntry{"scene", "ignored"}) }, "directories"},
		{"files out of order", func(m *Manifest) { m.Files[0], m.Files[1] = m.Files[1], m.Files[0] }, "files[1]"},
		{"a file listed twice", func(m *Manifest) { m.Files[1] = m.Files[0] }, "files[1]"},
		{"an absolute file path", func(m *Manifest) { m.Files[0].Path = "/etc/passwd" }, "files[0].path"},
		{"a file path with a .. component", func(m *Manifest) { m.Files[2].Path = "scene/../shot.rib" }, "files[2].path"},
		{"a file path with a colon", func(m *Manifest) { m.Files[3].Path = "scene/a:b.rib" }, "files[3].path"},
		{"a file path with a control character", func(m *Manifest) { m.Files[3].Path = "scene/a\x07b.rib" }, "files[3].path"},
		{"a file path that is not UTF-8", func(m *Manifest) { m.Files[3].Path = "scene/\xff.rib" }, "files[3].path"},
		{"a file path with an empty component", func(m *Manifest) { m.Files[3].Path = "scene//a.rib" }, "files[3].path"},
		{"the manifest listing itself", func(m *Manifest) {
			m.Files = append(m.Files, FileEntry{Path: "manifest.json", Size: 1, SHA256: hashA})
		}, "files[8].path"},
		{"a file under output", func(m *Manifest) { m.Files[0].Path = "output/a.tif" }, "files[0].path"},
		{"a negative size", func(m *Manifest) { m.Files[0].Size = -1 }, "files[0].size"},
		{"an upper case digest", func(m *Manifest) { m.Files[0].SHA256 = strings.ToUpper(hashA) }, "files[0].sha256"},
		{"a short digest", func(m *Manifest) { m.Files[0].SHA256 = hashA[:63] }, "files[0].sha256"},
		{"a relative shared root", func(m *Manifest) { m.SharedRoots = []string{"mnt/render"} }, "shared_roots[0]"},
		{"an unknown shader format", func(m *Manifest) { m.Presteps.Shaders[0].Format = "dxil" }, "presteps.shaders[0].format"},
		{"an empty shader source", func(m *Manifest) { m.Presteps.Shaders[0].Source = "" }, "presteps.shaders[0].source"},
		{"a shader output with a slash", func(m *Manifest) { m.Presteps.Shaders[0].Output = "a/b.rslo" }, "presteps.shaders[0].output"},
		{"unsorted includes", func(m *Manifest) {
			m.Presteps.Shaders[0].Includes = []string{"shaders/wood.sl", "shaders/common.slh"}
		}, "presteps.shaders[0].includes"},
		{"an include that is not a file entry", func(m *Manifest) {
			m.Presteps.Shaders[0].Includes = []string{"shaders/other.slh"}
		}, "presteps.shaders[0].includes[0]"},
		{"an include outside shaders", func(m *Manifest) {
			m.Presteps.Shaders[0].Includes = []string{"scene/set.rib"}
		}, "presteps.shaders[0].includes[0]"},
		{"an unknown texture mode", func(m *Manifest) { m.Presteps.Textures[0].Mode = "cube" }, "presteps.textures[0].mode"},
		{"an empty texture option", func(m *Manifest) { m.Presteps.Textures[0].Options = []string{"-x", ""} }, "presteps.textures[0].options[1]"},
		{"an empty texture input", func(m *Manifest) { m.Presteps.Textures[0].Input = "" }, "presteps.textures[0].input"},
		{"a texture output with a slash", func(m *Manifest) { m.Presteps.Textures[0].Output = "a/b.tx" }, "presteps.textures[0].output"},
		{"an unknown procedural kind", func(m *Manifest) {
			m.Procedurals = []ProceduralFlag{{Kind: "Other", File: "scene/set.rib", Line: 1, Statement: "x"}}
		}, "procedurals[0].kind"},
		{"an unknown native kind", func(m *Manifest) { m.Native = []NativeFlag{{Path: "x.so", Kind: "wasm"}} }, "native[0].kind"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	if err := validManifest().Validate(); err != nil {
		t.Fatalf("the unmodified manifest is invalid: %v", err)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m)
			err := m.Validate()
			if err == nil {
				t.Fatal("Validate accepted the manifest")
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("the error does not name %q: %v", tc.field, err)
			}
		})
	}
}

func TestManifestValidateReportsEveryViolation(t *testing.T) {
	m := validManifest()
	m.Format = "other"
	m.Frames = "1,,2"
	m.Files[0].Size = -1
	err := m.Validate()
	if err == nil {
		t.Fatal("Validate accepted the manifest")
	}
	for _, field := range []string{"format", "frames", "files[0].size"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("the error does not name %q: %v", field, err)
		}
	}
}

func TestValidPathRules(t *testing.T) {
	tests := []struct {
		path string
		ok   bool
	}{
		{"scene/shot.0001.rib", true},
		{"a", true},
		{"textures/ünï.tex", true},
		{"", false},
		{"/abs", false},
		{"a/../b", false},
		{"..", false},
		{".", false},
		{"a/./b", false},
		{"a//b", false},
		{"a/", false},
		{"a:b", false},
		{"a\tb", false},
		{"a\x7fb", false},
		{"\xff", false},
	}
	for _, tc := range tests {
		reason := pathProblem(tc.path)
		if (reason == "") != tc.ok {
			t.Errorf("pathProblem(%q) = %q, ok should be %v", tc.path, reason, tc.ok)
		}
	}
}

// A-1: paths are compared byte for byte and nothing is normalised, so a name in NFC and the same
// name in NFD are two entries, and a path that is not valid UTF-8 is refused.
func TestManifestKeepsNFCAndNFDAsTwoDistinctEntries(t *testing.T) {
	m := validManifest()
	nfc, nfd := "textures/\u00e9.tex", "textures/e\u0301.tex"
	m.Files = append(m.Files, FileEntry{Path: nfd, Size: 1, SHA256: hashA}, FileEntry{Path: nfc, Size: 1, SHA256: hashA})
	slices.SortFunc(m.Files, func(a, b FileEntry) int { return strings.Compare(a.Path, b.Path) })
	data, err := m.Encode()
	if err != nil {
		t.Fatalf("two names that differ only in normalisation were refused: %v", err)
	}
	got, err := DecodeManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range got.Files {
		paths = append(paths, f.Path)
	}
	if !slices.Contains(paths, nfc) || !slices.Contains(paths, nfd) {
		t.Fatalf("the round trip normalised a path: %q", paths)
	}
	m.Files[0].Path = "scene/\xff.rib"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("a path that is not UTF-8 was accepted: %v", err)
	}
}
