package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runner"
)

// runOptions are the options of run.
type runOptions struct {
	processes, threads int
	oversubscribe      bool
	timeout, grace     time.Duration
	params             []string
	home               string
}

// runCommand is run: it runs a bundle on this machine (contracts/cli.md).
func runCommand(deps Deps) command {
	deps = deps.withDefaults()
	var o runOptions
	return command{
		name:    "run",
		summary: "Run a bundle on this machine",
		usage:   "[options] <bundle>",
		define: func(fs *flag.FlagSet) {
			fs.IntVar(&o.processes, "processes", 0, "concurrent orender processes (default: the cores divided by the threads)")
			fs.IntVar(&o.threads, "threads", 0, "threads of each process, overriding ThreadsPerTask (default 2)")
			fs.BoolVar(&o.oversubscribe, "oversubscribe", false, "allow processes times threads above the core count")
			fs.DurationVar(&o.timeout, "timeout", 0, "end an attempt that runs longer than this, as a Go duration (default: no limit)")
			fs.DurationVar(&o.grace, "grace", 0, "SIGTERM to SIGKILL grace period, 1s to 10m (default: the template's notifyPeriodInSeconds)")
			listFlag(fs, "param", &o.params, "override a job parameter, Name=value (repeatable)")
			fs.StringVar(&o.home, "openrender-home", "", "the openRender install passed to every launcher call (default: lookup)")
		},
		minOperands: 1,
		maxOperands: 1,
		run:         func(inv invocation) int { return o.execute(inv, deps) },
	}
}

// fail writes a message of run to stderr and returns the exit code.
func (o *runOptions) fail(inv invocation, code int, format string, args ...any) int {
	fmt.Fprintf(inv.streams.Err, "%s run: %s\n", programName, fmt.Sprintf(format, args...))
	return code
}

// execute is the preflight of contracts/cli.md and the run. The checks come in its order: the
// options, the bundle (exit 3), the install (exit 7), its version (a warning), the run
// directory (exit 7), then the tasks. The allow options, the identity of the run directory and
// the state file are later phases'.
func (o *runOptions) execute(inv invocation, deps Deps) int {
	// 1. The options, as far as they stand on their own.
	overrides, err := parseParams(o.params)
	if err != nil {
		return o.fail(inv, ExitUsage, "%v", err)
	}
	root, err := filepath.Abs(inv.operands[0])
	if err != nil {
		return o.fail(inv, ExitInternal, "%v", err)
	}

	// 2. The bundle.
	fsys := os.DirFS(root)
	report, err := bundle.Verify(fsys)
	if err != nil {
		return bundleFailure(inv, "run", err)
	}
	if !report.Valid() {
		fmt.Fprint(inv.streams.Err, report.Text())
		return o.fail(inv, ExitInvalid, "%s does not verify", inv.operands[0])
	}
	loaded, err := bundle.Load(fsys)
	if err != nil {
		return bundleFailure(inv, "run", err)
	}
	// What the bundle holds must hold without the command line.
	own := runner.ParamInput{Job: loaded.Job, File: loaded.Values, BundleRoot: root}
	bundled, err := runner.NewParams(own)
	if err != nil {
		return o.fail(inv, ExitInvalid, "the bundle's parameter values: %v", err)
	}
	own.Overrides = overrides
	params, err := runner.NewParams(own)
	if err != nil {
		return o.fail(inv, ExitUsage, "%v", err)
	}

	// The options that depend on the bundle's own ThreadsPerTask and the machine's cores. The
	// bundle's value is a default; --param ThreadsPerTask is the user's choice, like --threads.
	perTask, _ := bundled.Int("ThreadsPerTask")
	var paramThreads int
	if _, ok := overrides["ThreadsPerTask"]; ok {
		paramThreads, _ = params.Int("ThreadsPerTask")
	}
	options, err := runner.ResolveOptions(runner.OptionsInput{
		Processes: o.processes, Threads: o.threads, ThreadsPerTask: perTask, ParamThreads: paramThreads,
		Oversubscribe: o.oversubscribe,
		Timeout:       o.timeout, Grace: o.grace, Cores: deps.NumCPU(),
	})
	if err != nil {
		return o.fail(inv, ExitUsage, "%s", strings.TrimPrefix(err.Error(), runner.ErrUsage.Error()+": "))
	}
	// The effective thread count and the dedicated home option are what the template reads.
	overrides["ThreadsPerTask"] = strconv.Itoa(options.Threads)
	if o.home != "" {
		overrides["OpenRenderHome"] = o.home
	}
	own.Overrides = overrides
	if params, err = runner.NewParams(own); err != nil {
		return o.fail(inv, ExitUsage, "%v", err)
	}
	graph, err := runner.BuildGraph(runner.GraphInput{Job: loaded.Job, Manifest: loaded.Manifest, Params: params, MaxAttempts: 1})
	if err != nil {
		code := ExitInternal
		if errors.Is(err, runner.ErrParam) {
			code = ExitUsage
		}
		return o.fail(inv, code, "%v", err)
	}
	if deps.Executable == "" {
		return o.fail(inv, ExitInternal, "the path of this program is unknown, so a task cannot start it")
	}

	// 4. The install.
	home, _ := params.Raw("OpenRenderHome")
	install, err := openrender.Locate(home, deps.Getenv, deps.LookPath, deps.Stat)
	if err != nil {
		return o.fail(inv, ExitEnvironment, "%v", err)
	}
	// 5. Its version. A mismatch is a warning of the run, and a probe that fails is no reason
	// to refuse (the run warns once): the launcher of every task finds out whether orender runs.
	installed, probeErr := openrender.ProbeVersion(context.Background(), deps.Runner, install.Orender)
	versionError := ""
	if probeErr != nil {
		versionError = probeErr.Error()
	}

	// 6. The run directory.
	runDir := filepath.Join(root, bundle.RunDir)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return o.fail(inv, ExitEnvironment, "the run directory cannot be written: %v", err)
	}

	// 7. The tasks, until done or interrupted.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals, stop := deps.Notify(procexec.TerminationSignals()...)
	defer stop()
	finished := make(chan struct{})
	interrupted := make(chan struct{})
	go func() {
		defer close(interrupted)
		select {
		case <-signals:
			cancel()
		case <-finished:
		}
	}()
	summary := runner.New(runner.Config{
		Bundle: inv.operands[0], BundleRoot: root, RunDir: runDir, Executable: deps.Executable,
		Environ: deps.Environ(), Starter: deps.Starter, Emitter: progress.NewHuman(inv.streams.Err),
		Options: options, Installed: installed, VersionError: versionError, BundleVersion: loaded.Manifest.OpenRenderVersion,
	}).Run(ctx, graph)
	close(finished)
	<-interrupted
	return summary.ExitCode
}

// parseParams reads the --param values, Name=value, into a map.
func parseParams(list []string) (map[string]string, error) {
	out := make(map[string]string, len(list)+2)
	for _, item := range list {
		name, value, ok := strings.Cut(item, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("--param %q: want Name=value", item)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("--param %s is given twice", name)
		}
		out[name] = value
	}
	return out, nil
}
