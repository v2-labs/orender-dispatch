package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/runner"
)

// programName is the name usage text and messages start with.
const programName = "orender-dispatch"

// Streams are the standard streams of a run.
type Streams struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Deps are what Main takes from its caller.
type Deps struct {
	// Version is the tool's version, set at build time. It is "dev" when empty.
	Version string

	// Getenv, LookPath, Stat and Runner are what bundle collect uses to find an openRender
	// install and ask it for its version. A nil one is a hermetic default: an empty
	// environment, nothing on the PATH, no file, a runner that cannot run.
	Getenv   openrender.Getenv
	LookPath openrender.LookPath
	Stat     openrender.StatFS
	Runner   openrender.Runner

	// Executor starts the tools of a launch. The default starts nothing.
	Executor launcher.Executor
	// MkdirTemp makes the launcher's private directory (os.MkdirTemp). The default makes none.
	MkdirTemp func(dir, pattern string) (string, error)
	// Environ is the process's environment, NAME=value. The default is empty.
	Environ func() []string
	// Notify subscribes to signals and returns the channel they arrive on and a function that
	// unsubscribes (signal.Notify and signal.Stop). The default delivers none.
	Notify func(sigs ...os.Signal) (<-chan os.Signal, func())

	// Starter starts the launcher of every task of a run. The default starts nothing.
	Starter runner.ProcessStarter
	// Executable is the path run starts as the launcher of a task, in place of the command
	// orender-dispatch of the template (P-21). It is never looked up on the PATH. The default is
	// empty, and run then fails.
	Executable string
	// NumCPU is the number of cores run sizes its processes and threads by. The default is 1.
	NumCPU func() int
	// Entropy is where a new run's identifier comes from. The default is crypto/rand.
	Entropy io.Reader
	// Now stamps the progress events of a run. The default is time.Now.
	Now func() time.Time
}

// command is one entry of the command table. A command with sub is a group that only selects
// a subcommand; any other command is a leaf that runs.
type command struct {
	name    string
	summary string
	// usage is the synopsis after the command's name, such as "[--json] <bundle>".
	usage string
	// define registers the command's options. It may be nil.
	define func(fs *flag.FlagSet)
	// minOperands and maxOperands bound the operands; a maxOperands of -1 means no limit.
	minOperands, maxOperands int
	run                      func(inv invocation) int
	sub                      []command
}

// invocation is what a leaf command's run function receives. The values of its options are in
// the variables its define function bound.
type invocation struct {
	streams  Streams
	operands []string
	// received are the command's words and arguments as the command line gave them, without the
	// program name: "launch render --bundle ...".
	received []string
	// given are the names of the options the command line set, as flag.Visit reports them: a
	// default that was typed is told from one that was not.
	given map[string]bool
}

// app is the command line: a command table and the streams it writes to.
type app struct {
	streams  Streams
	commands []command
}

// Main runs the command line. args has the shape of os.Args: args[0] is the program name. It
// returns the process exit code.
func Main(args []string, streams Streams, deps Deps) int {
	if len(args) > 0 {
		args = args[1:]
	}
	return newApp(streams, commands(deps)).run(args)
}

// newApp returns an app over a command table.
func newApp(streams Streams, commands []command) *app {
	return &app{streams: streams, commands: commands}
}

// run runs the command line args, which do not include the program name.
func (a *app) run(args []string) int {
	return a.dispatch([]string{programName}, a.commands, args)
}

// dispatch selects the command named by the first argument from table. path is the words
// that led here, for messages.
func (a *app) dispatch(path []string, table []command, args []string) int {
	if len(args) == 0 {
		a.usageError(path, "missing subcommand")
		fmt.Fprint(a.streams.Err, groupUsage(path, table))
		return ExitUsage
	}
	first := args[0]
	if first == "--help" {
		fmt.Fprint(a.streams.Out, groupUsage(path, table))
		return ExitOK
	}
	if strings.HasPrefix(first, "-") {
		a.usageError(path, fmt.Sprintf("options come after the subcommand, found %q first", first))
		return ExitUsage
	}
	for _, c := range table {
		if c.name != first {
			continue
		}
		next := append(append([]string(nil), path...), c.name)
		if len(c.sub) > 0 {
			return a.dispatch(next, c.sub, args[1:])
		}
		return a.runLeaf(next, c, args[1:])
	}
	a.usageError(path, fmt.Sprintf("unknown subcommand %q", first))
	return ExitUsage
}

// runLeaf parses the options and operands of a leaf command and runs it.
func (a *app) runLeaf(path []string, c command, args []string) int {
	fs := flag.NewFlagSet(strings.Join(path, " "), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if c.define != nil {
		c.define(fs)
	}
	options, literal := splitAtDoubleDash(args)
	if bad := firstShortOption(fs, options); bad != "" {
		a.usageError(path, fmt.Sprintf("%q is not an option: options are long options, such as --json", bad))
		return ExitUsage
	}
	if err := fs.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.streams.Out, commandUsage(path, c, fs))
			return ExitOK
		}
		a.usageError(path, err.Error())
		return ExitUsage
	}
	for _, operand := range fs.Args() {
		if strings.HasPrefix(operand, "-") && len(operand) > 1 {
			a.usageError(path, fmt.Sprintf("option %q after an operand: options must precede operands", operand))
			return ExitUsage
		}
	}
	operands := append(append([]string(nil), fs.Args()...), literal...)
	if len(operands) < c.minOperands || (c.maxOperands >= 0 && len(operands) > c.maxOperands) {
		a.usageError(path, operandProblem(c, operands))
		fmt.Fprint(a.streams.Err, commandUsage(path, c, fs))
		return ExitUsage
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	return c.run(invocation{streams: a.streams, operands: operands, received: append(append([]string(nil), path[1:]...), args...), given: given})
}

func operandProblem(c command, operands []string) string {
	if len(operands) < c.minOperands {
		return fmt.Sprintf("expected at least %d operand(s), found %d", c.minOperands, len(operands))
	}
	return fmt.Sprintf("unexpected operand %q", operands[c.maxOperands])
}

// usageError writes a usage error to stderr, with a hint to ask for help.
func (a *app) usageError(path []string, message string) {
	fmt.Fprintf(a.streams.Err, "%s: %s\nTry '%s --help'.\n", strings.Join(path, " "), message, strings.Join(path, " "))
}

// splitAtDoubleDash splits args at the first "--": what follows is operands, whatever it looks
// like.
func splitAtDoubleDash(args []string) (options, literal []string) {
	for i, arg := range args {
		if arg == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

// firstShortOption returns the first argument in option position that has a single dash, or "".
// An argument that follows an option which takes a value is that value, not an option.
func firstShortOption(fs *flag.FlagSet, args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case strings.HasPrefix(arg, "--"):
			name, _, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
			if f := fs.Lookup(name); f != nil && !hasValue && !isBool(f) {
				i++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			return arg
		default:
			return ""
		}
	}
	return ""
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
