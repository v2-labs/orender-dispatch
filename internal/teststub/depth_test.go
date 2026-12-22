package teststub

import (
	"strconv"
	"testing"
)

// envOf returns a getenv and a setenv over one map.
func envOf(values map[string]string) (func(string) string, func(string, string) error) {
	return func(k string) string { return values[k] },
		func(k, v string) error { values[k] = v; return nil }
}

func TestDispatchCountsAndLimitsTheStubChain(t *testing.T) {
	tests := []struct {
		name        string
		argv0       string
		depth       string
		wantHandled bool
		wantCode    int
		wantRan     bool
		wantDepth   string
	}{
		{"a stub at depth 0 runs and raises the depth to 1", "/x/orender", "", true, 4, true, "1"},
		{"a stub at depth 3 raises it to 4", "/x/orender-dispatch", "3", true, 4, true, "4"},
		{"a stub at the limit is refused", "/x/orender", strconv.Itoa(maxDepth), true, exitRecursion, false, strconv.Itoa(maxDepth)},
		{"the test binary run by a stub is refused", "/x/launcher.test", "1", true, exitRecursion, false, "1"},
		{"the test binary run by a test is not handled", "/x/launcher.test", "", false, 0, false, ""},
		{"a tool with no main still exits 70 at depth 0", "/x/otexmake", "", true, exitNoMain, false, ""},
	}
	if len(tests) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.depth != "" {
				env[EnvDepth] = tc.depth
			}
			getenv, setenv := envOf(env)
			ran := false
			mains := map[string]func([]string) int{
				"orender":          func([]string) int { ran = true; return 4 },
				"orender-dispatch": func([]string) int { ran = true; return 4 },
			}
			handled, code := dispatchAs(tc.argv0, mains, getenv, setenv)
			if handled != tc.wantHandled || code != tc.wantCode || ran != tc.wantRan || env[EnvDepth] != tc.wantDepth {
				t.Errorf("handled=%v code=%d ran=%v depth=%q, want handled=%v code=%d ran=%v depth=%q",
					handled, code, ran, env[EnvDepth], tc.wantHandled, tc.wantCode, tc.wantRan, tc.wantDepth)
			}
		})
	}
}
