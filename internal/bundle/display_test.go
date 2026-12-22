package bundle

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

func TestExpandDisplayStubs(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		dtype     string
		frame     int
		haveFrame bool
		want      string
	}{
		{"frame number", "output/shot.#f.tif", "file", 7, true, "output/shot.7.tif"},
		{"frame number padded to the width", "output/shot.#4f.tif", "file", 7, true, "output/shot.0007.tif"},
		{"a frame wider than the width", "output/shot.#2f.tif", "file", 1234, true, "output/shot.1234.tif"},
		{"a width of three", "output/#3f", "file", 12, true, "output/012"},
		{"the display type", "output/shot.#d.tif", "openexr", 1, true, "output/shot.openexr.tif"},
		{"the process stubs are zero", "output/a.#p.#P.tif", "file", 1, true, "output/a.0.0.tif"},
		{"a doubled hash is one hash", "output/a##b.tif", "file", 1, true, "output/a#b.tif"},
		{"a leading plus is stripped", "+output/shot.#f.tif", "file", 3, true, "output/shot.3.tif"},
		{"no stub", "output/fixed.tif", "file", 3, true, "output/fixed.tif"},
		{"two stubs", "output/#d.#3f.tif", "file", 5, true, "output/file.005.tif"},
		{"the frame is not needed without #f", "output/fixed.#d", "file", 0, false, "output/fixed.file"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, problems := ExpandDisplay(tc.in, tc.dtype, tc.frame, tc.haveFrame)
			if len(problems) != 0 {
				t.Fatalf("ExpandDisplay reported %v, want no problem", problems)
			}
			if got != tc.want {
				t.Fatalf("ExpandDisplay(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExpandDisplayReportsTheStubsThatDiffer(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		haveFrame bool
		stub      string
	}{
		{"the sequence number", "output/a.#s.tif", true, "#s"},
		{"the running sequence number", "output/a.#n.tif", true, "#n"},
		{"the host name", "output/a.#h.tif", true, "#h"},
		{"a sequence number with a width", "output/a.#4s.tif", true, "#4s"},
		{"the frame in a RIB with no FrameBegin", "output/a.#4f.tif", false, "#4f"},
		{"a stub openRender does not know", "output/a.#x.tif", true, "#x"},
		{"a hash at the end", "output/a#", true, "#"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := ExpandDisplay(tc.in, "file", 1, tc.haveFrame)
			if len(problems) != 1 {
				t.Fatalf("ExpandDisplay reported %v, want exactly one problem", problems)
			}
			if problems[0].Stub != tc.stub {
				t.Fatalf("the problem names %q, want %q", problems[0].Stub, tc.stub)
			}
			if problems[0].Message == "" {
				t.Fatal("the problem has no message")
			}
		})
	}
}

func scan(t *testing.T, text string) []rib.Statement {
	t.Helper()
	statements, err := rib.Scan(strings.NewReader(text))
	if err != nil {
		t.Fatalf("rib.Scan: %v", err)
	}
	if len(statements) == 0 {
		t.Fatal("the scan found no statement")
	}
	return statements
}

func rules(findings []displayFinding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, f.Rule)
	}
	sort.Strings(out)
	return out
}

func TestDisplayOutputsOfASequence(t *testing.T) {
	statements := scan(t, `
Display "output/seq.#3f.tif" "file" "rgba"
FrameBegin 1
  Display "+output/extra.#f.tif" "file" "rgba"
FrameEnd
FrameBegin 2
FrameEnd
FrameBegin 5
  Display "output/own.#d.tif" "openexr" "rgba"
FrameEnd
`)
	outputs, findings := displayOutputs(plain("", statements), LayoutSequence, []int{1, 2, 5})
	if len(findings) != 0 {
		t.Fatalf("findings = %+v, want none", findings)
	}
	want := map[int][]string{
		1: {"output/seq.001.tif", "output/extra.1.tif"},
		2: {"output/seq.002.tif"},
		5: {"output/own.openexr.tif"},
	}
	if !reflect.DeepEqual(outputs, want) {
		t.Fatalf("outputs = %v, want %v", outputs, want)
	}
}

func TestDisplayOutputsOfASequenceWithNoFrameBeginUseTheRequestedFrames(t *testing.T) {
	statements := scan(t, `Display "output/seq.#3f.tif" "file" "rgba"`+"\nWorldBegin\nWorldEnd\n")
	outputs, findings := displayOutputs(plain("", statements), LayoutSequence, []int{1, 2})
	if len(findings) != 0 {
		t.Fatalf("findings = %+v, want none", findings)
	}
	want := map[int][]string{1: {"output/seq.001.tif"}, 2: {"output/seq.002.tif"}}
	if !reflect.DeepEqual(outputs, want) {
		t.Fatalf("outputs = %v, want %v", outputs, want)
	}
}

