package runner

import (
	"fmt"
	"strconv"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// warnings emits the warnings of the start of a run: a version of openRender that differs from
// the bundle's (FR-028) and a thread and process count above the cores that the user asked for
// with --oversubscribe (A-3). Neither stops the run.
func (r *Runner) warnings() {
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
}
