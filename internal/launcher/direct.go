package launcher

import (
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// Direct is what a launch would give a tool: the text of its generated .orenderrc, and the
// environment it would run in, without the ORENDERHOME of an attempt's private directory.
type Direct struct {
	// RC is the text of the generated .orenderrc.
	RC string
	// Env is the launcher's environment with the launcher's removals applied.
	Env []string
}

// DirectRun returns what the launcher would give orender for the request, without running
// anything, so that the end-to-end test (FR-051) renders its reference frames with exactly the
// launcher's environment. It reads the manifest but creates nothing.
func DirectRun(req Request, install openrender.Install, environ []string, stat openrender.StatFS) (Direct, error) {
	manifest, err := readManifest(req.BundleRoot)
	if err != nil {
		return Direct{}, err
	}
	plan, err := NewPlan(req, manifest, install, environ, stat)
	if err != nil {
		return Direct{}, err
	}
	return Direct{RC: rcText(plan.RCLines), Env: plan.Env}, nil
}

// rcText is the text of the generated .orenderrc: its lines, each ended by a newline.
func rcText(lines []string) string { return strings.Join(lines, "\n") + "\n" }
