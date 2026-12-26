package bundle

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/v2-labs/orender-dispatch/internal/framerange"
	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// readTestdata reads a file of the testdata directory.
func readTestdata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	return string(data)
}

// fixtureFiles returns the files of a per-frame bundle made from the fixture scene-per-frame
// without a manifest: the three RIBs and the archive in scene/, the texture, the shader, the
// template and the parameter values.
func fixtureFiles(t *testing.T) map[string]string {
	t.Helper()
	job := jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "shot", Frames: "1-3", ThreadsPerTask: 2, WithShaders: true})
	template, err := jobmodel.Encode(job)
	if err != nil {
		t.Fatalf("encoding the template: %v", err)
	}
	return map[string]string{
		"template.json":         string(template),
		"parameter_values.json": `{"parameterValues": [{"name": "Frames", "value": "1-3"}, {"name": "ThreadsPerTask", "value": 2}, {"name": "OpenRenderHome", "value": "auto"}]}` + "\n",
		"scene/shot.0001.rib":   readTestdata(t, "scene-per-frame/shot.0001.rib"),
		"scene/shot.0002.rib":   readTestdata(t, "scene-per-frame/shot.0002.rib"),
		"scene/shot.0003.rib":   readTestdata(t, "scene-per-frame/shot.0003.rib"),
		"scene/set.rib":         readTestdata(t, "scene-per-frame/set.rib"),
		"textures/wood.tex":     readTestdata(t, "scene-per-frame/wood.tex"),
		"shaders/wood.sl":       readTestdata(t, "scene-per-frame/wood.sl"),
	}
}

// fixtureManifest is the manifest of fixtureFiles for the files given, with its file list left
// for withManifest to compute.
func fixtureManifest() Manifest {
	return Manifest{
		Format:            ManifestFormat,
		Version:           ManifestVersion,
		OpenRenderVersion: "1.0.0-dev",
		Scene:             Scene{Layout: LayoutPerFrame, Pattern: "scene/shot.####.rib", Padding: 4},
		Frames:            "1-3",
		Outputs: map[string][]string{
			"1": {"output/shot.0001.tif"},
			"2": {"output/shot.0002.tif"},
			"3": {"output/shot.0003.tif"},
		},
		Directories: []DirEntry{{OutputDir, ContentsIgnored}, {GeneratedDir, ContentsIgnored}, {RunDir, ContentsIgnored}},
		Presteps: Presteps{
			Shaders: []ShaderJob{{Source: "wood.sl", Output: "wood.rslo", Format: FormatRslo, Includes: []string{}}},
		},
	}
}

// mapFS returns an in-memory file system holding files.
func mapFS(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

// withManifest returns files and a manifest.json that lists them with the sizes and digests
// they have now. mutate may change the manifest before it is written.
func withManifest(t *testing.T, files map[string]string, mutate func(*Manifest)) map[string]string {
	t.Helper()
	entries, err := ScanFiles(mapFS(files))
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}
	m := fixtureManifest()
	for _, entry := range entries {
		if entry.Path != ManifestFile {
			m.Files = append(m.Files, entry)
		}
	}
	if mutate != nil {
		mutate(&m)
	}
	data, err := m.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	out := make(map[string]string, len(files)+1)
	for name, content := range files {
		out[name] = content
	}
	out[ManifestFile] = string(data)
	return out
}

// writeTree writes files under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// validBundle returns the files of a bundle that passes every rule.
func validBundle(t *testing.T) map[string]string {
	t.Helper()
	return withManifest(t, fixtureFiles(t), nil)
}

// replaceOnce returns s with the first old replaced by replacement; it fails when old is absent.
func replaceOnce(t *testing.T, s, old, replacement string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("%q does not hold %q", s, old)
	}
	return strings.Replace(s, old, replacement, 1)
}

// itoa and pad3 write a frame number for the sequence helpers.
func itoa(n int) string { return strconv.Itoa(n) }

func pad3(n int) string { return fmt.Sprintf("%03d", n) }

// parseFrames lists the frames of a canonical range.
func parseFrames(s string) ([]int, error) { return framerange.Parse(s) }
