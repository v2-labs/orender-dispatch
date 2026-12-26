package launcher

import (
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

func TestDirectRunGivesWhatPlanGives(t *testing.T) {
	for _, layout := range []teststub.Layout{teststub.SelfContained, teststub.FHS} {
		install := fakeInstall(t, layout)
		m := testManifest()
		root := writeBundle(t, m)
		req := requestFor(root, 2)
		plan, err := NewPlan(req, m, install, workerEnv(), osStat{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := DirectRun(req, install, workerEnv(), osStat{})
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.Join(plan.RCLines, "\n") + "\n"; got.RC != want || got.RC == "\n" {
			t.Errorf("%s: RC = %q, want %q", layout, got.RC, want)
		}
		if !slices.Equal(got.Env, plan.Env) || len(got.Env) == 0 {
			t.Errorf("%s: Env = %v, want %v", layout, got.Env, plan.Env)
		}
	}
}

func TestDirectRunCreatesNothingAndReportsWhatPlanReports(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	root := writeBundle(t, testManifest())
	before := dirListing(t, root)
	if _, err := DirectRun(requestFor(root, 1), install, nil, osStat{}); err != nil {
		t.Fatal(err)
	}
	if after := dirListing(t, root); !slices.Equal(before, after) {
		t.Errorf("DirectRun changed the bundle: %v then %v", before, after)
	}
	install.Home = ""
	if _, err := DirectRun(requestFor(root, 1), install, nil, osStat{}); err == nil {
		t.Error("an incomplete install was accepted")
	}
	if _, err := DirectRun(requestFor(t.TempDir(), 1), install, nil, osStat{}); err == nil {
		t.Error("a missing manifest was accepted")
	}
}
