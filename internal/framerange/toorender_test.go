package framerange

import (
	"strings"
	"testing"
)

func TestToOrender(t *testing.T) {
	tests := []struct {
		expr string
		want string
	}{
		{"5", "5"},
		{"1-10", "1:10"},
		{"1-10:2", "1:2:10"},
		{" 3-7 ", "3:7"},
		{"4-4", "4:4"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.expr, func(t *testing.T) {
			got, err := ToOrender(tc.expr)
			if err != nil {
				t.Fatalf("ToOrender(%q) returned error: %v", tc.expr, err)
			}
			if got != tc.want {
				t.Fatalf("ToOrender(%q) = %q, want %q", tc.expr, got, tc.want)
			}
		})
	}
}

func TestToOrenderRejects(t *testing.T) {
	tests := []struct {
		name   string
		expr   string
		reason string
	}{
		{"empty", "", "empty"},
		{"non-integer", "a-b", "integer"},
		{"decimal", "1.5", "integer"},
		{"comma list", "1,3", "list"},
		{"zero step", "1-10:0", "step"},
		{"negative step", "10-1:-1", "step"},
		{"start above end", "10-1", "greater"},
		{"missing end", "1-", "integer"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ToOrender(tc.expr)
			if err == nil {
				t.Fatalf("ToOrender(%q) = %q, want an error", tc.expr, got)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("ToOrender(%q) error %q does not contain %q", tc.expr, err, tc.reason)
			}
		})
	}
}
