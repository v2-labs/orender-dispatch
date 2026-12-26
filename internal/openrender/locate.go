package openrender

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Layout says how an openRender installation is laid out on disk.
type Layout string

// The layouts of an installation (research R2).
const (
	LayoutUnknown       Layout = "unknown"
	LayoutSelfContained Layout = "self-contained"
	LayoutFHS           Layout = "fhs"
)

// SearchKind names one of the search paths the launcher writes.
type SearchKind string

// The six search-path kinds of the generated .orenderrc.
const (
	SearchShader     SearchKind = "shader"
	SearchTexture    SearchKind = "texture"
	SearchArchive    SearchKind = "archive"
	SearchDisplay    SearchKind = "display"
	SearchProcedural SearchKind = "procedural"
	SearchGeometry   SearchKind = "geometry"
)

// Install describes a located openRender installation. Version is left empty by Locate: the
// caller fills it from ProbeVersion.
type Install struct {
	Home       string
	Layout     Layout
	Orender    string
	Oshader    string
	Otexmake   string
	SearchDirs map[SearchKind][]string
	Version    string
}

// Getenv reads an environment variable.
type Getenv func(key string) string

// LookPath finds an executable in the directories of pathEnv. It has the signature of
// procexec.LookPath, so the command line passes that function as it is.
type LookPath func(file, pathEnv string) (string, error)

// StatFS describes a file. It is the one file system operation Locate needs.
type StatFS interface {
	Stat(name string) (fs.FileInfo, error)
}

// ErrNotFound reports that no openRender could be found in any of the three places searched.
var ErrNotFound = errors.New("openrender: orender not found")

// ErrIncomplete reports an installation whose directories cannot be determined: no home or
// layout, or a missing shaders, displays or geometry directory.
var ErrIncomplete = errors.New("openrender: incomplete installation")

// homeOption is the value of the home option that means "not given".
const homeOption = "auto"

// Locate finds an openRender installation. A home option that is given (neither "auto" nor
// empty) is the only place searched, so that a wrong one never selects another installation.
// Otherwise Locate tries the ORENDERHOME environment variable, passed over when it holds no
// executable orender, and then orender on PATH. It returns ErrNotFound when it finds none, and ErrIncomplete, with the installation found so far, when the one it found lacks
// a home or one of the shaders, displays and geometry directories.
func Locate(option string, env Getenv, look LookPath, stat StatFS) (Install, error) {
	if option != "" && option != homeOption {
		install, ok, err := fromHome(option, stat)
		if !ok {
			return Install{}, fmt.Errorf("%w: --openrender-home %q holds no executable orender", ErrNotFound, option)
		}
		return install, err
	}
	tried := []string{"--openrender-home (not given)"}
	if home := env("ORENDERHOME"); home != "" {
		if install, ok, err := fromHome(home, stat); ok {
			return install, err
		}
		tried = append(tried, fmt.Sprintf("ORENDERHOME %q (no executable orender there)", home))
	} else {
		tried = append(tried, "ORENDERHOME (not set)")
	}
	pathEnv := env("PATH")
	if orender, err := look("orender", pathEnv); err == nil {
		return fromPath(orender, stat)
	}
	tried = append(tried, "PATH (no orender on it)")
	return Install{}, fmt.Errorf("%w: searched %s", ErrNotFound, strings.Join(tried, ", "))
}

// layoutOf reads the layout from the home: FHS homes end in share/openRender.
func layoutOf(home string) Layout {
	if filepath.Base(home) == "openRender" && filepath.Base(filepath.Dir(home)) == "share" {
		return LayoutFHS
	}
	return LayoutSelfContained
}

func orenderIn(home string, layout Layout) string {
	if layout == LayoutFHS {
		return filepath.Join(filepath.Dir(filepath.Dir(home)), "bin", "orender")
	}
	return filepath.Join(home, "bin", "orender")
}

// fromHome builds the installation of a home. ok is false when the home holds no executable
// orender.
func fromHome(home string, stat StatFS) (install Install, ok bool, err error) {
	layout := layoutOf(home)
	orender := orenderIn(home, layout)
	if !isExecutable(stat, orender) {
		return Install{}, false, nil
	}
	install, err = describe(home, layout, orender, stat)
	return install, true, err
}

// fromPath builds the installation of an orender found on PATH. The home is the directory
// above bin when it holds shaders (self-contained), else share/openRender (FHS).
func fromPath(orender string, stat StatFS) (Install, error) {
	prefix := filepath.Dir(filepath.Dir(orender))
	for _, home := range []string{prefix, filepath.Join(prefix, "share", "openRender")} {
		if isDir(stat, filepath.Join(home, "shaders")) {
			return describe(home, layoutOf(home), orender, stat)
		}
	}
	install := Install{Orender: orender, Layout: LayoutUnknown}
	return install, fmt.Errorf("%w: no home found for %s: neither %s nor %s exists",
		ErrIncomplete, orender, filepath.Join(prefix, "shaders"), filepath.Join(prefix, "share", "openRender", "shaders"))
}

func describe(home string, layout Layout, orender string, stat StatFS) (Install, error) {
	binDir := filepath.Dir(orender)
	install := Install{
		Home:       home,
		Layout:     layout,
		Orender:    orender,
		Oshader:    filepath.Join(binDir, "oshader"),
		Otexmake:   filepath.Join(binDir, "otexmake"),
		SearchDirs: searchDirs(home, layout, stat),
	}
	var missing []string
	for _, kind := range []SearchKind{SearchShader, SearchDisplay, SearchGeometry} {
		if dir := install.SearchDirs[kind][0]; !isDir(stat, dir) {
			missing = append(missing, dir)
		}
	}
	if len(missing) > 0 {
		return install, fmt.Errorf("%w: the %s installation at %s lacks %s", ErrIncomplete, layout, home, strings.Join(missing, ", "))
	}
	return install, nil
}

func searchDirs(home string, layout Layout, stat StatFS) map[SearchKind][]string {
	libDir := home
	if layout == LayoutFHS {
		libDir = fhsLibDir(filepath.Dir(filepath.Dir(home)), stat)
	}
	return map[SearchKind][]string{
		SearchShader:     {filepath.Join(home, "shaders")},
		SearchTexture:    {filepath.Join(home, "textures")},
		SearchArchive:    {filepath.Join(home, "ribs")},
		SearchDisplay:    {filepath.Join(libDir, "displays")},
		SearchProcedural: {filepath.Join(libDir, "procedurals")},
		SearchGeometry:   {filepath.Join(home, "geometry")},
	}
}

// fhsLibDir is <prefix>/lib/openRender, or the lib64 one when only that holds the displays.
func fhsLibDir(prefix string, stat StatFS) string {
	lib := filepath.Join(prefix, "lib", "openRender")
	lib64 := filepath.Join(prefix, "lib64", "openRender")
	if !isDir(stat, filepath.Join(lib, "displays")) && isDir(stat, filepath.Join(lib64, "displays")) {
		return lib64
	}
	return lib
}

func isDir(stat StatFS, name string) bool {
	info, err := stat.Stat(name)
	return err == nil && info.IsDir()
}

func isExecutable(stat StatFS, name string) bool {
	info, err := stat.Stat(name)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}
