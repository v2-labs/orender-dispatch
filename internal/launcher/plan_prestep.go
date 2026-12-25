package launcher

import (
	"fmt"
	"path"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// textureModeFlag is the flag of otexmake for a manifest texture mode (research R13:
// `otexmake [-shadow|-envlatl|-envcube] [options] <in> <out>`), and whether the mode is known. The
// mode texture is otexmake's default and takes none.
func textureModeFlag(mode string) (flag string, known bool) {
	switch mode {
	case bundle.ModeTexture:
		return "", true
	case bundle.ModeShadow:
		return "-shadow", true
	case bundle.ModeEnvLatLong:
		return "-envlatl", true
	case bundle.ModeEnvCube:
		return "-envcube", true
	}
	return "", false
}

// prestepCommands are the oshader or otexmake runs of a pre-step mode, one for each manifest entry,
// in manifest order (contracts/launcher.md, "Modes shaders and textures"). The expected output of
// an entry is the manifest's own output name under generated/ (A-6).
func prestepCommands(req Request, m bundle.Manifest, install openrender.Install) ([]Command, error) {
	commands := []Command{}
	switch req.Mode {
	case ModeShaders:
		for _, job := range m.Presteps.Shaders {
			output := path.Join(bundle.GeneratedDir, bundle.ShadersDir, job.Output)
			argv := []string{install.Oshader, "-I", bundle.ShadersDir}
			if job.Format == bundle.FormatSlo {
				argv = append(argv, "--jit")
			}
			argv = append(argv, "-o", output, path.Join(bundle.ShadersDir, job.Source))
			commands = append(commands, Command{Argv: argv, ExpectedOutputs: []string{output}, Subject: "shader " + job.Source})
		}
	case ModeTextures:
		for _, job := range m.Presteps.Textures {
			flag, known := textureModeFlag(job.Mode)
			if !known {
				return nil, &ConfigError{Message: fmt.Sprintf("the texture %s has the mode %q, which otexmake has no flag for", job.Input, job.Mode)}
			}
			output := path.Join(bundle.GeneratedDir, bundle.TexturesDir, job.Output)
			argv := []string{install.Otexmake}
			if flag != "" {
				argv = append(argv, flag)
			}
			argv = append(argv, job.Options...)
			argv = append(argv, path.Join(bundle.TexturesDir, job.Input), output)
			commands = append(commands, Command{Argv: argv, ExpectedOutputs: []string{output}, Subject: "texture " + job.Input})
		}
	default:
		return nil, fmt.Errorf("launcher: %q is not a pre-step mode", req.Mode)
	}
	return commands, nil
}
