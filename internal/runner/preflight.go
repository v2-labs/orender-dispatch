package runner

import (
	"errors"
	"fmt"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// The options that permit each kind of flagged code (contracts/cli.md).
const (
	optionRunProgram  = "--allow-run-program"
	optionDynamicLoad = "--allow-dynamic-load"
	optionNativeCode  = "--allow-native-code"
)

// ErrRefused marks a bundle that holds code the run was not allowed to start. The command line
// maps it to exit status 6.
var ErrRefused = errors.New("runner: refused")

// Refusal is one flagged statement or file that no --allow option permits.
type Refusal struct {
	// What names the flagged thing: the statement and where it is, or the file and its kind.
	What string
	// Option is the --allow option that would permit it.
	Option string
}

// RefusedError lists every refusal of a bundle. It wraps ErrRefused.
type RefusedError struct{ Items []Refusal }

// Error names every flagged statement and file with the option that would permit it, one per
// line, and says that nothing was started.
func (e *RefusedError) Error() string {
	var b strings.Builder
	b.WriteString("the bundle holds code that this run is not allowed to start; nothing was started:")
	for _, item := range e.Items {
		fmt.Fprintf(&b, "\n  %s (permit it with %s)", item.What, item.Option)
	}
	return b.String()
}

// Unwrap returns ErrRefused, so that errors.Is(err, ErrRefused) holds for a RefusedError.
func (e *RefusedError) Unwrap() error { return ErrRefused }

// refusedOrNil is the error of a list of refusals: none when it is empty.
func refusedOrNil(items []Refusal) error {
	if len(items) == 0 {
		return nil
	}
	return &RefusedError{Items: items}
}

// CheckCode is preflight step 3 (contracts/cli.md): it refuses a bundle that holds a flagged
// procedural or native file that opts does not allow. It reads the union of the manifest's flags
// and the flags the bundle check recomputed (A-2), so a manifest edited by hand frees nothing.
// A display-type flag is provisional at this step, because the bundle check had no install to
// classify it with, and is left to CheckDisplayTypes.
func CheckCode(manifest bundle.Manifest, report bundle.Report, opts Options) error {
	var items []Refusal
	procedurals := bundle.MergeProcedurals(manifest.Procedurals, report.Procedurals)
	for _, kind := range []struct {
		name, option string
		allowed      bool
	}{
		{bundle.KindRunProgram, optionRunProgram, opts.AllowRunProgram},
		{bundle.KindDynamicLoad, optionDynamicLoad, opts.AllowDynamicLoad},
	} {
		for _, flag := range procedurals {
			if flag.Kind == kind.name && !kind.allowed {
				items = append(items, Refusal{
					What:   fmt.Sprintf("%s at %s:%d: %s", flag.Kind, flag.File, flag.Line, flag.Statement),
					Option: kind.option,
				})
			}
		}
	}
	if !opts.AllowNativeCode {
		for _, flag := range bundle.MergeNative(manifest.Native, report.Native) {
			if flag.Kind != bundle.KindDisplayType {
				items = append(items, Refusal{What: fmt.Sprintf("native file %s (%s)", flag.Path, flag.Kind), Option: optionNativeCode})
			}
		}
	}
	return refusedOrNil(items)
}

// CheckDisplayTypes is preflight step 4's decision, made once the install is located: every
// Display type of the bundle must be one of the install's own standard types (P-28), or the run
// must allow native code. The Displays of the bundle check are decided afresh against the
// install, and so is every display-type flag of the manifest, whose entry was written against
// another list (or none). An entry whose type cannot be read back is refused.
func CheckDisplayTypes(manifest bundle.Manifest, report bundle.Report, install openrender.Install, opts Options) error {
	if opts.AllowNativeCode {
		return nil
	}
	standard := bundle.StandardDisplayTypes(&install)
	var items []Refusal
	seen := map[string]bool{}
	for _, use := range report.Displays {
		statement := bundle.DisplayStatement(use)
		if seen[statement] {
			continue
		}
		seen[statement] = true
		if !bundle.IsStandardDisplayType(standard, use.Type) {
			items = append(items, displayRefusal(use.Type, fmt.Sprintf("%s:%d", use.File, use.Line), use.Statement, install))
		}
	}
	for _, flag := range bundle.MergeNative(manifest.Native, report.Native) {
		if flag.Kind != bundle.KindDisplayType || seen[flag.Statement] {
			continue
		}
		seen[flag.Statement] = true
		typ, ok := bundle.DisplayTypeOf(flag)
		if ok && bundle.IsStandardDisplayType(standard, typ) {
			continue
		}
		where, statement, found := strings.Cut(flag.Statement, ": ")
		if !found {
			where, statement = flag.Path, flag.Statement
		}
		if !ok {
			items = append(items, Refusal{
				What:   fmt.Sprintf("Display statement of %s whose type cannot be read (%q)", where, statement),
				Option: optionNativeCode,
			})
			continue
		}
		items = append(items, displayRefusal(typ, where, statement, install))
	}
	return refusedOrNil(items)
}

// displayRefusal is the refusal of one Display type the install does not hold.
func displayRefusal(typ, where, statement string, install openrender.Install) Refusal {
	return Refusal{
		What:   fmt.Sprintf("Display type %q at %s is not a standard type of the install at %s: %s", typ, where, install.Home, statement),
		Option: optionNativeCode,
	}
}
