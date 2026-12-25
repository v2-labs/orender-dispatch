package runner

import (
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// The versions are compared as strings, and two builds of the same development line differ.
func TestTwoDevelopmentBuildsOfOneLineWarnOnceAndTheRunContinues(t *testing.T) {
	const installed, bundle = "1.4.0-dev.0.18", "1.4.0-dev.0.19"
	rec, log, sum := runWithVersions(t, installed, bundle, Options{})
	warnings := warningsOf(rec)
	if len(warnings) != 1 {
		t.Fatalf("%d warnings, want 1: %+v", len(warnings), warnings)
	}
	w := warnings[0]
	if w.Code != progress.WarnVersionMismatch || w.Message != "installed openRender 1.4.0-dev.0.18 differs from the bundle's 1.4.0-dev.0.19" ||
		w.Details["installed"] != installed || w.Details["manifest"] != bundle || len(w.Details) != 2 {
		t.Errorf("warning = %+v", w)
	}
	if log == "" || sum.ExitCode != 0 {
		t.Errorf("the run did not continue: %+v", sum)
	}
}

func TestEqualVersionsInEveryOpenRenderFormatWarnOfNothing(t *testing.T) {
	for _, version := range []string{"1.4.0-dev.0.18", "1.4.0-nightly.20261224", "1.4.0"} {
		t.Run(version, func(t *testing.T) {
			rec, _, _ := runWithVersions(t, version, version, Options{})
			if w := warningsOf(rec); len(w) != 0 {
				t.Fatalf("warnings = %+v, want none", w)
			}
		})
	}
}
