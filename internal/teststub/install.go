package teststub

import (
	"os"
	"path/filepath"
	"testing"
)

// Layout is the layout of an installation FakeInstall builds.
type Layout string

// The layouts of research R2.
const (
	SelfContained Layout = "self-contained"
	FHS           Layout = "fhs"
)

// FakeInstall builds in t.TempDir() a minimal openRender installation and returns its home.
//
// The self-contained layout is <home>/bin/orender with shaders, displays and geometry beside bin.
// The FHS layout has the home <prefix>/share/openRender holding shaders and geometry, displays
// under <prefix>/lib/openRender, and orender in <prefix>/bin. In both, orender, oshader and
// otexmake are symlinks to the test binary, so a launcher that starts one runs the stub.
func FakeInstall(t *testing.T, layout Layout) (home string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("teststub: cannot find the test binary: %v", err)
	}
	var binDir string
	var dirs []string
	switch layout {
	case SelfContained:
		home = filepath.Join(t.TempDir(), "openRender")
		binDir = filepath.Join(home, "bin")
		dirs = []string{home + "/shaders", home + "/displays", home + "/geometry"}
	case FHS:
		prefix := t.TempDir()
		home = filepath.Join(prefix, "share", "openRender")
		binDir = filepath.Join(prefix, "bin")
		dirs = []string{home + "/shaders", home + "/geometry", prefix + "/lib/openRender/displays"}
	default:
		t.Fatalf("teststub: unknown layout %q", layout)
	}
	for _, dir := range append(dirs, binDir) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("teststub: %v", err)
		}
	}
	for _, tool := range []string{"orender", "oshader", "otexmake"} {
		if err := os.Symlink(self, filepath.Join(binDir, tool)); err != nil {
			t.Fatalf("teststub: %v", err)
		}
	}
	return home
}
