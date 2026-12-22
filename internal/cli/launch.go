package cli

import (
	"flag"
	"fmt"

	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
)

// launchCommand is the launch group: render, shaders and textures. The group has one leaf per
// mode because a leaf's options must precede its operands, and each mode has its own options.
func launchCommand(deps Deps) command {
	deps = deps.withDefaults()
	var subs []command
	for _, mode := range launcher.Modes() {
		subs = append(subs, launchLeaf(deps, mode))
	}
	return command{
		name:    "launch",
		summary: "Run one task of a job on this machine (what a job template's command calls)",
		sub:     subs,
	}
}

func launchLeaf(deps Deps, mode launcher.Mode) command {
	flags := launcher.NewFlags(mode)
	return command{
		name:    string(mode),
		summary: "Launch the " + string(mode) + " task of a bundle with openRender",
		usage:   "--bundle <dir> --generated <dir> --openrender-home <dir|auto>" + launchOptionsOf(mode),
		define:  func(fs *flag.FlagSet) { flags.Define(fs) },
		run: func(inv invocation) int {
			req, err := flags.Request()
			if err != nil {
				fmt.Fprintf(inv.streams.Err, "%s launch %s: %v\nTry '%s launch %s --help'.\n", programName, mode, err, programName, mode)
				return ExitUsage
			}
			signals, stop := deps.Notify(procexec.TerminationSignals()...)
			defer stop()
			l := launcher.Launcher{
				Exec: deps.Executor, MkdirTemp: deps.MkdirTemp,
				Stdout: inv.streams.Out, Stderr: inv.streams.Err, Signals: signals,
			}
			sys := launcher.System{Getenv: deps.Getenv, LookPath: deps.LookPath, Stat: deps.Stat, Environ: deps.Environ()}
			return l.Run(req, inv.received, sys).Code()
		},
	}
}

// launchOptionsOf is the synopsis of the options only the render mode has.
func launchOptionsOf(mode launcher.Mode) string {
	if mode == launcher.ModeRender {
		return " --output <dir> --frame <n> --threads <n>"
	}
	return ""
}
