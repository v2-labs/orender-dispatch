package runner

import (
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

func warningsOf(rec *recorder) []*progress.WarningEvent {
	var out []*progress.WarningEvent
	for _, e := range rec.all() {
		if w, ok := e.(*progress.WarningEvent); ok {
			out = append(out, w)
		}
	}
	return out
}

func runWithVersions(t *testing.T, installed, bundle string, opts Options) (*recorder, string, Summary) {
	t.Helper()
	rig := newSchedRig(t, 1, nil)
	cfg := rig.r.cfg
	cfg.Installed, cfg.BundleVersion = installed, bundle
	if opts.Processes > 0 {
		cfg.Options = opts
	}
	var log strings.Builder
	cfg.Log = &log
	sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1"}))
	return rig.rec, log.String(), sum
}

func TestADifferingVersionWarnsOnceAndTheRunContinues(t *testing.T) {
	rec, log, sum := runWithVersions(t, "1.1.0", "1.0.0", Options{})
	warnings := warningsOf(rec)
	if len(warnings) != 1 {
		t.Fatalf("%d warnings, want 1: %+v", len(warnings), warnings)
	}
	w := warnings[0]
	if w.Code != progress.WarnVersionMismatch || w.Message != "installed openRender 1.1.0 differs from the bundle's 1.0.0" ||
		w.Details["installed"] != "1.1.0" || w.Details["manifest"] != "1.0.0" || len(w.Details) != 2 {
		t.Errorf("warning = %+v", w)
	}
	if n := strings.Count(log, "warning openrender_version_mismatch: installed openRender 1.1.0 differs from the bundle's 1.0.0\n"); n != 1 {
		t.Errorf("the run log holds the warning %d times:\n%s", n, log)
	}
	if sum.ExitCode != 0 || sum.Counts.Succeeded != 3 {
		t.Errorf("the run did not continue: %+v", sum)
	}
	// The warning comes right after the run's start, before any step.
	events := rec.all()
	if _, ok := events[0].(*progress.RunEvent); !ok {
		t.Fatalf("first event %T", events[0])
	}
	if _, ok := events[1].(*progress.WarningEvent); !ok {
		t.Errorf("second event is %T, want the warning", events[1])
	}
}

func TestEqualOrUnknownVersionsWarnOfNothing(t *testing.T) {
	tests := []struct{ name, installed, bundle string }{
		{"equal", "1.0.0", "1.0.0"},
		{"no installed version known", "", "1.0.0"},
		{"no bundle version known", "1.0.0", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec, log, _ := runWithVersions(t, tc.installed, tc.bundle, Options{})
			if w := warningsOf(rec); len(w) != 0 || strings.Contains(log, "warning") {
				t.Errorf("warnings %+v, log %q", w, log)
			}
		})
	}
}

func TestOversubscriptionWarnsOnce(t *testing.T) {
	rec, log, _ := runWithVersions(t, "1.0.0", "1.0.0", Options{Processes: 4, Threads: 4, Cores: 8, Oversubscribed: true})
	w := warningsOf(rec)
	if len(w) != 1 || w[0].Code != progress.WarnOversubscribed || w[0].Details["processes"] != "4" || w[0].Details["threads"] != "4" || w[0].Details["cores"] != "8" {
		t.Fatalf("warnings = %+v", w)
	}
	if want := "4 processes of 4 threads exceed the 8 cores"; !strings.Contains(w[0].Message, want) || !strings.Contains(log, w[0].Message) {
		t.Errorf("message %q, want it to say %q and reach the log", w[0].Message, want)
	}
}

func TestAVersionThatCannotBeReadWarnsOnceAndTheRunContinues(t *testing.T) {
	rig := newSchedRig(t, 1, nil)
	cfg := rig.r.cfg
	cfg.BundleVersion, cfg.VersionError = "1.0.0", `running "/x/orender -v": exit status 1`
	var log strings.Builder
	cfg.Log = &log
	sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1"}))
	w := warningsOf(rig.rec)
	if len(w) != 1 {
		t.Fatalf("%d warnings, want 1: %+v", len(w), w)
	}
	want := `could not read the openRender version: running "/x/orender -v": exit status 1`
	if w[0].Code != progress.WarnVersionUnreadable || w[0].Message != want || w[0].Details["cause"] != `running "/x/orender -v": exit status 1` || len(w[0].Details) != 1 {
		t.Errorf("warning = %+v", w[0])
	}
	if n := strings.Count(log.String(), "warning openrender_version_unreadable: "+want+"\n"); n != 1 {
		t.Errorf("the run log holds the warning %d times:\n%s", n, log.String())
	}
	if sum.ExitCode != 0 || sum.Counts.Succeeded != 3 {
		t.Errorf("the run did not continue: %+v", sum)
	}
}
