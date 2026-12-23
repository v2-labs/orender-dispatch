package pathmap

import (
	"strings"
	"testing"
)

func posix(source, destination string) Rule {
	return Rule{SourcePathFormat: FormatPOSIX, SourcePath: source, DestinationPath: destination}
}

// TestMapFollowsTheContractTable is the table of contracts/path-mapping.md, copied by hand.
func TestMapFollowsTheContractTable(t *testing.T) {
	render := posix("/Volumes/render", "/mnt/render")
	tests := []struct {
		name  string
		rules []Rule
		value string
		want  string
	}{
		{"a path below the source", []Rule{render}, "/Volumes/render/job/scene", "/mnt/render/job/scene"},
		{"a path equal to the source", []Rule{render}, "/Volumes/render", "/mnt/render"},
		{"a trailing separator is kept", []Rule{render}, "/Volumes/render/", "/mnt/render/"},
		{"repeated separators do not matter", []Rule{render}, "/Volumes//render///job", "/mnt/render/job"},
		{"render2 does not match render", []Rule{render}, "/Volumes/render2/job", "/Volumes/render2/job"},
		{"no rule applies", []Rule{render}, "/other/job", "/other/job"},
		{"the rule with the most components wins", []Rule{render, posix("/Volumes/render/shows/a", "/srv/a")}, "/Volumes/render/shows/a/x", "/srv/a/x"},
		{"the most components win whatever the order", []Rule{posix("/Volumes/render/shows/a", "/srv/a"), render}, "/Volumes/render/shows/a/x", "/srv/a/x"},
		{"the last of equal rules wins", []Rule{posix("/a", "/x"), posix("/a", "/y")}, "/a/b", "/y/b"},
		{"a WINDOWS rule never matches", []Rule{{SourcePathFormat: FormatWindows, SourcePath: `C:\render`, DestinationPath: "/mnt/render"}}, "/Volumes/render/x", "/Volumes/render/x"},
		// Beyond the table, each a consequence of the rules of "Matching".
		{"a trailing separator below the source is kept", []Rule{render}, "/Volumes/render/job/", "/mnt/render/job/"},
		{"components are compared case-sensitively", []Rule{render}, "/volumes/render/job", "/volumes/render/job"},
		{"the source's own trailing and repeated separators do not matter", []Rule{posix("/Volumes//render/", "/mnt/render")}, "/Volumes/render/job", "/mnt/render/job"},
		{"the destination's trailing separator is not doubled", []Rule{posix("/Volumes/render", "/mnt/render/")}, "/Volumes/render/job", "/mnt/render/job"},
		{"a source of / matches every absolute path", []Rule{posix("/", "/mnt")}, "/x/y", "/mnt/x/y"},
		{"a destination of / drops the source", []Rule{posix("/Volumes/render", "/")}, "/Volumes/render/job", "/job"},
		{"a relative value is never matched", []Rule{posix("/a", "/x")}, "a/b", "a/b"},
		{"the empty value is unchanged", []Rule{posix("/", "/x")}, "", ""},
		{"a WINDOWS rule does not hide a POSIX one", []Rule{posix("/a", "/x"), {SourcePathFormat: FormatWindows, SourcePath: "/a/b", DestinationPath: "/z"}}, "/a/b", "/x/b"},
		{"a name that only begins like a component", []Rule{posix("/a/b", "/x")}, "/a/bc", "/a/bc"},
		{"a source longer than the value", []Rule{posix("/a/b/c", "/x")}, "/a/b", "/a/b"},
		{"non-ASCII components are compared byte for byte", []Rule{posix("/Volumes/é", "/mnt/é")}, "/Volumes/é/x", "/mnt/é/x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rules := &Rules{Version: Version, Rules: tc.rules}
			got, rule := rules.Map(tc.value)
			if got != tc.want {
				t.Errorf("Map(%q) = %q, want %q", tc.value, got, tc.want)
			}
			if (got != tc.value) != (rule != nil) {
				t.Errorf("Map(%q) changed the value (%v) but returned the rule %+v", tc.value, got != tc.value, rule)
			}
		})
	}
}

func TestMapReturnsTheRuleThatMatched(t *testing.T) {
	rules := &Rules{Version: Version, Rules: []Rule{posix("/a", "/x"), posix("/a/b", "/y"), posix("/a/b", "/z")}}
	_, rule := rules.Map("/a/b/c")
	if rule == nil || rule.DestinationPath != "/z" {
		t.Errorf("the rule = %+v, want the last of the equal ones, destination /z", rule)
	}
}

func TestMapOfNoRulesChangesNothing(t *testing.T) {
	for _, rules := range []*Rules{nil, {}, {Version: Version}} {
		if got, rule := rules.Map("/a/b"); got != "/a/b" || rule != nil {
			t.Errorf("Map with %+v = %q, %+v", rules, got, rule)
		}
	}
}

