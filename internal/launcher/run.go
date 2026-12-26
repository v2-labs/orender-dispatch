package launcher

import (
	"errors"
	"fmt"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// System is what a launch takes from the worker's machine.
type System struct {
	// Getenv, LookPath and Stat are how the openRender install is located.
	Getenv   openrender.Getenv
	LookPath openrender.LookPath
	Stat     openrender.StatFS
	// Environ is the launcher's environment (NAME=value), which the tools inherit with the
	// launcher's changes.
	Environ []string
}

// Run is a whole launch (contracts/launcher.md): it checks the bundle, locates openRender, plans,
// performs the plan, and prints the result line on stderr. received are the arguments the
// launcher was started with, for the log record.
func (l Launcher) Run(req Request, received []string, sys System) Outcome {
	outcome := l.launch(req, received, sys)
	if l.Stderr != nil {
		fmt.Fprintln(l.Stderr, outcome.Line())
	}
	return outcome
}

func (l Launcher) launch(req Request, received []string, sys System) Outcome {
	manifest, err := Check(req)
	if err != nil {
		return failed(err)
	}
	install, err := openrender.Locate(req.OpenRenderHome, sys.Getenv, sys.LookPath, sys.Stat)
	if err != nil {
		return failed(err)
	}
	plan, err := NewPlan(req, manifest, install, sys.Environ, sys.Stat)
	if err != nil {
		return failed(err)
	}
	return l.Attempt(plan, received)
}

// failed makes the outcome of a refusal before any tool starts: an install that is not found or
// not complete is exit 20, and everything else a configuration error.
func failed(err error) Outcome {
	if errors.Is(err, openrender.ErrNotFound) || errors.Is(err, openrender.ErrIncomplete) {
		return Outcome{Kind: KindNotFound, Detail: err.Error()}
	}
	return Outcome{Kind: KindConfig, Detail: err.Error()}
}
