package openrender

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeInfo struct {
	name string
	dir  bool
	exec bool
}

func (f fakeInfo) Name() string { return f.name }
func (f fakeInfo) Size() int64  { return 0 }
func (f fakeInfo) Mode() fs.FileMode {
	switch {
	case f.dir:
		return fs.ModeDir | 0o755
	case f.exec:
		return 0o755
	default:
		return 0o644
	}
}
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }

// fakeFS is a set of directories and executable files.
type fakeFS map[string]fakeInfo

func newFakeFS(dirs []string, executables []string) fakeFS {
	files := fakeFS{}
	for _, dir := range dirs {
		files[dir] = fakeInfo{name: dir, dir: true}
	}
	for _, exe := range executables {
		files[exe] = fakeInfo{name: exe, exec: true}
	}
	return files
}

func (f fakeFS) Stat(name string) (fs.FileInfo, error) {
	info, ok := f[name]
	if !ok {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	return info, nil
}

// fakeLook records the PATH it was given and answers one fixed path.
type fakeLook struct {
	answer  string
	gotFile string
	gotPath string
	called  bool
}

func (l *fakeLook) look(file, pathEnv string) (string, error) {
	l.called, l.gotFile, l.gotPath = true, file, pathEnv
	if l.answer == "" {
		return "", errors.New("not on PATH")
	}
	return l.answer, nil
}

func fakeEnv(values map[string]string) Getenv {
	return func(key string) string { return values[key] }
}

func selfContainedTree(home string) ([]string, []string) {
	return []string{home, home + "/shaders", home + "/displays", home + "/geometry"}, []string{home + "/bin/orender"}
}

func wantSearchDirs(shaders, textures, ribs, displays, procedurals, geometry string) map[SearchKind][]string {
	return map[SearchKind][]string{
		SearchShader:     {shaders},
		SearchTexture:    {textures},
		SearchArchive:    {ribs},
		SearchDisplay:    {displays},
		SearchProcedural: {procedurals},
		SearchGeometry:   {geometry},
	}
}

func TestLocateSelfContainedFromOption(t *testing.T) {
	dirs, exes := selfContainedTree("/opt/or")
	look := &fakeLook{}
	got, err := Locate("/opt/or", fakeEnv(nil), look.look, newFakeFS(dirs, exes))
	if err != nil {
		t.Fatalf("Locate error: %v", err)
	}
	if got.Home != "/opt/or" || got.Layout != LayoutSelfContained {
		t.Fatalf("home %q layout %q", got.Home, got.Layout)
	}
	if got.Orender != "/opt/or/bin/orender" || got.Oshader != "/opt/or/bin/oshader" || got.Otexmake != "/opt/or/bin/otexmake" {
		t.Fatalf("tools %q %q %q", got.Orender, got.Oshader, got.Otexmake)
	}
	want := wantSearchDirs("/opt/or/shaders", "/opt/or/textures", "/opt/or/ribs", "/opt/or/displays", "/opt/or/procedurals", "/opt/or/geometry")
	if !reflect.DeepEqual(got.SearchDirs, want) {
		t.Fatalf("SearchDirs = %v, want %v", got.SearchDirs, want)
	}
	if look.called {
		t.Fatal("PATH must not be searched when the option names a working install")
	}
}

func TestLocateLookupOrder(t *testing.T) {
	optionDirs, optionExes := selfContainedTree("/opt/option")
	envDirs, envExes := selfContainedTree("/opt/env")
	pathDirs, pathExes := selfContainedTree("/opt/path")
	files := newFakeFS(append(append(optionDirs, envDirs...), pathDirs...), append(append(optionExes, envExes...), pathExes...))
	tests := []struct {
		name     string
		option   string
		env      map[string]string
		pathHit  string
		wantHome string
		wantPath bool
	}{
		{"option wins", "/opt/option", map[string]string{"ORENDERHOME": "/opt/env"}, "/opt/path/bin/orender", "/opt/option", false},
		{"auto means not given", "auto", map[string]string{"ORENDERHOME": "/opt/env"}, "/opt/path/bin/orender", "/opt/env", false},
		{"empty means not given", "", map[string]string{"ORENDERHOME": "/opt/env"}, "/opt/path/bin/orender", "/opt/env", false},
		{"ORENDERHOME before PATH", "", map[string]string{"ORENDERHOME": "/opt/env", "PATH": "/x"}, "/opt/path/bin/orender", "/opt/env", false},
		{"PATH last", "", map[string]string{"PATH": "/bin:/usr/bin"}, "/opt/path/bin/orender", "/opt/path", true},
		{"an ORENDERHOME with no orender falls through to PATH", "", map[string]string{"ORENDERHOME": "/opt/missing", "PATH": "/p"}, "/opt/path/bin/orender", "/opt/path", true},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			look := &fakeLook{answer: tc.pathHit}
			got, err := Locate(tc.option, fakeEnv(tc.env), look.look, files)
			if err != nil {
				t.Fatalf("Locate error: %v", err)
			}
			if got.Home != tc.wantHome {
				t.Fatalf("home = %q, want %q", got.Home, tc.wantHome)
			}
			if tc.wantPath {
				if !look.called || look.gotFile != "orender" || look.gotPath != tc.env["PATH"] {
					t.Fatalf("LookPath called=%v with (%q, %q), want (orender, %q)", look.called, look.gotFile, look.gotPath, tc.env["PATH"])
				}
			}
		})
	}
}

