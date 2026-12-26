package runner

import (
	"fmt"
	"strconv"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// warnings emits the warnings of the start of a run: an installed version that could not be
// read, a version of openRender that differs from
// the bundle's (FR-028) and a thread and process count above the cores that the user asked for
// with --oversubscribe (A-3), and the WINDOWS rules of --path-mapping, which never match (P-10).
// None stops the run.
func (r *Runner) warnings() {
	if cause := r.cfg.VersionError; cause != "" {
		r.emit(&progress.WarningEvent{
			Code:    progress.WarnVersionUnreadable,
			Message: "could not read the openRender version: " + cause,
			Details: map[string]string{"cause": cause},
		})
	}
	if in, bv := r.cfg.Installed, r.cfg.BundleVersion; in != "" && bv != "" && in != bv {
		r.emit(&progress.WarningEvent{
			Code:    progress.WarnVersionMismatch,
			Message: fmt.Sprintf("installed openRender %s differs from the bundle's %s", in, bv),
			Details: map[string]string{"installed": in, "manifest": bv},
		})
	}
	if o := r.cfg.Options; o.Oversubscribed {
		r.emit(&progress.WarningEvent{
			Code: progress.WarnOversubscribed,
			Message: fmt.Sprintf("%d processes of %d threads exceed the %d cores (--oversubscribe)",
				o.Processes, o.Threads, o.Cores),
			Details: map[string]string{
				"processes": strconv.Itoa(o.Processes), "threads": strconv.Itoa(o.Threads), "cores": strconv.Itoa(o.Cores),
			},
		})
	}
	if w := windowsRuleWarning(r.cfg.Options.PathMapping); w != nil {
		r.emit(w)
	}
}
