package cli_test

import (
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// A zero typed for --processes or --threads is a value below the minimum of 1, not "not given"
// (data-model Options.Processes and Options.Threads).
func TestRunAndResumeRefuseAZeroOfProcessesOrThreadsNamingTheOption(t *testing.T) {
	tests := []struct {
		name string
		args []string
		say  string
	}{
		{"--processes 0", []string{"--processes", "0"}, "--processes"},
		{"--threads 0", []string{"--threads", "0"}, "--threads"},
		{"--processes=0", []string{"--processes=0"}, "--processes"},
		{"--threads -1", []string{"--threads", "-1"}, "--threads"},
	}
	for _, command := range []string{"run", "resume"} {
		for _, tc := range tests {
			t.Run(command+" "+tc.name, func(t *testing.T) {
				r := newRunRig(t, "bundle", okScript(), nil)
				args := append(append([]string{}, tc.args...), "--openrender-home", r.home, r.dir)
				got := r.cmd(t, command, args...)
				if got.code != 2 || !strings.Contains(got.stderr, tc.say) || got.stdout != "" {
					t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2 naming %s", got.code, got.stdout, got.stderr, tc.say)
				}
				if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
					t.Errorf("%d tools started before the usage error", n)
				}
			})
		}
	}
}
