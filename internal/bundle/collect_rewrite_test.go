package bundle

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// treeFiles lists the files under root as slash-separated relative paths, sorted.
func treeFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

func gzipped(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzipped(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the file is not gzip: %v", err)
	}
	text, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// sourceTree writes the producer's files under dir and returns dir.
func sourceTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, files)
	return dir
}

func newBundleRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "bundle")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAssetsRewriteTheThreeKindsOfReferenceAndLeaveTheRest(t *testing.T) {
	src := t.TempDir()
	lib := filepath.Join(src, "lib")
	writeTree(t, src, map[string]string{
		"lib/set.rib":        "ReadArchive \"" + lib + "/deep/inner.rib\"\nSphere 1 -1 1 360\n",
		"lib/deep/inner.rib": "Surface \"wood\" \"string texturename\" [\"" + lib + "/tex/inner.tex\"]\n",
		"lib/tex/wood.tex":   "wood bytes",
		"lib/tex/inner.tex":  "inner bytes",
	})
	scene := "FrameBegin 1\n" +
		"  Display \"/tmp/x.tif\" \"file\" \"rgba\"\n" +
		"  Option \"searchpath\" \"string texture\" [\"" + lib + "/tex:@:&:.:%HOME%/t\"]\n" +
		"  Option \"searchpath\" \"string shader\" [\"" + lib + "/sh\"]\n" +
		"  Option \"searchpath\" \"string archive\" [\"" + lib + "\"]\n" +
		"  Option \"searchpath\" \"string display\" [\"" + lib + "/disp\"]\n" +
		"  Option \"statistics\" \"string filename\" [\"/var/log/orender-stats.txt\"]\n" +
		"  ReadArchive \"" + lib + "/set.rib\"\n" +
		"  Surface \"wood\" \"string texturename\" [\"" + lib + "/tex/wood.tex\"] \"string note\" [\"" + lib + "/missing.tex\"]\n" +
		"  Procedural \"DynamicLoad\" [\"" + lib + "/gen.so\" \"x\"] [0 1 0 1 0 1]\n" +
		"FrameEnd\n"
	writeTree(t, src, map[string]string{"main.rib": scene})
	root := newBundleRoot(t)
	a := newAssets(root, nil)
	if err := a.addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := "FrameBegin 1\n" +
		"  Display \"/tmp/x.tif\" \"file\" \"rgba\"\n" +
		"  Option \"searchpath\" \"string texture\" [\"textures:@:&:.:%HOME%/t\"]\n" +
		"  Option \"searchpath\" \"string shader\" [\"shaders\"]\n" +
		"  Option \"searchpath\" \"string archive\" [\"scene\"]\n" +
		"  Option \"searchpath\" \"string display\" [\"" + lib + "/disp\"]\n" +
		"  Option \"statistics\" \"string filename\" [\"/var/log/orender-stats.txt\"]\n" +
		"  ReadArchive \"scene/set.rib\"\n" +
		"  Surface \"wood\" \"string texturename\" [\"textures/wood.tex\"] \"string note\" [\"" + lib + "/missing.tex\"]\n" +
		"  Procedural \"DynamicLoad\" [\"" + lib + "/gen.so\" \"x\"] [0 1 0 1 0 1]\n" +
		"FrameEnd\n"
	if got := readFile(t, filepath.Join(root, "scene/shot.0001.rib")); got != want {
		t.Fatalf("the scene RIB was rewritten wrongly:\n got:\n%s\nwant:\n%s", got, want)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/set.rib")), "ReadArchive \"scene/inner.rib\"\nSphere 1 -1 1 360\n"; got != want {
		t.Fatalf("the archive was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/inner.rib")), "Surface \"wood\" \"string texturename\" [\"textures/inner.tex\"]\n"; got != want {
		t.Fatalf("the archive of the archive was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	wantFiles := []string{"scene/inner.rib", "scene/set.rib", "scene/shot.0001.rib", "textures/inner.tex", "textures/wood.tex"}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
	if got := readFile(t, filepath.Join(root, "textures/wood.tex")); got != "wood bytes" {
		t.Fatalf("the texture was changed: %q", got)
	}
}

func TestAssetsKeepBareRelativeNamesAsWrittenAndCopyTheirFiles(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"scene/main.rib":  "ReadArchive \"rel.rib\"\nSurface \"wood\" \"string texturename\" [\"wood2.tex\"] \"string name\" [\"sphere\"]\n",
		"scene/rel.rib":   "# a relative archive\n",
		"scene/wood2.tex": "wood2",
	})
	root := newBundleRoot(t)
	a := newAssets(root, nil)
	if err := a.addRIB(filepath.Join(src, "scene/main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/shot.0001.rib")), readFile(t, filepath.Join(src, "scene/main.rib")); got != want {
		t.Fatalf("a RIB with nothing to rewrite was changed:\n got: %q\nwant: %q", got, want)
	}
	wantFiles := []string{"scene/rel.rib", "scene/shot.0001.rib", "textures/wood2.tex"}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
}

func TestAssetsGzipRIBsAreRewrittenAndWrittenBackCompressed(t *testing.T) {
	lib := t.TempDir()
	src := sourceTree(t, map[string]string{"tex/wood.tex": "w"})
	writeTree(t, src, map[string]string{})
	zipped := gzipped(t, "Surface \"wood\" \"string texturename\" [\""+src+"/tex/wood.tex\"]\n")
	untouched := gzipped(t, "Sphere 1 -1 1 360\n")
	if err := os.WriteFile(filepath.Join(lib, "a.rib.gz"), zipped, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "b.rib.gz"), untouched, 0o644); err != nil {
		t.Fatal(err)
	}
	main := "ReadArchive \"" + lib + "/a.rib.gz\"\nReadArchive \"" + lib + "/b.rib.gz\"\n"
	if err := os.WriteFile(filepath.Join(src, "main.rib"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	root := newBundleRoot(t)
	if err := newAssets(root, nil).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	a, err := os.ReadFile(filepath.Join(root, "scene/a.rib.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gunzipped(t, a), "Surface \"wood\" \"string texturename\" [\"textures/wood.tex\"]\n"; got != want {
		t.Fatalf("the gzip archive was rewritten wrongly: %q, want %q", got, want)
	}
	b, err := os.ReadFile(filepath.Join(root, "scene/b.rib.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, untouched) {
		t.Fatal("a gzip archive with nothing to rewrite was not copied byte for byte")
	}
}

func TestAssetsLeaveAbsolutePathsUnderASharedRootAsWritten(t *testing.T) {
	shared := t.TempDir()
	writeTree(t, shared, map[string]string{"set.rib": "# shared\n", "wood.tex": "w"})
	src := sourceTree(t, map[string]string{
		"main.rib": "ReadArchive \"" + shared + "/set.rib\"\nSurface \"s\" \"string t\" [\"" + shared + "/wood.tex\"]\n",
	})
	root := newBundleRoot(t)
	if err := newAssets(root, []string{shared}).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	if got, want := readFile(t, filepath.Join(root, "scene/shot.0001.rib")), readFile(t, filepath.Join(src, "main.rib")); got != want {
		t.Fatalf("a reference under a shared root was rewritten:\n got: %q\nwant: %q", got, want)
	}
	if got := treeFiles(t, root); !slices.Equal(got, []string{"scene/shot.0001.rib"}) {
		t.Fatalf("a file under a shared root was copied: %v", got)
	}
}

func TestAssetsRefuseTwoSourcesForOneBundlePath(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"a/wood.tex": "one",
		"b/wood.tex": "two",
	})
	scene := "Surface \"s\" \"string t\" [\"" + src + "/a/wood.tex\"]\nSurface \"s\" \"string t\" [\"" + src + "/b/wood.tex\"]\n"
	if err := os.WriteFile(filepath.Join(src, "main.rib"), []byte(scene), 0o644); err != nil {
		t.Fatal(err)
	}
	err := newAssets(newBundleRoot(t), nil).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib")
	if err == nil {
		t.Fatal("two files for textures/wood.tex were accepted")
	}
	for _, want := range []string{filepath.Join(src, "a/wood.tex"), filepath.Join(src, "b/wood.tex"), "textures/wood.tex"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %q: %v", want, err)
		}
	}
}

func TestAssetsAcceptTheSameSourceTwice(t *testing.T) {
	src := sourceTree(t, map[string]string{"a/wood.tex": "one"})
	tex := src + "/a/wood.tex"
	scene := "Surface \"s\" \"string t\" [\"" + tex + "\"]\nSurface \"s\" \"string t\" [\"" + tex + "\"]\nReadArchive \"set.rib\"\n"
	writeTree(t, src, map[string]string{"main.rib": scene, "set.rib": "Surface \"s\" \"string t\" [\"" + tex + "\"]\nReadArchive \"set.rib\"\n"})
	root := newBundleRoot(t)
	if err := newAssets(root, nil).addRIB(filepath.Join(src, "main.rib"), "scene/shot.0001.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := []string{"scene/set.rib", "scene/shot.0001.rib", "textures/wood.tex"}
	if got := treeFiles(t, root); !slices.Equal(got, want) {
		t.Fatalf("the bundle holds %v, want %v", got, want)
	}
}

func TestAssetsRefuseAnArchiveThatIsNotThere(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"main.rib": "ReadArchive \"/no/such/set.rib\"\n",
		"rel.rib":  "ReadArchive \"gone.rib\"\n",
	})
	for _, name := range []string{"main.rib", "rel.rib"} {
		err := newAssets(newBundleRoot(t), nil).addRIB(filepath.Join(src, name), "scene/shot.0001.rib")
		if err == nil {
			t.Errorf("%s: a missing archive was accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "ReadArchive") {
			t.Errorf("%s: the error does not name the file and the statement: %v", name, err)
		}
	}
}

func TestAssetsRefuseARelativeReferenceThatLeavesTheRIBDirectory(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"scene/main.rib": "Surface \"s\" \"string t\" [\"../tex/wood.tex\"]\n",
		"tex/wood.tex":   "w",
	})
	err := newAssets(newBundleRoot(t), nil).addRIB(filepath.Join(src, "scene/main.rib"), "scene/shot.0001.rib")
	if err == nil || !strings.Contains(err.Error(), "../tex/wood.tex") {
		t.Fatalf("error = %v, want one that names ../tex/wood.tex", err)
	}
}

func TestAssetsAddFileCopiesBytesAndRefusesAnotherSource(t *testing.T) {
	src := sourceTree(t, map[string]string{"a.tex": "aaa", "b.tex": "bbb"})
	root := newBundleRoot(t)
	a := newAssets(root, nil)
	if err := a.addFile(filepath.Join(src, "a.tex"), "textures/x.tex"); err != nil {
		t.Fatalf("addFile: %v", err)
	}
	if err := a.addFile(filepath.Join(src, "a.tex"), "textures/x.tex"); err != nil {
		t.Fatalf("the same source twice: %v", err)
	}
	if got := readFile(t, filepath.Join(root, "textures/x.tex")); got != "aaa" {
		t.Fatalf("content = %q", got)
	}
	if err := a.addFile(filepath.Join(src, "b.tex"), "textures/x.tex"); err == nil {
		t.Fatal("a second source for textures/x.tex was accepted")
	}
}
