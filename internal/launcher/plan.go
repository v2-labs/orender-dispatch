package launcher

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/framerange"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// removedVariables are the variables the launcher takes out of the environment of the tools it
// starts (contracts/launcher.md): the search-path variables an unaware worker may set, which a
// scene's own %VAR% elements would expand, and the include directories of oshader. ORENDERHOME is
// taken out too and set again to the attempt's private directory.
var removedVariables = []string{
	"SHADERS", "TEXTURES", "RIBS", "DISPLAYS", "PROCEDURALS", "MODULES", "GEOMETRIES",
	"SHADERS_INCLUDE", "PPINC", "ORENDERHOME",
}

// Command is one tool run of a Plan: an argument vector and the files it must leave behind.
type Command struct {
	Argv            []string
	ExpectedOutputs []string
	// Subject says what the command is for, in the launcher's messages: "frame 4", or the
	// source or input of a pre-step entry.
	Subject string
}

// Plan is what a launch will do, worked out without doing any of it (contracts/launcher.md,
// step 5): the working directory, the commands in order, the environment, and the text of the
// generated .orenderrc.
type Plan struct {
	// Dir is the working directory of every command: the bundle root.
	Dir string
	// Commands are run one after another; the mode render has one.
	Commands []Command
	// Env is the launcher's environment without the variables the launcher removes and without
	// any ORENDERHOME. The attempt adds the ORENDERHOME of its private directory.
	Env []string
	// RemovedEnv names the variables that were in the launcher's environment and are not in Env.
	RemovedEnv []string
	// RCLines are the lines of the generated .orenderrc.
	RCLines []string
}

// NewPlan builds the plan of a request from the manifest, the install and the launcher's
// environment (NAME=value strings). stat tells whether the install's directories exist. It
// returns an error that wraps openrender.ErrIncomplete, and no Plan, when the install cannot be
// described (P-27), and a *ConfigError for an install path that cannot be written as a
// search-path element.
func NewPlan(req Request, m bundle.Manifest, install openrender.Install, environ []string, stat openrender.StatFS) (Plan, error) {
	if err := checkInstall(install, stat); err != nil {
		return Plan{}, err
	}
	rc, err := rcLines(install)
	if err != nil {
		return Plan{}, err
	}
	var commands []Command
	if req.Mode == ModeRender {
		commands, err = renderCommands(req, m, install)
	} else {
		commands, err = prestepCommands(req, m, install)
	}
	if err != nil {
		return Plan{}, err
	}
	env, removed := scrub(environ)
	return Plan{Dir: req.BundleRoot, Commands: commands, Env: env, RemovedEnv: removed, RCLines: rc}, nil
}

// checkInstall refuses an install whose directories cannot be determined (P-27): no home or
// layout, no orender, or a missing shaders, displays or geometry directory. The error wraps
// openrender.ErrIncomplete and names each missing piece.
func checkInstall(install openrender.Install, stat openrender.StatFS) error {
	var missing []string
	if install.Home == "" {
		missing = append(missing, "the install's home")
	}
	if install.Layout != openrender.LayoutSelfContained && install.Layout != openrender.LayoutFHS {
		missing = append(missing, "the install's layout")
	}
	if install.Orender == "" {
		missing = append(missing, "orender")
	}
	for _, kind := range searchKinds {
		if len(install.SearchDirs[kind]) == 0 {
			missing = append(missing, "the "+string(kind)+" directory")
		}
	}
	if len(missing) == 0 {
		for _, kind := range []openrender.SearchKind{openrender.SearchShader, openrender.SearchDisplay, openrender.SearchGeometry} {
			dir := install.SearchDirs[kind][0]
			if info, err := stat.Stat(dir); err != nil || !info.IsDir() {
				missing = append(missing, "the directory "+dir)
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: cannot determine the install directories, missing %s", openrender.ErrIncomplete, strings.Join(missing, ", "))
	}
	return nil
}

// searchKinds are the six search paths of the generated .orenderrc, in the order of its lines.
var searchKinds = []openrender.SearchKind{
	openrender.SearchShader, openrender.SearchTexture, openrender.SearchArchive,
	openrender.SearchDisplay, openrender.SearchProcedural, openrender.SearchGeometry,
}

// rcLines is the text of the generated .orenderrc: exactly six Option "searchpath" lines, with the
// bundle's directories first and the install's last, and no element that would add the compiled-in
// default (&, @, . or %VAR%). No line is omitted, whether the install's directory exists or not.
func rcLines(install openrender.Install) ([]string, error) {
	dir := func(kind openrender.SearchKind) (string, error) {
		path := install.SearchDirs[kind][0]
		if i := strings.IndexFunc(path, unsafeInPath); i >= 0 {
			return "", &ConfigError{Message: fmt.Sprintf("the install's %s directory %q holds the character %q, which a search-path element cannot hold", kind, path, path[i:i+1])}
		}
		return path, nil
	}
	values := map[openrender.SearchKind]string{}
	for _, kind := range searchKinds {
		path, err := dir(kind)
		if err != nil {
			return nil, err
		}
		values[kind] = path
	}
	elements := map[openrender.SearchKind]string{
		openrender.SearchShader:     "generated/shaders:shaders:" + values[openrender.SearchShader],
		openrender.SearchTexture:    "generated/textures:textures:" + values[openrender.SearchTexture],
		openrender.SearchArchive:    "scene:" + values[openrender.SearchArchive],
		openrender.SearchDisplay:    values[openrender.SearchDisplay],
		openrender.SearchProcedural: values[openrender.SearchProcedural],
		openrender.SearchGeometry:   values[openrender.SearchGeometry],
	}
	lines := make([]string, 0, len(searchKinds))
	for _, kind := range searchKinds {
		lines = append(lines, fmt.Sprintf("Option \"searchpath\" %q [%q]", string(kind), elements[kind]))
	}
	return lines, nil
}

// unsafeInPath reports a character that cannot be written inside a search-path element: the
// element separator, the string's quote and escape, and the control characters.
func unsafeInPath(r rune) bool { return r == ':' || r == '"' || r == '\\' || r < 0x20 || r == 0x7f }

// scrub returns the environment without the removed variables, and the names that were removed.
func scrub(environ []string) (env, removed []string) {
	env = make([]string, 0, len(environ))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if slicesContains(removedVariables, name) {
			removed = append(removed, name)
			continue
		}
		env = append(env, entry)
	}
	return env, removed
}

func slicesContains(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

// renderCommands is the one orender run of a frame. It never passes -P, -s or any other option
// (FR-015, FR-016).
func renderCommands(req Request, m bundle.Manifest, install openrender.Install) ([]Command, error) {
	argv := []string{install.Orender, "-t:" + strconv.Itoa(req.Threads)}
	if m.Scene.Layout == bundle.LayoutSequence {
		frame, err := framerange.ToOrender(strconv.Itoa(req.Frame))
		if err != nil {
			return nil, &ConfigError{Message: fmt.Sprintf("--frame %d: %v", req.Frame, err), Err: err}
		}
		argv = append(argv, "-f", frame)
	}
	argv = append(argv, m.FrameScene(req.Frame))
	return []Command{{Argv: argv, ExpectedOutputs: m.FrameOutputs(req.Frame), Subject: fmt.Sprintf("frame %d", req.Frame)}}, nil
}
