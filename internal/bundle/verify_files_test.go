package bundle

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestVerifyAcceptsAValidBundle(t *testing.T) {
	files := validBundle(t)
	report, err := Verify(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("a valid bundle failed:\n%+v", report)
	}
	if len(files) < 8 {
		t.Fatalf("the test bundle holds only %d files", len(files))
	}
}

func TestVerifyReportsAChangedAMissingAndAnUnreferencedFileInOneRun(t *testing.T) {
	files := validBundle(t)
	files["scene/set.rib"] += "# edited\n"
	delete(files, "textures/wood.tex")
	files["scene/extra.rib"] = "# not in the manifest\n"
	report, err := Verify(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if report.Valid() {
		t.Fatal("a bundle with three faults is valid")
	}
	for name, got := range map[string][]string{
		"Missing":      report.Missing,
		"Changed":      report.Changed,
		"Unreferenced": report.Unreferenced,
	} {
		want := map[string][]string{
			"Missing":      {"textures/wood.tex"},
			"Changed":      {"scene/set.rib"},
			"Unreferenced": {"scene/extra.rib"},
		}[name]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestVerifyDetectsAChangeThatKeepsTheSize(t *testing.T) {
	files := validBundle(t)
	content := files["textures/wood.tex"]
	files["textures/wood.tex"] = "X" + content[1:]
	report, err := Verify(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if want := []string{"textures/wood.tex"}; !reflect.DeepEqual(report.Changed, want) {
		t.Fatalf("Changed = %v, want %v", report.Changed, want)
	}
}

func TestVerifyIgnoresTheThreeIgnoredDirectories(t *testing.T) {
	files := validBundle(t)
	files["output/shot.0001.tif"] = "pixels"
	files["generated/shaders/wood.rslo"] = "object"
	files["run/state.json"] = "{}"
	fsys := &recordingFS{files: mapFS(files)}
	report, err := Verify(fsys, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("files under the ignored directories made the bundle fail:\n%+v", report)
	}
	if len(fsys.opened) == 0 {
		t.Fatal("Verify opened nothing")
	}
	for _, name := range fsys.opened {
		for _, ignored := range []string{"output", "generated", "run"} {
			if name == ignored || len(name) > len(ignored) && name[:len(ignored)+1] == ignored+"/" {
				t.Errorf("Verify opened %q under the ignored directory %s/", name, ignored)
			}
		}
	}
}

func TestVerifyAcceptsAnAssetReferencesFileAndItsAbsolutePaths(t *testing.T) {
	files := validBundle(t)
	files["asset_references.json"] = `{"assetReferences": {"inputs": {"filenames": ["/mnt/render/shared/wood.tex"]}}}` + "\n"
	report, err := Verify(mapFS(files), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("asset_references.json made the bundle fail:\n%+v", report)
	}
}

func TestVerifyChecksAnAssetReferencesFileTheManifestLists(t *testing.T) {
	files := fixtureFiles(t)
	files["asset_references.json"] = "{}\n"
	listed := withManifest(t, files, nil)
	listed["asset_references.json"] = `{"edited": true}` + "\n"
	report, err := Verify(mapFS(listed), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if want := []string{"asset_references.json"}; !reflect.DeepEqual(report.Changed, want) {
		t.Fatalf("Changed = %v, want %v", report.Changed, want)
	}
}

func TestVerifyOfAMovedBundleNeedsNoEdit(t *testing.T) {
	first := filepath.Join(t.TempDir(), "first")
	writeTree(t, first, validBundle(t))
	check := func(root string) {
		t.Helper()
		report, err := Verify(os.DirFS(root), nil)
		if err != nil {
			t.Fatalf("Verify(%s): %v", root, err)
		}
		if !report.Valid() {
			t.Fatalf("Verify(%s) failed:\n%+v", root, report)
		}
	}
	check(first)
	second := filepath.Join(t.TempDir(), "moved here")
	if err := os.Rename(first, second); err != nil {
		t.Fatal(err)
	}
	check(second)
}

func TestVerifyOfAnUnreadableBundleIsAnError(t *testing.T) {
	valid := validBundle(t)
	missing := map[string]string{}
	for name, content := range valid {
		if name != ManifestFile {
			missing[name] = content
		}
	}
	invalid := map[string]string{ManifestFile: replaceOnce(t, valid[ManifestFile], `"orender-dispatch.manifest"`, `"other"`)}
	tests := []struct {
		name  string
		files map[string]string
	}{
		{"no manifest", missing},
		{"a manifest that is not JSON", map[string]string{ManifestFile: "not json"}},
		{"a manifest that breaks its rules", invalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Verify(mapFS(tc.files), nil)
			if !errors.Is(err, ErrUnreadable) {
				t.Fatalf("Verify error = %v, want ErrUnreadable", err)
			}
		})
	}
}
