package openrender

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// probeTimeout bounds orender -v: an orender given no RIB reads standard input.
const probeTimeout = 10 * time.Second

// versionLine matches the second line of orender -v.
var versionLine = regexp.MustCompile(`Open Rendering Tools (\S+) \(`)

// Runner runs a program and returns what it wrote to standard output. The program's standard
// input is /dev/null, argv[0] is the program to start, and a run that exceeds timeout is an
// error. procexec provides the implementation.
type Runner interface {
	Output(ctx context.Context, argv []string, timeout time.Duration) ([]byte, error)
}

// ProbeVersion asks the orender at the given path for its version. orender -v prints a banner
// on its first line and the version on its second (research R2).
func ProbeVersion(ctx context.Context, run Runner, orender string) (string, error) {
	argv := []string{orender, "-v"}
	output, err := run.Output(ctx, argv, probeTimeout)
	if err != nil {
		return "", fmt.Errorf("openrender: running %q: %w", strings.Join(argv, " "), err)
	}
	lines := strings.Split(string(output), "\n")
	if len(lines) < 2 {
		return "", fmt.Errorf("openrender: %q printed no second line with the version", strings.Join(argv, " "))
	}
	second := strings.TrimRight(lines[1], "\r")
	match := versionLine.FindStringSubmatch(second)
	if match == nil {
		return "", fmt.Errorf("openrender: the second line %q of %q does not contain \"Open Rendering Tools <version> (\"",
			second, strings.Join(argv, " "))
	}
	return match[1], nil
}
