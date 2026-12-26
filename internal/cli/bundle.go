package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// OSStat is an openrender.StatFS over the operating system's files.
type OSStat struct{}

// Stat describes the named file.
func (OSStat) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

var _ openrender.StatFS = OSStat{}

// withDefaults fills the openRender lookups a caller left nil with hermetic ones: an empty
// environment, nothing on the PATH, no file and a runner that cannot run, so that a Deps with
// only a Version never reads the environment of the process.
func (d Deps) withDefaults() Deps {
	if d.Getenv == nil {
		d.Getenv = func(string) string { return "" }
	}
	if d.LookPath == nil {
		d.LookPath = func(file, _ string) (string, error) { return "", fmt.Errorf("%s: not found", file) }
	}
	if d.Stat == nil {
		d.Stat = noStat{}
	}
	if d.Runner == nil {
		d.Runner = noRunner{}
	}
	if d.Executor == nil {
		d.Executor = noExecutor{}
	}
	if d.MkdirTemp == nil {
		d.MkdirTemp = func(string, string) (string, error) { return "", errors.New("no temporary directory is available") }
	}
	if d.Environ == nil {
		d.Environ = func() []string { return nil }
	}
	if d.Starter == nil {
		d.Starter = noStarter{}
	}
	if d.NumCPU == nil {
		d.NumCPU = func() int { return 1 }
	}
	if d.Entropy == nil {
		d.Entropy = rand.Reader
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Notify == nil {
		d.Notify = func(...os.Signal) (<-chan os.Signal, func()) { return nil, func() {} }
	}
	return d
}

// noExecutor starts nothing.
type noExecutor struct{}

func (noExecutor) Start(launcher.ExecSpec) (launcher.Process, error) {
	return nil, errors.New("no process can be started")
}

// noStat finds no file.
type noStat struct{}

func (noStat) Stat(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }

// noRunner runs nothing.
type noRunner struct{}

func (noRunner) Output(context.Context, []string, time.Duration) ([]byte, error) {
	return nil, errors.New("no program can be run")
}

// bundleCommand is the bundle group: collect, verify and show.
func bundleCommand(deps Deps) command {
	return command{
		name:    "bundle",
		summary: "Collect, verify and show job bundles",
		sub:     []command{collectCommand(deps), verifyCommand(deps), showCommand(deps)},
	}
}

// listFlag registers a repeatable option that appends its values to *list.
func listFlag(fs *flag.FlagSet, name string, list *[]string, usage string) {
	fs.Func(name, usage, func(value string) error {
		*list = append(*list, value)
		return nil
	})
}

func collectCommand(deps Deps) command {
	var (
		opts     bundle.CollectOptions
		version  string
		home     string
		asJSON   bool
		textures []bundle.TextureSpec
	)
	return command{
		name:    "collect",
		summary: "Build a bundle from RIB files and the assets they reference",
		usage:   "[options] <scene RIB>...",
		define: func(fs *flag.FlagSet) {
			fs.StringVar(&opts.Out, "out", "", "the bundle root to create: it must not exist or must be empty (required)")
			fs.StringVar(&opts.Layout, "layout", bundle.LayoutPerFrame, "the scene layout: per-frame or sequence")
			fs.StringVar(&opts.Frames, "frames", "", "restrict the frames recorded (default: all found)")
			listFlag(fs, "shared-root", &opts.SharedRoots, "an absolute root left as written and accepted by verify (repeatable)")
			listFlag(fs, "shader", &opts.Shaders, "add a shader source and an oshader pre-step (repeatable)")
			listFlag(fs, "shader-include", &opts.ShaderIncludes, "a directory searched for a shader's #include, after the including file's own (repeatable)")
			fs.StringVar(&opts.ShaderFormat, "shader-format", bundle.FormatRslo, "the pre-step's object format: rslo or slo")
			fs.Func("texture", "add a texture bake job, <in>=<out>[,mode=texture|shadow|envlatl|envcube] (repeatable)", func(value string) error {
				spec, err := bundle.ParseTextureSpec(value)
				if err != nil {
					return err
				}
				textures = append(textures, spec)
				return nil
			})
			listFlag(fs, "texture-option", &opts.TextureOptions, "an otexmake argument for every --texture entry, in order (repeatable)")
			fs.StringVar(&version, "openrender-version", "", "the manifest's openRender version (default: probed)")
			fs.StringVar(&home, "openrender-home", "", "the openRender install to probe (default: lookup)")
			fs.IntVar(&opts.Threads, "threads", 0, "the template default of ThreadsPerTask (default 2)")
			fs.StringVar(&opts.Name, "name", "", "the job name (default: the first RIB's base name)")
			fs.BoolVar(&asJSON, "json", false, "print one JSON object instead of text")
		},
		minOperands: 1,
		maxOperands: -1,
		run: func(inv invocation) int {
			deps := deps.withDefaults()
			// A zero is "not given" to bundle.Collect, so a value below 1 that was typed is
			// refused here, naming the option, as run, resume and launch do.
			if inv.given["threads"] && opts.Threads < 1 {
				fmt.Fprintf(inv.streams.Err, "%s bundle collect: --threads must be at least 1, found %d\n", programName, opts.Threads)
				return ExitUsage
			}
			opts.Scenes = inv.operands
			opts.Textures = textures
			resolved, err := bundle.ResolveVersion(context.Background(), bundle.VersionRequest{Version: version, Home: home},
				deps.Getenv, deps.LookPath, deps.Stat, deps.Runner)
			if err != nil {
				return bundleFailure(inv, "bundle collect", err)
			}
			opts.OpenRenderVersion = resolved
			opts.Install = bundle.FindInstall(home, deps.Getenv, deps.LookPath, deps.Stat)
			report, err := bundle.Collect(opts)
			if err != nil {
				return bundleFailure(inv, "bundle collect", err)
			}
			return printReport(inv, "bundle collect", report, asJSON)
		},
	}
}

func verifyCommand(deps Deps) command {
	var asJSON bool
	return command{
		name:    "verify",
		summary: "Check a bundle against its manifest and the bundle rules",
		usage:   "[--json] <bundle>",
		define: func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "print one JSON object instead of text")
		},
		minOperands: 1,
		maxOperands: 1,
		run: func(inv invocation) int {
			deps := deps.withDefaults()
			report, err := bundle.Verify(os.DirFS(inv.operands[0]), bundle.FindInstall("", deps.Getenv, deps.LookPath, deps.Stat))
			if err != nil {
				return bundleFailure(inv, "bundle verify", err)
			}
			return printReport(inv, "bundle verify", report, asJSON)
		},
	}
}

