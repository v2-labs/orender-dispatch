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
	"github.com/v2-labs/orender-dispatch/internal/pathmap"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/runner"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// runOptions are the options of run.
type runOptions struct {
	processes, threads int
	oversubscribe      bool
	timeout, grace     time.Duration
	params             []string
	home               string
	retries            int
	runDir             string
	restart            bool
	// pathMapping is --path-mapping, the file of OpenJD pathmapping-1.0 rules ("" for none).
	pathMapping string
	// progress is how the run's events are written: human (text on stderr) or json (JSON Lines
	// on stdout, with the text still on stderr).
	progress string
	// resume is the command resume: a saved state must exist and --restart is not an option.
	resume bool
	// The three --allow options: each permits one kind of flagged code of the bundle.
	allowRunProgram, allowDynamicLoad, allowNativeCode bool
}

// runCommand is run: it runs a bundle on this machine (contracts/cli.md).
func runCommand(deps Deps) command {
	return runLikeCommand(deps, "run", "Run a bundle on this machine, resuming what an earlier run left done", false)
}

// resumeCommand is resume: run, except that a saved state must exist and --restart is not an
// option (contracts/cli.md).
func resumeCommand(deps Deps) command {
	return runLikeCommand(deps, "resume", "Resume an interrupted run of a bundle", true)
}