func TestLocateFHS(t *testing.T) {
	tests := []struct {
		name       string
		libdir     string
		absentLib  string
		wantLibdir string
	}{
		{"lib", "/usr/lib/openRender", "", "/usr/lib/openRender"},
		{"lib64 when lib has no displays", "/usr/lib64/openRender", "/usr/lib/openRender", "/usr/lib64/openRender"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := "/usr/share/openRender"
			files := newFakeFS(
				[]string{home, home + "/shaders", home + "/geometry", tc.libdir + "/displays"},
				[]string{"/usr/bin/orender"},
			)
			got, err := Locate(home, fakeEnv(nil), (&fakeLook{}).look, files)
			if err != nil {
				t.Fatalf("Locate error: %v", err)
			}
			if got.Layout != LayoutFHS || got.Home != home {
				t.Fatalf("layout %q home %q", got.Layout, got.Home)
			}
			if got.Orender != "/usr/bin/orender" || got.Oshader != "/usr/bin/oshader" || got.Otexmake != "/usr/bin/otexmake" {
				t.Fatalf("tools %q %q %q", got.Orender, got.Oshader, got.Otexmake)
			}
			want := wantSearchDirs(home+"/shaders", home+"/textures", home+"/ribs", tc.wantLibdir+"/displays", tc.wantLibdir+"/procedurals", home+"/geometry")
			if !reflect.DeepEqual(got.SearchDirs, want) {
				t.Fatalf("SearchDirs = %v, want %v", got.SearchDirs, want)
			}
		})
	}
}

func TestLocateHomeFromPATHHit(t *testing.T) {
	t.Run("self-contained", func(t *testing.T) {
		dirs, exes := selfContainedTree("/opt/or")
		look := &fakeLook{answer: "/opt/or/bin/orender"}
		got, err := Locate("", fakeEnv(map[string]string{"PATH": "/opt/or/bin"}), look.look, newFakeFS(dirs, exes))
		if err != nil || got.Home != "/opt/or" || got.Layout != LayoutSelfContained {
			t.Fatalf("home %q layout %q err %v", got.Home, got.Layout, err)
		}
	})
	t.Run("fhs", func(t *testing.T) {
		files := newFakeFS(
			[]string{"/usr/share/openRender", "/usr/share/openRender/shaders", "/usr/share/openRender/geometry", "/usr/lib/openRender/displays"},
			[]string{"/usr/bin/orender"},
		)
		look := &fakeLook{answer: "/usr/bin/orender"}
		got, err := Locate("", fakeEnv(map[string]string{"PATH": "/usr/bin"}), look.look, files)
		if err != nil || got.Home != "/usr/share/openRender" || got.Layout != LayoutFHS {
			t.Fatalf("home %q layout %q err %v", got.Home, got.Layout, err)
		}
	})
}

func TestLocateNotFound(t *testing.T) {
	got, err := Locate("", fakeEnv(map[string]string{"PATH": "/nowhere"}), (&fakeLook{}).look, newFakeFS(nil, nil))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if errors.Is(err, ErrIncomplete) {
		t.Fatal("not found must not read as incomplete")
	}
	for _, place := range []string{"--openrender-home", "ORENDERHOME", "PATH"} {
		if !strings.Contains(err.Error(), place) {
			t.Errorf("error %q does not name %q", err, place)
		}
	}
	if got.Home != "" || got.Orender != "" {
		t.Fatalf("a failed lookup returned %+v", got)
	}
}

func TestLocateGivenOptionMustHoldOrender(t *testing.T) {
	envDirs, envExes := selfContainedTree("/opt/env")
	look := &fakeLook{answer: "/opt/env/bin/orender"}
	env := fakeEnv(map[string]string{"ORENDERHOME": "/opt/env", "PATH": "/opt/env/bin"})
	got, err := Locate("/opt/missing", env, look.look, newFakeFS(envDirs, envExes))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Locate = home %q, error %v, want ErrNotFound", got.Home, err)
	}
	for _, part := range []string{"--openrender-home", "/opt/missing"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not name %q", err, part)
		}
	}
	if got.Home != "" || got.Orender != "" {
		t.Errorf("a failed lookup returned %+v", got)
	}
	if look.called {
		t.Error("PATH was searched although the option was given")
	}
}

func TestLocateIncomplete(t *testing.T) {
	t.Run("missing install directories are named", func(t *testing.T) {
		files := newFakeFS([]string{"/opt/or", "/opt/or/shaders"}, []string{"/opt/or/bin/orender"})
		_, err := Locate("/opt/or", fakeEnv(nil), (&fakeLook{}).look, files)
		if !errors.Is(err, ErrIncomplete) || errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrIncomplete only", err)
		}
		for _, missing := range []string{"/opt/or/displays", "/opt/or/geometry"} {
			if !strings.Contains(err.Error(), missing) {
				t.Errorf("error %q does not name %q", err, missing)
			}
		}
		if strings.Contains(err.Error(), "/opt/or/shaders") {
			t.Errorf("error %q names a directory that exists", err)
		}
	})
	t.Run("a PATH hit with no derivable home", func(t *testing.T) {
		files := newFakeFS([]string{"/somewhere"}, []string{"/somewhere/bin/orender"})
		look := &fakeLook{answer: "/somewhere/bin/orender"}
		_, err := Locate("", fakeEnv(map[string]string{"PATH": "/somewhere/bin"}), look.look, files)
		if !errors.Is(err, ErrIncomplete) {
			t.Fatalf("error = %v, want ErrIncomplete", err)
		}
		if !strings.Contains(err.Error(), "home") {
			t.Errorf("error %q does not say that no home was found", err)
		}
	})
}
