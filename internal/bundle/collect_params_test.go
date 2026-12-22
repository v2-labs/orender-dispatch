package bundle

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAssetsRewriteTwoStatementsOfOneLine(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"a.tex":    "a",
		"b.tex":    "b",
		"main.rib": "Surface \"p\" \"string t\" [\"" + src + "/a.tex\"] Surface \"q\" \"string t\" [\"" + src + "/b.tex\"]\n",
	})
	root := newBundleRoot(t)
	if err := newAssets(root, nil).addRIB(filepath.Join(src, "main.rib"), "scene/main.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := "Surface \"p\" \"string t\" [\"textures/a.tex\"] Surface \"q\" \"string t\" [\"textures/b.tex\"]\n"
	if got := readFile(t, filepath.Join(root, "scene/main.rib")); got != want {
		t.Fatalf("the RIB was rewritten wrongly:\n got: %q\nwant: %q", got, want)
	}
	if got, want := treeFiles(t, root), []string{"scene/main.rib", "textures/a.tex", "textures/b.tex"}; !slices.Equal(got, want) {
		t.Fatalf("the bundle holds %v, want %v", got, want)
	}
}

func TestAssetsRewriteTheClassicFormsOfAStringParameter(t *testing.T) {
	src := t.TempDir()
	files := map[string]string{}
	for _, name := range []string{"a.tex", "b.tex", "c.tex", "d.tex", "e.tex", "f.tex", "g.tex", "h.tex", "i.tex", "j.rib"} {
		files[name] = name
	}
	files["main.rib"] = strings.NewReplacer("@", src).Replace(`Option "searchpath" "shader" ["@/sh:&"]
Option "searchpath" "texture" "@/tex"
Option "searchpath" "uniform string archive" ["@/ar"]
Declare "t" "string"
Declare "u" "uniform string"
Surface "p" "t" ["@/a.tex"]
Surface "p" "u" "@/b.tex"
Surface "p" "mapname" ["@/c.tex"]
Surface "p" "other" "@/d.tex"
Surface "@/e.tex"
Display "@/f.tex" "file" "rgba"
LightSource "@/g.tex" "@/h.tex"
Option "@/i.tex" "string x" ["y"]
Procedural "DynamicLoad" ["@/j.rib" ""] [0 1 0 1 0 1]
`)
	writeTree(t, src, files)
	root := newBundleRoot(t)
	if err := newAssets(root, nil).addRIB(filepath.Join(src, "main.rib"), "scene/main.rib"); err != nil {
		t.Fatalf("addRIB: %v", err)
	}
	want := strings.NewReplacer("@", src).Replace(`Option "searchpath" "shader" ["shaders:&"]
Option "searchpath" "texture" "textures"
Option "searchpath" "uniform string archive" ["scene"]
Declare "t" "string"
Declare "u" "uniform string"
Surface "p" "t" ["textures/a.tex"]
Surface "p" "u" "textures/b.tex"
Surface "p" "mapname" ["textures/c.tex"]
Surface "p" "other" "@/d.tex"
Surface "@/e.tex"
Display "@/f.tex" "file" "rgba"
LightSource "@/g.tex" "@/h.tex"
Option "@/i.tex" "string x" ["y"]
Procedural "DynamicLoad" ["@/j.rib" ""] [0 1 0 1 0 1]
`)
	if got := readFile(t, filepath.Join(root, "scene/main.rib")); got != want {
		t.Fatalf("the RIB was rewritten wrongly:\n got:\n%s\nwant:\n%s", got, want)
	}
	if got, want := treeFiles(t, root), []string{"scene/main.rib", "textures/a.tex", "textures/b.tex", "textures/c.tex"}; !slices.Equal(got, want) {
		t.Fatalf("the bundle holds %v, want %v", got, want)
	}
}

func TestAssetsReportAFailureOnceWithItsFileAndLine(t *testing.T) {
	src := sourceTree(t, map[string]string{
		"outer.rib": "ReadArchive \"sub.rib\"\n",
		"sub.rib":   "Sphere 1 -1 1 360\nReadArchive \"missing.rib\"\n",
	})
	err := newAssets(newBundleRoot(t), nil).addRIB(filepath.Join(src, "outer.rib"), "scene/shot.0001.rib")
	if err == nil {
		t.Fatal("a missing nested archive was accepted")
	}
	msg := err.Error()
	if n := strings.Count(msg, "sub.rib:2"); n != 1 {
		t.Errorf("the message names sub.rib:2 %d times, want once: %s", n, msg)
	}
	if n := strings.Count(msg, "sub.rib"); n != 1 {
		t.Errorf("the message names sub.rib %d times, want once: %s", n, msg)
	}
	if strings.Contains(msg, "outer.rib") {
		t.Errorf("the message names the including file again: %s", msg)
	}
	if n := strings.Count(msg, "bundle:"); n > 1 {
		t.Errorf("the message repeats the bundle: prefix %d times: %s", n, msg)
	}
}