func TestDisplayOutputsOfAPerFrameFile(t *testing.T) {
	t.Run("with FrameBegin", func(t *testing.T) {
		statements := scan(t, "FrameBegin 4\nDisplay \"output/shot.#4f.tif\" \"file\" \"rgba\"\nFrameEnd\n")
		outputs, findings := displayOutputs(plain("", statements), LayoutPerFrame, []int{4})
		if len(findings) != 0 {
			t.Fatalf("findings = %+v, want none", findings)
		}
		if want := map[int][]string{4: {"output/shot.0004.tif"}}; !reflect.DeepEqual(outputs, want) {
			t.Fatalf("outputs = %v, want %v", outputs, want)
		}
	})
	t.Run("without FrameBegin and without #f", func(t *testing.T) {
		statements := scan(t, "Display \"output/fixed.tif\" \"file\" \"rgba\"\n")
		outputs, findings := displayOutputs(plain("", statements), LayoutPerFrame, []int{4})
		if len(findings) != 0 {
			t.Fatalf("findings = %+v, want none", findings)
		}
		if want := map[int][]string{4: {"output/fixed.tif"}}; !reflect.DeepEqual(outputs, want) {
			t.Fatalf("outputs = %v, want %v", outputs, want)
		}
	})
	t.Run("without FrameBegin and with #f", func(t *testing.T) {
		statements := scan(t, "Display \"output/shot.#4f.tif\" \"file\" \"rgba\"\n")
		_, findings := displayOutputs(plain("", statements), LayoutPerFrame, []int{4})
		if got := rules(findings); !reflect.DeepEqual(got, []string{RuleDisplayStub}) {
			t.Fatalf("rules = %v, want [display-stub]", got)
		}
		if findings[0].Line != 1 || !strings.Contains(findings[0].Statement, "Display") {
			t.Fatalf("the finding does not locate the statement: %+v", findings[0])
		}
	})
}

func TestDisplayOutputsFindings(t *testing.T) {
	tests := []struct {
		name   string
		rib    string
		layout string
		frames []int
		rules  []string
		output map[int][]string
	}{
		{"a stub that differs", "FrameBegin 1\nDisplay \"output/a.#h.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayStub}, nil},
		{"a framebuffer display", "FrameBegin 1\nDisplay \"screen\" \"framebuffer\" \"rgb\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayFramebuffer}, map[int][]string{1: {"screen"}}},
		{"a frame with no Display", "FrameBegin 1\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleNoDisplay}, map[int][]string{1: {"ri.tif"}}},
		{"a Display in one frame does not reach the next", "FrameBegin 1\nDisplay \"output/a.tif\" \"file\" \"rgba\"\nFrameEnd\nFrameBegin 2\nFrameEnd\n", LayoutSequence, []int{1, 2},
			[]string{RuleNoDisplay}, map[int][]string{1: {"output/a.tif"}, 2: {"ri.tif"}}},
		{"an absolute name", "FrameBegin 1\nDisplay \"/tmp/x.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayOutsideOutput}, map[int][]string{1: {"/tmp/x.tif"}}},
		{"a name beside output", "FrameBegin 1\nDisplay \"scene/x.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayOutsideOutput}, map[int][]string{1: {"scene/x.tif"}}},
		{"a name that leaves output with ..", "FrameBegin 1\nDisplay \"output/../x.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayOutsideOutput}, map[int][]string{1: {"output/../x.tif"}}},
		{"a plus display outside output", "FrameBegin 1\nDisplay \"output/a.tif\" \"file\" \"rgba\"\nDisplay \"+/tmp/b.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			[]string{RuleDisplayOutsideOutput}, map[int][]string{1: {"output/a.tif", "/tmp/b.tif"}}},
		{"a later Display without a plus replaces the earlier ones", "FrameBegin 1\nDisplay \"/tmp/a.tif\" \"file\" \"rgba\"\nDisplay \"output/b.tif\" \"file\" \"rgba\"\nFrameEnd\n", LayoutSequence, []int{1},
			nil, map[int][]string{1: {"output/b.tif"}}},
		{"one Display outside every block is reported once for all frames", "Display \"/tmp/a.tif\" \"file\" \"rgba\"\nFrameBegin 1\nFrameEnd\nFrameBegin 2\nFrameEnd\n", LayoutSequence, []int{1, 2},
			[]string{RuleDisplayOutsideOutput}, map[int][]string{1: {"/tmp/a.tif"}, 2: {"/tmp/a.tif"}}},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outputs, findings := displayOutputs(plain("", scan(t, tc.rib)), tc.layout, tc.frames)
			if got := rules(findings); !reflect.DeepEqual(got, tc.rules) {
				t.Fatalf("rules = %v, want %v (%+v)", got, tc.rules, findings)
			}
			if tc.output != nil && !reflect.DeepEqual(outputs, tc.output) {
				t.Fatalf("outputs = %v, want %v", outputs, tc.output)
			}
			for _, f := range findings {
				if f.Message == "" {
					t.Errorf("a finding has no message: %+v", f)
				}
			}
		})
	}
}

func TestFrameNumbersListsTheFrameBeginBlocks(t *testing.T) {
	got := frameNumbers(plain("", scan(t, "FrameBegin 3\nFrameEnd\nFrameBegin 1\nFrameEnd\nFrameBegin 3\nFrameEnd\n")))
	if want := []int{1, 3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("frameNumbers = %v, want %v", got, want)
	}
	if got := frameNumbers(plain("", scan(t, "WorldBegin\nWorldEnd\n"))); len(got) != 0 {
		t.Fatalf("frameNumbers of a RIB with no FrameBegin = %v, want none", got)
	}
}
