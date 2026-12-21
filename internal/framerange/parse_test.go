package framerange

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want List
	}{
		{"single frame", "5", List{5}},
		{"range", "1-4", List{1, 2, 3, 4}},
		{"range with step", "1-9:2", List{1, 3, 5, 7, 9}},
		{"step that does not reach the end", "1-10:4", List{1, 5, 9}},
		{"negative step counts down", "10-1:-3", List{1, 4, 7, 10}},
		{"comma list", "1,3,5", List{1, 3, 5}},
		{"spaces around elements", " 1-3 , 7 ,10-12:2 ", List{1, 2, 3, 7, 10, 12}},
		{"elements out of order are sorted", "10,1-2", List{1, 2, 10}},
		{"negative numbers", "-3--1", List{-3, -2, -1}},
		{"single frame range", "4-4", List{4}},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.expr)
			if err != nil {
				t.Fatalf("Parse(%q) returned error: %v", tc.expr, err)
			}
			if len(got) == 0 {
				t.Fatalf("Parse(%q) returned no frames", tc.expr)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Parse(%q) = %v, want %v", tc.expr, got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name   string
		expr   string
		reason string // substring that names the offending element
	}{
		{"empty", "", "empty"},
		{"blank", "   ", "empty"},
		{"non-integer", "1,abc", `"abc"`},
		{"decimal", "1.5", `"1.5"`},
		{"step zero", "1-9:0", `"1-9:0"`},
		{"overlap", "1-5,4-8", `"4-8"`},
		{"duplicate", "3,3", `"3"`},
		{"trailing comma", "1-3,", "empty"},
		{"leading comma", ",1-3", "empty"},
		{"empty element in the middle", "1,,3", "empty"},
		{"positive step with start above end", "9-1:2", `"9-1:2"`},
		{"negative step with start below end", "1-9:-2", `"1-9:-2"`},
		{"missing step value", "1-9:", `"1-9:"`},
		{"too many parts", "1-2-3", `"1-2-3"`},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.expr)
			if err == nil {
				t.Fatalf("Parse(%q) = %v, want an error", tc.expr, got)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("Parse(%q) error %q does not contain %q", tc.expr, err, tc.reason)
			}
		})
	}
}

func TestCanonical(t *testing.T) {
	tests := []struct {
		name string
		list List
		want string
	}{
		{"single", List{7}, "7"},
		{"consecutive", List{1, 2, 3, 4}, "1-4"},
		{"two consecutive", List{1, 2}, "1-2"},
		{"stepped", List{1, 3, 5, 7, 9}, "1-9:2"},
		{"two apart", List{1, 3}, "1,3"},
		{"run then single", List{1, 2, 3, 10}, "1-3,10"},
		{"two runs", List{1, 2, 3, 10, 12, 14}, "1-3,10-14:2"},
		{"negative numbers", List{-3, -2, -1}, "-3--1"},
		{"unsorted input is sorted", List{3, 1, 2}, "1-3"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Canonical(tc.list)
			if got == "" {
				t.Fatalf("Canonical(%v) is empty", tc.list)
			}
			if got != tc.want {
				t.Fatalf("Canonical(%v) = %q, want %q", tc.list, got, tc.want)
			}
		})
	}
}

func TestCanonicalRoundTrip(t *testing.T) {
	exprs := []string{"1-9:2", "1-3,10", "5", "10-1:-3", "1,3,5-7,20-40:5"}
	for _, expr := range exprs {
		list, err := Parse(expr)
		if err != nil || len(list) == 0 {
			t.Fatalf("Parse(%q) = %v, %v", expr, list, err)
		}
		again, err := Parse(Canonical(list))
		if err != nil {
			t.Fatalf("Parse(Canonical(%q)) error: %v", expr, err)
		}
		if !reflect.DeepEqual(again, list) {
			t.Fatalf("round trip of %q: got %v, want %v", expr, again, list)
		}
	}
}
