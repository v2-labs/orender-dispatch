package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every --json output is written as it is: no <, > or & becomes \u003c, \u003e or \u0026.
func TestJSONOutputDoesNotEscapeHTMLCharacters(t *testing.T) {
	const name = "a<b>&c"
	out := collected(t, "--name", name)
	extra := filepath.Join(out, "scene", "x&y.rib")
	if err := os.WriteFile(extra, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"bundle", "show", "--json", out}, name},
		{[]string{"bundle", "verify", "--json", out}, "scene/x&y.rib"},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args[:2], " "), func(t *testing.T) {
			r := runMain(t, "t", tc.args...)
			if !strings.Contains(r.stdout, tc.want) || strings.Contains(r.stdout, `\u00`) {
				t.Fatalf("code %d, stdout does not hold %q unescaped:\n%s", r.code, tc.want, r.stdout)
			}
		})
	}
}
