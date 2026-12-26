package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A zero typed for bundle collect's --threads is a value below the minimum of 1, not "not given",
// as it is for run, resume and launch (contracts/cli.md bundle collect); leaving the option out
// still means the template default of 2.
func TestBundleCollectRefusesAThreadsBelowOneNamingTheOption(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"--threads 0", []string{"--threads", "0"}},
		{"--threads=0", []string{"--threads=0"}},
		{"--threads -1", []string{"--threads", "-1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "b1")
			r := runMain(t, "t", collectArgs(t, out, tc.args...)...)
			if r.code != ExitUsage || !strings.Contains(r.err, "--threads") || r.stdout != "" {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2 naming --threads", r.code, r.stdout, r.err)
			}
			if _, err := os.Stat(out); err == nil {
				t.Error("collect created the bundle root before the usage error")
			}
		})
	}
}

func TestBundleCollectKeepsTheThreadsDefaultWhenTheOptionIsLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want float64
	}{
		{"left out", nil, 2},
		{"given", []string{"--threads", "3"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := collected(t, tc.args...)
			data, err := os.ReadFile(filepath.Join(out, "parameter_values.json"))
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				ParameterValues []struct {
					Name  string `json:"name"`
					Value any    `json:"value"`
				} `json:"parameterValues"`
			}
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatalf("parameter_values.json is not JSON: %v\n%s", err, data)
			}
			for _, v := range file.ParameterValues {
				if v.Name == "ThreadsPerTask" {
					if v.Value != tc.want {
						t.Errorf("ThreadsPerTask = %v, want %v", v.Value, tc.want)
					}
					return
				}
			}
			t.Errorf("parameter_values.json has no ThreadsPerTask: %s", data)
		})
	}
}
