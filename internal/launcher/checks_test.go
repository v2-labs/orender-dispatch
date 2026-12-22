package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
)

// testManifest is a valid manifest of frames 1 to 3, one RIB each, with one shader and one
// texture pre-step.
func testManifest() bundle.Manifest {
	return bundle.Manifest{
		Format:            bundle.ManifestFormat,
		Version:           bundle.ManifestVersion,
		OpenRenderVersion: "1.0.0-dev",
		Scene:             bundle.Scene{Layout: bundle.LayoutPerFrame, Pattern: "scene/shot.####.rib", Padding: 4},
		Frames:            "1-3",
		Outputs: map[string][]string{
			"1": {"output/shot.0001.tif"},
			"2": {"output/shot.0002.tif", "output/shot.0002.z"},
			"3": {"output/shot.0003.tif"},
		},
		Directories: []bundle.DirEntry{
			{Path: bundle.OutputDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.GeneratedDir, Contents: bundle.ContentsIgnored},
			{Path: bundle.RunDir, Contents: bundle.ContentsIgnored},
		},
		Presteps: bundle.Presteps{
			Shaders:  []bundle.ShaderJob{{Source: "wood.sl", Output: "wood.rslo", Format: bundle.FormatRslo, Includes: []string{}}},
			Textures: []bundle.TextureJob{{Input: "wood.tif", Output: "wood.tx", Mode: bundle.ModeTexture, Options: []string{"-filter", "box"}}},
		},
	}
}

// writeBundle writes manifest.json of m into a new bundle root and returns the root.
func writeBundle(t *testing.T, m bundle.Manifest) string {
	t.Helper()
	root := t.TempDir()
	data, err := m.Encode()
	if err != nil {
		t.Fatalf("encoding the test manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, bundle.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// requestFor is a render request for the bundle at root, with the bundle's own directories.
func requestFor(root string, frame int) Request {
	return Request{
		Mode: ModeRender, BundleRoot: root,
		OutputDir: filepath.Join(root, "output"), GeneratedDir: filepath.Join(root, "generated"),
		Frame: frame, Threads: 2, OpenRenderHome: HomeAuto,
	}
}

func wantConfigError(t *testing.T, err error, mentions ...string) {
	t.Helper()
	var cfg *ConfigError
	if !errors.As(err, &cfg) {
		t.Fatalf("error = %v (%T), want a *ConfigError", err, err)
	}
	for _, text := range mentions {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("the error %q does not mention %q", err, text)
		}
	}
}

func TestCheckReadsTheManifestAndCreatesTheBundleDirectories(t *testing.T) {
	root := writeBundle(t, testManifest())
	m, err := Check(requestFor(root, 2))
	if err != nil {
		t.Fatal(err)
	}
	if m.Frames != "1-3" || len(m.Outputs["2"]) != 2 {
		t.Errorf("manifest = %+v", m)
	}
	for _, dir := range []string{"output", "generated"} {
		if info, err := os.Stat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			t.Errorf("%s was not created: %v", dir, err)
		}
	}
}

func TestCheckMissingOrUnreadableManifestIsAConfigurationError(t *testing.T) {
	empty := t.TempDir()
	_, err := Check(requestFor(empty, 1))
	wantConfigError(t, err, filepath.Join(empty, "manifest.json"))

	garbled := t.TempDir()
	if err := os.WriteFile(filepath.Join(garbled, "manifest.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Check(requestFor(garbled, 1))
	wantConfigError(t, err, "manifest")

	unreadable := writeBundle(t, testManifest())
	if err := os.Chmod(filepath.Join(unreadable, "manifest.json"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(unreadable, "manifest.json"), 0o644) })
	if os.Geteuid() != 0 {
		_, err = Check(requestFor(unreadable, 1))
		wantConfigError(t, err, "manifest")
	}
}

func TestCheckOutputMustBeTheBundlesOutputDirectory(t *testing.T) {
	root := writeBundle(t, testManifest())
	elsewhere := t.TempDir()
	req := requestFor(root, 1)
	req.OutputDir = elsewhere
	_, err := Check(req)
	wantConfigError(t, err, "--output", elsewhere, filepath.Join(root, "output"))

	// A missing directory is not the bundle's either, and is not created.
	req.OutputDir = filepath.Join(t.TempDir(), "no-such")
	_, err = Check(req)
	wantConfigError(t, err, req.OutputDir)
	if _, statErr := os.Stat(req.OutputDir); statErr == nil {
		t.Error("a directory that is not the bundle's was created")
	}
}

func TestCheckGeneratedMustBeTheBundlesGeneratedDirectory(t *testing.T) {
	root := writeBundle(t, testManifest())
	elsewhere := t.TempDir()
	for _, mode := range Modes() {
		req := requestFor(root, 1)
		req.Mode = mode
		req.GeneratedDir = elsewhere
		_, err := Check(req)
		wantConfigError(t, err, "--generated", elsewhere, filepath.Join(root, "generated"))
	}
}

func TestCheckComparesTheDirectoriesNotTheStrings(t *testing.T) {
	root := writeBundle(t, testManifest())
	if err := os.Mkdir(filepath.Join(root, "output"), 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Join(root, "output"), alias); err != nil {
		t.Fatal(err)
	}
	for _, spelling := range []string{
		filepath.Join(root, "output") + "/",
		filepath.Join(root, "..", filepath.Base(root), "output"),
		alias,
	} {
		req := requestFor(root, 1)
		req.OutputDir = spelling
		if _, err := Check(req); err != nil {
			t.Errorf("--output %q is the bundle's output directory: %v", spelling, err)
		}
	}
}

func TestCheckPreStepModesCheckOnlyGenerated(t *testing.T) {
	root := writeBundle(t, testManifest())
	for _, mode := range []Mode{ModeShaders, ModeTextures} {
		req := Request{Mode: mode, BundleRoot: root, GeneratedDir: filepath.Join(root, "generated"), OpenRenderHome: HomeAuto}
		if _, err := Check(req); err != nil {
			t.Errorf("%s: %v", mode, err)
		}
		if _, err := os.Stat(filepath.Join(root, "output")); err == nil && mode == ModeShaders {
			// The pre-step modes take no --output and have no use for the directory.
			t.Errorf("%s created the output directory", mode)
		}
	}
}

func TestCheckFrameMustBeOneOfTheManifestsFrames(t *testing.T) {
	m := testManifest()
	m.Frames, m.Outputs = "1,3", map[string][]string{"1": {"output/a.tif"}, "3": {"output/c.tif"}}
	root := writeBundle(t, m)
	for _, frame := range []int{1, 3} {
		if _, err := Check(requestFor(root, frame)); err != nil {
			t.Errorf("frame %d: %v", frame, err)
		}
	}
	for _, frame := range []int{2, 0, 4, -1} {
		_, err := Check(requestFor(root, frame))
		wantConfigError(t, err, "frame", "1,3")
	}
}
