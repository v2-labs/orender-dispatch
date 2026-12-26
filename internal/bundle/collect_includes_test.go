package bundle

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func includesFixture(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "shader-includes"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAddShaderFollowsIncludesAndKeepsTheirPaths(t *testing.T) {
	fixture := includesFixture(t)
	root := newBundleRoot(t)
	a := newAssets(root, nil)
	includes, err := a.addShader(filepath.Join(fixture, "main.sl"), []string{filepath.Join(fixture, "inc"), filepath.Join(fixture, "inc2")})
	if err != nil {
		t.Fatalf("addShader: %v", err)
	}
	want := []string{"shaders/base.slh", "shaders/common.slh", "shaders/sub/util.slh"}
	if !slices.Equal(includes, want) {
		t.Fatalf("includes = %v, want %v", includes, want)
	}
	wantFiles := []string{"shaders/base.slh", "shaders/common.slh", "shaders/main.sl", "shaders/sub/util.slh"}
	if got := treeFiles(t, root); !slices.Equal(got, wantFiles) {
		t.Fatalf("the bundle holds %v, want %v", got, wantFiles)
	}
	// The header beside the shader beats the decoy beside the include directory.
	if got, want := readFile(t, filepath.Join(root, "shaders/common.slh")), readFile(t, filepath.Join(fixture, "common.slh")); got != want {
		t.Errorf("common.slh is %q, want the one beside main.sl: %q", got, want)
	}
	// The first include directory given wins.
	if got, want := readFile(t, filepath.Join(root, "shaders/sub/util.slh")), readFile(t, filepath.Join(fixture, "inc/sub/util.slh")); got != want {
		t.Errorf("sub/util.slh is %q, want the one of the first directory: %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(root, "shaders/main.sl")), readFile(t, filepath.Join(fixture, "main.sl")); got != want {
		t.Errorf("the shader source was changed: %q", got)
	}
}

func TestAddShaderTakesTheIncludeDirectoriesInTheOrderGiven(t *testing.T) {
	fixture := includesFixture(t)
	root := newBundleRoot(t)
	_, err := newAssets(root, nil).addShader(filepath.Join(fixture, "main.sl"), []string{filepath.Join(fixture, "inc2"), filepath.Join(fixture, "inc")})
	if err != nil {
		t.Fatalf("addShader: %v", err)
	}
	if got, want := readFile(t, filepath.Join(root, "shaders/sub/util.slh")), readFile(t, filepath.Join(fixture, "inc2/sub/util.slh")); got != want {
		t.Fatalf("sub/util.slh is %q, want the one of inc2: %q", got, want)
	}
}

func TestAddShaderIgnoresTheShadersIncludeEnvironmentVariable(t *testing.T) {
	fixture := includesFixture(t)
	t.Setenv("SHADERS_INCLUDE", filepath.Join(fixture, "inc"))
	_, err := newAssets(newBundleRoot(t), nil).addShader(filepath.Join(fixture, "main.sl"), nil)
	if err == nil {
		t.Fatal("a header that only SHADERS_INCLUDE names was found")
	}
	if !strings.Contains(err.Error(), "sub/util.slh") {
		t.Fatalf("the error does not name the header: %v", err)
	}
}

func TestAddShaderRefusesAHeaderNoDirectoryHolds(t *testing.T) {
	fixture := includesFixture(t)
	inc := filepath.Join(fixture, "inc")
	_, err := newAssets(newBundleRoot(t), nil).addShader(filepath.Join(fixture, "missing.sl"), []string{inc})
	if err == nil {
		t.Fatal("a missing header was accepted")
	}
	for _, want := range []string{"missing.sl", ":2", "nowhere.slh", fixture, inc} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %q: %v", want, err)
		}
	}
}

func TestAddShaderRefusesTwoHeadersForOneBundlePath(t *testing.T) {
	fixture := includesFixture(t)
	a := newAssets(newBundleRoot(t), nil)
	if _, err := a.addShader(filepath.Join(fixture, "clash_a.sl"), nil); err != nil {
		t.Fatalf("the first shader: %v", err)
	}
	_, err := a.addShader(filepath.Join(fixture, "other/clash_b.sl"), nil)
	if err == nil {
		t.Fatal("two different x.slh for shaders/x.slh were accepted")
	}
	for _, want := range []string{filepath.Join(fixture, "x.slh"), filepath.Join(fixture, "other/x.slh"), "shaders/x.slh"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %q: %v", want, err)
		}
	}
}

func TestScanIncludesReadsBothFormsAndNothingElse(t *testing.T) {
	text := "#include \"a.slh\"\n  #  include <b/c.slh>\n// #include \"commented.slh\"\n#define X \"d.slh\"\n#include\"e.slh\"\nfoo(); /* #include \"f.slh\" */\n"
	got := scanIncludes([]byte(text))
	want := []includeLine{{Name: "a.slh", Line: 1}, {Name: "b/c.slh", Line: 2}, {Name: "e.slh", Line: 5}}
	if !slices.Equal(got, want) {
		t.Fatalf("scanIncludes = %+v, want %+v", got, want)
	}
}
