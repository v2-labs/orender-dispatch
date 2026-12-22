package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOutcomeKindsMapToTheirExitCodes(t *testing.T) {
	tests := []struct {
		kind Kind
		want int
	}{
		{KindOK, 0}, {KindExit1, 21}, {KindExit255, 22}, {KindExitOther, 23}, {KindSignal, 24},
		{KindMissingOutput, 25}, {KindEmptyOutput, 26}, {KindNotFound, 20}, {KindConfig, 3}, {KindCancelled, 27},
	}
	for _, tc := range tests {
		if got := (Outcome{Kind: tc.kind}).Code(); got != tc.want {
			t.Errorf("%s: code %d, want %d", tc.kind, got, tc.want)
		}
	}
	// The codes of the contract, hand-copied.
	for name, got := range map[string]int{"OK": ExitOK, "Usage": ExitUsage, "Config": ExitConfig, "NotFound": ExitNotFound, "Exit1": ExitExit1,
		"Exit255": ExitExit255, "ExitOther": ExitExitOther, "Signal": ExitSignal, "MissingOutput": ExitMissingOutput, "EmptyOutput": ExitEmptyOutput, "Cancelled": ExitCancelled} {
		want := map[string]int{"OK": 0, "Usage": 2, "Config": 3, "NotFound": 20, "Exit1": 21, "Exit255": 22, "ExitOther": 23, "Signal": 24, "MissingOutput": 25, "EmptyOutput": 26, "Cancelled": 27}[name]
		if got != want {
			t.Errorf("Exit%s = %d, want %d", name, got, want)
		}
	}
	if code := (Outcome{Kind: "nonsense"}).Code(); code == ExitOK {
		t.Error("an unknown kind must not be success")
	}
}

// outputs makes a directory holding the named files with the given contents.
func outputs(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestJudgeOrder(t *testing.T) {
	exited := func(code int) ExecResult { return ExecResult{Exited: true, ExitCode: code} }
	killed := ExecResult{Signal: "SIGSEGV"}
	good := outputs(t, map[string]string{"output/a.tif": "image"})
	missing := outputs(t, nil)
	empty := outputs(t, map[string]string{"output/a.tif": ""})
	expected := []string{"output/a.tif"}
	tests := []struct {
		name      string
		dir       string
		res       ExecResult
		cancelled bool
		want      Kind
	}{
		{"success", good, exited(0), false, KindOK},
		{"cancelled beats a signal", missing, killed, true, KindCancelled},
		{"cancelled beats a failure", missing, exited(1), true, KindCancelled},
		{"cancelled beats success", good, exited(0), true, KindCancelled},
		{"a signal beats the missing output", missing, killed, false, KindSignal},
		{"exit 1", good, exited(1), false, KindExit1},
		{"exit 255", good, exited(255), false, KindExit255},
		{"another status", good, exited(2), false, KindExitOther},
		{"another status, 127", good, exited(127), false, KindExitOther},
		{"a failure beats the missing output", missing, exited(1), false, KindExit1},
		{"a failure beats the empty output", empty, exited(255), false, KindExit255},
		{"exit 0 and a missing output", missing, exited(0), false, KindMissingOutput},
		{"exit 0 and an empty output", empty, exited(0), false, KindEmptyOutput},
	}
	for _, tc := range tests {
		got := Judge(tc.dir, tc.res, tc.cancelled, expected)
		if got.Kind != tc.want {
			t.Errorf("%s: kind %s, want %s", tc.name, got.Kind, tc.want)
		}
	}
}

func TestJudgeRecordsTheFacts(t *testing.T) {
	dir := outputs(t, map[string]string{"output/ok.tif": "x", "output/zero.tif": ""})
	got := Judge(dir, ExecResult{Exited: true, ExitCode: 3}, false, nil)
	if got.Kind != KindExitOther || got.ExitCode != 3 {
		t.Errorf("outcome = %+v", got)
	}
	got = Judge(dir, ExecResult{Signal: "SIGKILL"}, false, nil)
	if got.Kind != KindSignal || got.Signal != "SIGKILL" {
		t.Errorf("outcome = %+v", got)
	}
	got = Judge(dir, ExecResult{Exited: true}, false, []string{"output/ok.tif", "output/gone1.tif", "output/zero.tif", "output/gone2.tif"})
	if got.Kind != KindMissingOutput || !slices.Equal(got.Missing, []string{"output/gone1.tif", "output/gone2.tif"}) {
		t.Errorf("outcome = %+v, want both missing files, in order", got)
	}
	got = Judge(dir, ExecResult{Exited: true}, false, []string{"output/ok.tif", "output/zero.tif"})
	if got.Kind != KindEmptyOutput || !slices.Equal(got.Empty, []string{"output/zero.tif"}) {
		t.Errorf("outcome = %+v", got)
	}
}

func TestJudgeAnOutputThatIsADirectoryIsNotAnOutput(t *testing.T) {
	dir := outputs(t, nil)
	if err := os.MkdirAll(filepath.Join(dir, "output/a.tif"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Judge(dir, ExecResult{Exited: true}, false, []string{"output/a.tif"}); got.Kind == KindOK {
		t.Errorf("a directory was accepted as an output: %+v", got)
	}
}

func TestOutcomeLine(t *testing.T) {
	tests := []struct {
		outcome Outcome
		want    []string
	}{
		{Outcome{Kind: KindOK, Subject: "frame 4"}, []string{"orender-dispatch launch: ok", "frame 4"}},
		{Outcome{Kind: KindExit1, ExitCode: 1, Subject: "frame 4"}, []string{"orender-dispatch launch: exit-1", "frame 4", "1"}},
		{Outcome{Kind: KindExitOther, ExitCode: 9, Subject: "frame 4"}, []string{"orender-dispatch launch: exit-other", "9"}},
		{Outcome{Kind: KindSignal, Signal: "SIGSEGV", Subject: "frame 4"}, []string{"orender-dispatch launch: signal", "SIGSEGV", "frame 4"}},
		{Outcome{Kind: KindMissingOutput, Missing: []string{"output/a.tif", "output/b.tif"}, Subject: "frame 4"}, []string{"orender-dispatch launch: missing-output", "output/a.tif", "frame 4"}},
		{Outcome{Kind: KindEmptyOutput, Empty: []string{"output/z.tif"}, Subject: "frame 4"}, []string{"orender-dispatch launch: empty-output", "output/z.tif"}},
		{Outcome{Kind: KindNotFound, Detail: "orender not found: searched a, b, c"}, []string{"orender-dispatch launch: not-found", "searched a, b, c"}},
		{Outcome{Kind: KindConfig, Detail: "the manifest is unreadable"}, []string{"orender-dispatch launch: config", "the manifest is unreadable"}},
		{Outcome{Kind: KindCancelled, Subject: "frame 4"}, []string{"orender-dispatch launch: cancelled"}},
	}
	for _, tc := range tests {
		line := tc.outcome.Line()
		if strings.Contains(line, "\n") {
			t.Errorf("%s: the line spans lines: %q", tc.outcome.Kind, line)
		}
		for _, part := range tc.want {
			if !strings.Contains(line, part) {
				t.Errorf("%s: the line %q lacks %q", tc.outcome.Kind, line, part)
			}
		}
	}
}