// runLikeCommand is run and resume, which take the same options but --restart.
func runLikeCommand(deps Deps, name, summary string, resume bool) command {
	deps = deps.withDefaults()
	o := runOptions{resume: resume}
	return command{
		name:    name,
		summary: summary,
		usage:   "[options] <bundle>",
		define: func(fs *flag.FlagSet) {
			fs.IntVar(&o.processes, "processes", 0, "concurrent orender processes (default: the cores divided by the threads)")
			fs.IntVar(&o.threads, "threads", 0, "threads of each process, overriding ThreadsPerTask (default 2)")
			fs.BoolVar(&o.oversubscribe, "oversubscribe", false, "allow processes times threads above the core count")
			fs.IntVar(&o.retries, "retries", runner.DefaultRetries, "retries after the first attempt of a task")
			fs.DurationVar(&o.timeout, "timeout", 0, "end an attempt that runs longer than this, as a Go duration (default: no limit)")
			fs.DurationVar(&o.grace, "grace", 0, "SIGTERM to SIGKILL grace period, 1s to 10m (default: the template's notifyPeriodInSeconds)")
			listFlag(fs, "param", &o.params, "override a job parameter, Name=value (repeatable)")
			fs.StringVar(&o.home, "openrender-home", "", "the openRender install passed to every launcher call (default: lookup)")
			fs.StringVar(&o.progress, "progress", progressHuman, "how progress is written: human, or json for JSON Lines events on stdout with the text on stderr")
			fs.BoolVar(&o.allowRunProgram, "allow-run-program", false, `allow Procedural "RunProgram" in the bundle's scene`)
			fs.BoolVar(&o.allowDynamicLoad, "allow-dynamic-load", false, `allow Procedural "DynamicLoad" in the bundle's scene`)
			fs.BoolVar(&o.allowNativeCode, "allow-native-code", false, "allow native files in the bundle and Display types that the install does not ship")
			fs.StringVar(&o.pathMapping, "path-mapping", "", "OpenJD pathmapping-1.0 rules file, applied to the PATH parameters the tasks receive")
			fs.StringVar(&o.runDir, "run-dir", "", "where the state and the logs go (default: <bundle>/run)")
			if !resume {
				fs.BoolVar(&o.restart, "restart", false, "discard the saved state of this bundle and start again")
			}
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
// options, the bundle (exit 3), the flagged code it holds (exit 6), the install (exit 7), the
// Display types against that install (exit 6), its version (a warning), the run directory and
// the identity of its state (exit 7 and 6), then the tasks. No process starts before the last
// of the refusals, not even orender -v.
func (o *runOptions) execute(inv invocation, deps Deps) int {
	// 1. The options, as far as they stand on their own. A zero is "not given" to the runner, so a
	// zero or a negative number that was typed is refused here, naming the option.
	for _, count := range []struct {
		name  string
		value int
	}{{"processes", o.processes}, {"threads", o.threads}} {
		if inv.given[count.name] && count.value < 1 {
			return o.fail(inv, ExitUsage, "--%s must be at least 1, found %d", count.name, count.value)
		}
	}
	if o.progress != progressHuman && o.progress != progressJSON {
		return o.fail(inv, ExitUsage, "--progress %q: want %s or %s", o.progress, progressHuman, progressJSON)
	}
	overrides, err := parseParams(o.params)
	if err != nil {
		return o.fail(inv, ExitUsage, "%v", err)
	}
	rules, err := readPathMapping(o.pathMapping)
	if err != nil {
		return o.fail(inv, ExitUsage, "%v", err)
	}
	root, err := filepath.Abs(inv.operands[0])
	if err != nil {
		return o.fail(inv, ExitInternal, "%v", err)
	}

	// 2. The bundle.
	fsys := os.DirFS(root)
	report, err := bundle.Verify(fsys, nil)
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
	own := runner.ParamInput{Job: loaded.Job, File: loaded.Values, BundleRoot: root, Mapper: runner.NewRulesMapper(rules)}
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
		Oversubscribe: o.oversubscribe, Retries: o.retries, RunDir: o.runDir, Restart: o.restart,
		Timeout: o.timeout, Grace: o.grace, Cores: deps.NumCPU(),
		AllowRunProgram: o.allowRunProgram, AllowDynamicLoad: o.allowDynamicLoad, AllowNativeCode: o.allowNativeCode,
		PathMapping: rules,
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
	graph, err := runner.BuildGraph(runner.GraphInput{Job: loaded.Job, Manifest: loaded.Manifest, Params: params, MaxAttempts: options.Retries + 1})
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

	// 3. The flagged code: procedurals and native files, from the manifest and from the bundle
	// check together. The Display types wait for the install.
	if err := runner.CheckCode(loaded.Manifest, report, options); err != nil {
		return o.fail(inv, ExitRefused, "%v", err)
	}

	// 4. The install, and the Display types against its own list of standard types.
	home, _ := params.Raw("OpenRenderHome")
	install, err := openrender.Locate(home, deps.Getenv, deps.LookPath, deps.Stat)
	if err != nil {
		return o.fail(inv, ExitEnvironment, "%v", err)
	}
	if err := runner.CheckDisplayTypes(loaded.Manifest, report, install, options); err != nil {
		return o.fail(inv, ExitRefused, "%v", err)
	}
	// 5. Its version. A mismatch is a warning of the run, and a probe that fails is no reason
	// to refuse (the run warns once): the launcher of every task finds out whether orender runs.
	installed, probeErr := openrender.ProbeVersion(context.Background(), deps.Runner, install.Orender)
	versionError := ""
	if probeErr != nil {
		versionError = probeErr.Error()
	}

	// 6. The run directory and the identity of its state. A refusal changes nothing.
	runDir := filepath.Join(root, bundle.RunDir)
	if o.runDir != "" {
		if runDir, err = filepath.Abs(o.runDir); err != nil {
			return o.fail(inv, ExitInternal, "%v", err)
		}
	}
	identity, err := bundleIdentity(root, params)
	if err != nil {
		return o.fail(inv, ExitInvalid, "%v", err)
	}
	mode := runner.StateAuto
	switch {
	case o.resume:
		mode = runner.StateMustResume
	case o.restart:
		mode = runner.StateRestart
	}
	// A resume that has no run directory has nothing to resume, and makes none.
	if mode != runner.StateMustResume {
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			return o.fail(inv, ExitEnvironment, "the run directory cannot be written: %v", err)
		}
	}
	opened, err := runner.OpenState(runner.OpenInput{
		Store: runstate.NewFileStore(runstate.OSFS(), runDir), Files: fsys, Identity: identity, Mode: mode,
		Tasks: graph.Tasks(), NewRunID: func() (string, error) { return runstate.NewRunID(deps.Entropy) },
	})
	if err != nil {
		return o.refuseState(inv, runDir, err)
	}
	runLog, err := runner.OpenRunLog(runDir, o.restart)
	if err != nil {
		return o.fail(inv, ExitEnvironment, "%v", err)
	}
	defer runLog.Close()

	// 7. The tasks, until done or interrupted.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals, stop := deps.Notify(procexec.TerminationSignals()...)
	defer stop()
	if o.progress == progressJSON {
		// A reader of the progress stream that goes away must not end the process: the failed
		// write is reported by the emitter and cancels the run, as an interrupt does.
		_, stopPipe := deps.Notify(procexec.BrokenPipeSignals()...)
		defer stopPipe()
	}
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
	emitter := newEmitter(o.progress, inv, deps, opened.State.RunID)
	summary := runner.New(runner.Config{
		Bundle: inv.operands[0], BundleRoot: root, RunDir: runDir, Executable: deps.Executable,
		Environ: deps.Environ(), Starter: deps.Starter, Emitter: emitter,
		Log: runLog, Store: runstate.NewFileStore(runstate.OSFS(), runDir), Opened: &opened,
		Options: options, Installed: installed, VersionError: versionError, BundleVersion: loaded.Manifest.OpenRenderVersion,
	}).Run(ctx, graph)
	close(finished)
	<-interrupted
	if summary.ProgressError != nil {
		fmt.Fprintln(inv.streams.Err, runner.ProgressFailureLine(summary.ProgressError, summary.ProgressCancelled))
	}
	if summary.StateError != nil {
		fmt.Fprintf(inv.streams.Err, "%s %s: the run state could not be saved, a resume may redo work: %v\n", programName, inv.received[0], summary.StateError)
	}
	return summary.ExitCode
}

// refuseState reports a state that cannot be used: another run's, one that cannot be read, none
// to resume (exit 6), or a directory that cannot be used at all (exit 7).
func (o *runOptions) refuseState(inv invocation, runDir string, err error) int {
	var identity *runstate.IdentityError
	switch {
	case errors.As(err, &identity):
		return o.fail(inv, ExitRefused, "the saved state in %s belongs to a different run: %s differ. Nothing was started; use `%s run --restart` to discard it and start again", runDir, strings.Join(identity.Differs, ", "), programName)
	case errors.Is(err, runstate.ErrNoState):
		return o.fail(inv, ExitRefused, "there is no saved state in %s to resume: nothing was started; use `%s run` to start the bundle", runDir, programName)
	case errors.Is(err, runstate.ErrCorrupt):
		return o.fail(inv, ExitRefused, "the saved state in %s cannot be read (%v). Nothing was started; use `%s run --restart` to discard it and start again", runDir, err, programName)
	}
	return o.fail(inv, ExitEnvironment, "the run directory %s cannot be used: %v", runDir, err)
}

// bundleIdentity is what makes a run this bundle's: the hashes of manifest.json and template.json
// as they are on disk, and of the parameters the tasks are made from.
func bundleIdentity(root string, params *runner.Params) (runstate.Identity, error) {
	manifest, template, err := bundleHashes(root)
	if err != nil {
		return runstate.Identity{}, err
	}
	return runstate.Identity{ManifestSHA256: manifest, TemplateSHA256: template, ParametersSHA256: runstate.HashParameters(params.Given())}, nil
}

// bundleHashes are the SHA-256 of the bundle's manifest.json and template.json.
func bundleHashes(root string) (manifest, template string, err error) {
	hashes := make([]string, 0, 2)
	for _, name := range []string{bundle.ManifestFile, bundle.TemplateFile} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return "", "", fmt.Errorf("reading the bundle: %w", err)
		}
		hashes = append(hashes, runstate.SHA256Hex(data))
	}
	return hashes[0], hashes[1], nil
}

// readPathMapping reads the rules file of --path-mapping. No file is no rules. A file that
// cannot be read or holds a rule that is refused is a usage error that names the file.
func readPathMapping(file string) (*pathmap.Rules, error) {
	if file == "" {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("--path-mapping: %w", err)
	}
	rules, err := pathmap.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("--path-mapping %s: %w", file, err)
	}
	return rules, nil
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