func TestParseReadsTheDocument(t *testing.T) {
	doc := `{
  "version": "pathmapping-1.0",
  "path_mapping_rules": [
    { "source_path_format": "POSIX", "source_path": "/Volumes/render", "destination_path": "/mnt/render" },
    { "source_path_format": "POSIX", "source_path": "/Volumes/render/shows/a", "destination_path": "/srv/a" },
    { "source_path_format": "WINDOWS", "source_path": "C:\\render", "destination_path": "/mnt/render" }
  ]
}`
	rules, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []Rule{posix("/Volumes/render", "/mnt/render"), posix("/Volumes/render/shows/a", "/srv/a"), {SourcePathFormat: FormatWindows, SourcePath: `C:\render`, DestinationPath: "/mnt/render"}}
	if rules.Version != "pathmapping-1.0" || len(rules.Rules) != 3 {
		t.Fatalf("rules = %+v", rules)
	}
	for i, w := range want {
		if rules.Rules[i] != w {
			t.Errorf("rule %d = %+v, want %+v", i, rules.Rules[i], w)
		}
	}
	if got, _ := rules.Map("/Volumes/render/shows/a/x"); got != "/srv/a/x" {
		t.Errorf("a parsed document maps to %q", got)
	}
}

func TestParseAcceptsAnEmptyRuleList(t *testing.T) {
	rules, err := Parse([]byte(`{"version":"pathmapping-1.0","path_mapping_rules":[]}`))
	if err != nil || len(rules.Rules) != 0 {
		t.Errorf("Parse = %+v, %v", rules, err)
	}
}

func TestParseRefusesWhatTheContractRefuses(t *testing.T) {
	const head = `{"version":"pathmapping-1.0","path_mapping_rules":[`
	good := `{"source_path_format":"POSIX","source_path":"/a","destination_path":"/b"}`
	tests := []struct {
		name string
		doc  string
		want []string // every one must appear in the error
	}{
		{"a version other than pathmapping-1.0", `{"version":"pathmapping-2.0","path_mapping_rules":[` + good + `]}`, []string{"version", "pathmapping-2.0"}},
		{"no version", `{"path_mapping_rules":[` + good + `]}`, []string{"version"}},
		{"a relative source", head + `{"source_path_format":"POSIX","source_path":"render/x","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path", "absolute"}},
		{"an empty source", head + `{"source_path_format":"POSIX","source_path":"","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path"}},
		{"an empty destination", head + `{"source_path_format":"POSIX","source_path":"/a","destination_path":""}]}`, []string{"path_mapping_rules[0]", "destination_path"}},
		{"a missing destination", head + `{"source_path_format":"POSIX","source_path":"/a"}]}`, []string{"path_mapping_rules[0]", "destination_path"}},
		{"the URI format", head + `{"source_path_format":"URI","source_path":"/a","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "URI", "EXPR"}},
		{"an unknown format", head + `{"source_path_format":"MAC","source_path":"/a","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path_format", "MAC"}},
		{"a format in another case", head + `{"source_path_format":"posix","source_path":"/a","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path_format"}},
		{"no format", head + `{"source_path":"/a","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path_format"}},
		{"the index of the second rule", head + good + `,{"source_path_format":"POSIX","source_path":"x","destination_path":"/b"}]}`, []string{"path_mapping_rules[1]", "source_path"}},
		{"the index of the third rule", head + good + `,` + good + `,{"source_path_format":"POSIX","source_path":"/a","destination_path":""}]}`, []string{"path_mapping_rules[2]", "destination_path"}},
		{"a relative WINDOWS source", head + `{"source_path_format":"WINDOWS","source_path":"render\\x","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "source_path", "absolute"}},
		{"not JSON", `version: pathmapping-1.0`, []string{"JSON"}},
		{"an empty file", ``, []string{"JSON"}},
		{"a rule that is not an object", head + `"/a"]}`, []string{"path_mapping_rules"}},
		{"data after the document", `{"version":"pathmapping-1.0","path_mapping_rules":[]} {}`, []string{"JSON"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rules, err := Parse([]byte(tc.doc))
			if err == nil {
				t.Fatalf("Parse accepted %s as %+v", tc.doc, rules)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func TestParseAcceptsAWindowsRuleWithAnAbsoluteSource(t *testing.T) {
	for _, source := range []string{`C:\render`, `c:/render`, `\\server\share\render`, `/render`} {
		doc := `{"version":"pathmapping-1.0","path_mapping_rules":[{"source_path_format":"WINDOWS","source_path":` + quote(source) + `,"destination_path":"/mnt"}]}`
		if _, err := Parse([]byte(doc)); err != nil {
			t.Errorf("Parse refused the WINDOWS source %q: %v", source, err)
		}
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestWindowsRulesAreListedByIndex(t *testing.T) {
	rules := &Rules{Version: Version, Rules: []Rule{
		posix("/a", "/x"), {SourcePathFormat: FormatWindows, SourcePath: `C:\a`, DestinationPath: "/y"}, posix("/b", "/z"), {SourcePathFormat: FormatWindows, SourcePath: `D:\b`, DestinationPath: "/w"},
	}}
	got := rules.WindowsRules()
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Errorf("WindowsRules = %v, want [1 3]", got)
	}
	if n := (*Rules)(nil).WindowsRules(); len(n) != 0 {
		t.Errorf("WindowsRules of nil = %v", n)
	}
}
