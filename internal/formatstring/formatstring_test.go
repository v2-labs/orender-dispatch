package formatstring

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestReferences(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []Reference
	}{
		{"param", "{{Param.BundleRoot}}", []Reference{{ScopeParam, "BundleRoot", 0, 20}}},
		{"raw param", "{{RawParam.X}}", []Reference{{ScopeRawParam, "X", 0, 14}}},
		{"task param", "{{Task.Param.Frame}}", []Reference{{ScopeTaskParam, "Frame", 0, 20}}},
		{"task raw param", "{{Task.RawParam.Frame}}", []Reference{{ScopeTaskRawParam, "Frame", 0, 23}}},
		{"session", "{{Session.WorkingDirectory}}", []Reference{{ScopeSession, "WorkingDirectory", 0, 28}}},
		{"two in text", "a {{Param.A}}/{{Param.B}} z", []Reference{
			{ScopeParam, "A", 2, 13},
			{ScopeParam, "B", 14, 25},
		}},
		{"spaces inside the braces", "{{ Param.A }}", []Reference{{ScopeParam, "A", 0, 13}}},
		{"underscore and digits in a name", "{{Param._a1}}", []Reference{{ScopeParam, "_a1", 0, 13}}},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := References(tc.text)
			if err != nil {
				t.Fatalf("References(%q) error: %v", tc.text, err)
			}
			if len(got) == 0 {
				t.Fatalf("References(%q) found no reference", tc.text)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("References(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
		})
	}
}

func TestReferencesInTextWithoutAny(t *testing.T) {
	for _, text := range []string{"", "plain", "single { brace }", "a } b"} {
		got, err := References(text)
		if err != nil {
			t.Fatalf("References(%q) error: %v", text, err)
		}
		if len(got) != 0 {
			t.Fatalf("References(%q) = %+v, want none", text, got)
		}
	}
}

func TestReferencesErrors(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		offset int
		reason string
	}{
		{"unclosed", "ab {{Param.X", 3, "unclosed"},
		{"empty name", "{{Param.}}", 0, "empty"},
		{"empty expression", "x {{}}", 2, "empty"},
		{"unknown scope", "ok {{Frobnicate.X}}", 3, "scope"},
		{"scope without a dot", "{{Param}}", 0, "scope"},
		{"bad name", "{{Param.a-b}}", 0, "name"},
		{"second one is bad", "{{Param.A}} {{Task.Foo.X}}", 12, "scope"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := References(tc.text)
			if err == nil {
				t.Fatalf("References(%q) = %+v, want an error", tc.text, got)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("error %q does not contain %q", err, tc.reason)
			}
			if want := fmt.Sprintf("offset %d", tc.offset); !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %q", err, want)
			}
		})
	}
}

type mapLookup map[string]string

func (m mapLookup) Value(ref Reference) (string, error) {
	value, ok := m[string(ref.Scope)+"."+ref.Name]
	if !ok {
		return "", errors.New("no such value")
	}
	return value, nil
}

func TestResolve(t *testing.T) {
	lookup := mapLookup{"Param.A": "alpha", "Param.B": "beta", "Task.Param.Frame": "7", "RawParam.A": "RAW"}
	tests := []struct {
		text string
		want string
	}{
		{"{{Param.A}}", "alpha"},
		{"x/{{Param.A}}/{{Param.B}}.{{Task.Param.Frame}}", "x/alpha/beta.7"},
		{"{{RawParam.A}} and {{Param.A}}", "RAW and alpha"},
		{"no references here", "no references here"},
		{"", ""},
		{"a { b } c", "a { b } c"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		got, err := Resolve(tc.text, lookup)
		if err != nil {
			t.Fatalf("Resolve(%q) error: %v", tc.text, err)
		}
		if got != tc.want {
			t.Fatalf("Resolve(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestResolveErrors(t *testing.T) {
	lookup := mapLookup{"Param.A": "alpha"}
	if _, err := Resolve("{{Param.Missing}}", lookup); err == nil || !strings.Contains(err.Error(), "offset 0") {
		t.Fatalf("a failed lookup must be an error that names the offset, got %v", err)
	}
	if _, err := Resolve("{{Param.A", lookup); err == nil || !strings.Contains(err.Error(), "unclosed") {
		t.Fatalf("a syntax error must be reported, got %v", err)
	}
}
