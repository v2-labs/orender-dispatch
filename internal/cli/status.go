package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// statusCommand is status: it reads the state file of a run and prints it (contracts/cli.md).
func statusCommand() command {
	var asJSON bool
	var runDir string
	return command{
		name:    "status",
		summary: "Show the state of a run of a bundle",
		usage:   "[--json] [--run-dir <dir>] <bundle>",
		define: func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "print the state as one JSON object")
			fs.StringVar(&runDir, "run-dir", "", "where the state is (default: <bundle>/run)")
		},
		minOperands: 1,
		maxOperands: 1,
		run:         func(inv invocation) int { return showStatus(inv, asJSON, runDir) },
	}
}

// showStatus prints the state of the run in runDir, when it is this bundle's. Only the bundle's
// manifest.json and template.json are compared: the parameters belong to the command line of a
// run, and status has none.
func showStatus(inv invocation, asJSON bool, runDir string) int {
	fail := func(code int, format string, args ...any) int {
		fmt.Fprintf(inv.streams.Err, "%s status: %s\n", programName, fmt.Sprintf(format, args...))
		return code
	}
	root, err := filepath.Abs(inv.operands[0])
	if err != nil {
		return fail(ExitInternal, "%v", err)
	}
	if runDir == "" {
		runDir = filepath.Join(root, bundle.RunDir)
	} else if runDir, err = filepath.Abs(runDir); err != nil {
		return fail(ExitInternal, "%v", err)
	}
	manifest, template, err := bundleHashes(root)
	if err != nil {
		return fail(ExitInvalid, "%v", err)
	}
	state, err := runstate.NewFileStore(runstate.OSFS(), runDir).Load()
	switch {
	case errors.Is(err, runstate.ErrNoState):
		return fail(ExitRefused, "there is no saved state in %s", runDir)
	case errors.Is(err, runstate.ErrCorrupt):
		return fail(ExitRefused, "the saved state in %s cannot be read: %v", runDir, err)
	case err != nil:
		return fail(ExitEnvironment, "reading the state in %s: %v", runDir, err)
	}
	var differs []string
	if state.Identity.ManifestSHA256 != manifest {
		differs = append(differs, "manifest.json")
	}
	if state.Identity.TemplateSHA256 != template {
		differs = append(differs, "template.json")
	}
	if len(differs) > 0 {
		return fail(ExitRefused, "the saved state in %s belongs to a different run: %s differ", runDir, strings.Join(differs, ", "))
	}
	if asJSON {
		data, err := runstate.Encode(state)
		if err != nil {
			return fail(ExitInternal, "%v", err)
		}
		var line bytes.Buffer
		if err := json.Compact(&line, data); err != nil {
			return fail(ExitInternal, "%v", err)
		}
		fmt.Fprintln(inv.streams.Out, line.String())
		return ExitOK
	}
	fmt.Fprint(inv.streams.Out, statusText(state))
	return ExitOK
}

// statusText lists the tasks of a state, in natural order, with their attempts, last reason and
// outputs.
func statusText(state runstate.State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "run %s\n", state.RunID)
	ids := make([]string, 0, len(state.Tasks))
	for id := range state.Tasks {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, naturalCompare)
	for _, id := range ids {
		task := state.Tasks[id]
		fmt.Fprintf(&b, "%s\n  state: %s\n  attempts: %d attempt%s", id, task.State, len(task.Attempts), plural(len(task.Attempts)))
		if n := len(task.Attempts); n > 0 {
			if last := task.Attempts[n-1]; last.Reason != "" {
				fmt.Fprintf(&b, ", last reason: %s", last.Reason)
			}
		}
		b.WriteByte('\n')
		for _, out := range task.Outputs {
			fmt.Fprintf(&b, "  output: %s (%d bytes)\n", out.Path, out.Size)
		}
	}
	return b.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// naturalCompare orders text so that a run of digits compares as a number: frame=2 before
// frame=10.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		if unicode.IsDigit(rune(a[0])) && unicode.IsDigit(rune(b[0])) {
			na, ra := digits(a)
			nb, rb := digits(b)
			if c := compareNumbers(na, nb); c != 0 {
				return c
			}
			a, b = ra, rb
			continue
		}
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		a, b = a[1:], b[1:]
	}
	return strings.Compare(a, b)
}

func digits(s string) (run, rest string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i], s[i:]
}

// compareNumbers compares two runs of digits of any length, ignoring leading zeros.
func compareNumbers(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
