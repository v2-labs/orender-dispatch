package launcher

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
)

// Mode is what a launch does: render one frame, or run the shader or the texture pre-steps.
type Mode string

// The modes of `orender-dispatch launch`.
const (
	ModeRender   Mode = "render"
	ModeShaders  Mode = "shaders"
	ModeTextures Mode = "textures"
)

// Modes are the modes in the order the usage lists them.
func Modes() []Mode { return []Mode{ModeRender, ModeShaders, ModeTextures} }

// HomeAuto is the value of --openrender-home that means "not given" (P-13).
const HomeAuto = "auto"

// Request is what `orender-dispatch launch` was asked: the parsed arguments of one mode.
// OutputDir, Frame and Threads are set for the mode render only.
type Request struct {
	Mode           Mode
	BundleRoot     string
	OutputDir      string
	GeneratedDir   string
	Frame          int
	Threads        int
	OpenRenderHome string
}

// UsageError is a mistake in the launcher's own options. It is exit code ExitUsage.
type UsageError struct{ Message string }

// Error returns the message.
func (e *UsageError) Error() string { return e.Message }

// Flags binds the options of one mode to a flag set and builds the Request from what was parsed.
// Every option is required, so that a template mistake fails loudly instead of using a default:
// the values are bound as strings and an option that is missing, or given empty, is a usage
// error, which Request reports.
type Flags struct {
	mode                                            Mode
	bundle, output, generated, frame, threads, home string
}

// NewFlags returns the flags of a mode.
func NewFlags(mode Mode) *Flags { return &Flags{mode: mode} }

// Define registers the options of the mode on fs.
func (f *Flags) Define(fs *flag.FlagSet) {
	fs.StringVar(&f.bundle, "bundle", "", "the bundle root (required)")
	if f.mode == ModeRender {
		fs.StringVar(&f.output, "output", "", "the output directory, the bundle's output (required)")
	}
	fs.StringVar(&f.generated, "generated", "", "the generated directory, the bundle's generated (required)")
	if f.mode == ModeRender {
		fs.StringVar(&f.frame, "frame", "", "the frame to render (required)")
		fs.StringVar(&f.threads, "threads", "", "the threads for the frame, orender -t (required)")
	}
	fs.StringVar(&f.home, "openrender-home", "", "the openRender install, or auto to look for it (required)")
}

// Request checks the parsed values and returns the Request, or a *UsageError naming everything
// that is missing or wrong.
func (f *Flags) Request() (Request, error) {
	req := Request{Mode: f.mode, BundleRoot: f.bundle, OutputDir: f.output, GeneratedDir: f.generated, OpenRenderHome: f.home}
	var problems []error
	missing := func(name, value string) {
		if value == "" {
			problems = append(problems, fmt.Errorf("--%s is required", name))
		}
	}
	missing("bundle", f.bundle)
	missing("generated", f.generated)
	missing("openrender-home", f.home)
	if f.mode == ModeRender {
		missing("output", f.output)
		req.Frame = positiveInt(&problems, "frame", f.frame, false)
		req.Threads = positiveInt(&problems, "threads", f.threads, true)
	}
	if len(problems) > 0 {
		return Request{}, &UsageError{Message: joinMessages(problems)}
	}
	return req, nil
}

// positiveInt reads a required whole number. A frame may be zero or negative; threads may not.
func positiveInt(problems *[]error, name, value string, positive bool) int {
	if value == "" {
		*problems = append(*problems, fmt.Errorf("--%s is required", name))
		return 0
	}
	n, err := strconv.Atoi(value)
	switch {
	case err != nil:
		*problems = append(*problems, fmt.Errorf("--%s %q is not a whole number", name, value))
	case positive && n < 1:
		*problems = append(*problems, fmt.Errorf("--%s must be at least 1, found %d", name, n))
	}
	return n
}

func joinMessages(errs []error) string {
	text := ""
	for i, err := range errs {
		if i > 0 {
			text += "; "
		}
		text += err.Error()
	}
	return text
}

// ParseRequest parses the arguments of one mode, which follow the mode's name.
func ParseRequest(mode Mode, args []string) (Request, error) {
	switch mode {
	case ModeRender, ModeShaders, ModeTextures:
	default:
		return Request{}, &UsageError{Message: fmt.Sprintf("unknown mode %q", mode)}
	}
	fs := flag.NewFlagSet("launch "+string(mode), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	flags := NewFlags(mode)
	flags.Define(fs)
	if err := fs.Parse(args); err != nil {
		return Request{}, &UsageError{Message: err.Error()}
	}
	if fs.NArg() > 0 {
		return Request{}, &UsageError{Message: fmt.Sprintf("unexpected argument %q", fs.Arg(0))}
	}
	return flags.Request()
}

// IsUsage reports whether err is a *UsageError.
func IsUsage(err error) bool {
	var u *UsageError
	return errors.As(err, &u)
}