func showCommand(deps Deps) command {
	var asJSON bool
	return command{
		name:    "show",
		summary: "Summarise a bundle",
		usage:   "[--json] <bundle>",
		define: func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "print one JSON object instead of text")
		},
		minOperands: 1,
		maxOperands: 1,
		run: func(inv invocation) int {
			deps := deps.withDefaults()
			summary, err := bundle.Show(os.DirFS(inv.operands[0]), bundle.FindInstall("", deps.Getenv, deps.LookPath, deps.Stat))
			if err != nil {
				return bundleFailure(inv, "bundle show", err)
			}
			if asJSON {
				data, err := summary.JSON()
				if err != nil {
					return bundleFailure(inv, "bundle show", err)
				}
				return write(inv, "bundle show", append(data, '\n'))
			}
			return write(inv, "bundle show", []byte(summary.Text()))
		},
	}
}

// printReport writes a report and returns ExitOK, or ExitInvalid when the bundle fails.
func printReport(inv invocation, name string, report bundle.Report, asJSON bool) int {
	var data []byte
	if asJSON {
		var err error
		if data, err = report.JSON(); err != nil {
			return bundleFailure(inv, name, err)
		}
		data = append(data, '\n')
	} else {
		data = []byte(report.Text())
	}
	if code := write(inv, name, data); code != ExitOK {
		return code
	}
	if !report.Valid() {
		return ExitInvalid
	}
	return ExitOK
}

func write(inv invocation, name string, data []byte) int {
	if _, err := inv.streams.Out.Write(data); err != nil {
		fmt.Fprintf(inv.streams.Err, "%s %s: %v\n", programName, name, err)
		return ExitInternal
	}
	return ExitOK
}

// bundleFailure reports an error of a bundle command and maps it to its exit code: a request
// that is wrong as asked is 2, no openRender version is 7, a bundle that cannot be read is 3
// and anything else is 1.
func bundleFailure(inv invocation, name string, err error) int {
	fmt.Fprintf(inv.streams.Err, "%s %s: %v\n", programName, name, err)
	switch {
	case errors.Is(err, bundle.ErrUsage):
		return ExitUsage
	case errors.Is(err, bundle.ErrNoVersion):
		return ExitEnvironment
	case errors.Is(err, bundle.ErrUnreadable), errors.Is(err, bundle.ErrSceneRule):
		return ExitInvalid
	}
	return ExitInternal
}
