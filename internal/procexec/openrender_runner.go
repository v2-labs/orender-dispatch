package procexec

import (
	"bytes"
	"context"
	"fmt"
	"time"
)

// OpenRenderRunner runs a program for the openrender package. It satisfies openrender.Runner
// without importing it.
type OpenRenderRunner struct {
	env []string
}

// NewOpenRenderRunner returns a runner that gives its programs exactly env.
func NewOpenRenderRunner(env []string) OpenRenderRunner { return OpenRenderRunner{env: env} }

// Output runs argv with standard input from /dev/null and returns its standard output. A
// timeout, a non-zero exit and death by a signal are errors; a failed exit carries the standard
// error.
func (r OpenRenderRunner) Output(ctx context.Context, argv []string, timeout time.Duration) ([]byte, error) {
	result, err := Run(ctx, Spec{Argv: argv, Env: r.env, Timeout: timeout})
	if err != nil {
		return nil, err
	}
	status := result.Status
	switch {
	case status.TimedOut:
		return nil, fmt.Errorf("%s timed out after %v", argv[0], timeout)
	case status.Signal != "":
		return nil, fmt.Errorf("%s was killed by %s", argv[0], status.Signal)
	case status.ExitCode != 0:
		return nil, fmt.Errorf("%s: exit status %d: %s", argv[0], status.ExitCode, bytes.TrimSpace(result.Stderr))
	}
	return result.Stdout, nil
}
