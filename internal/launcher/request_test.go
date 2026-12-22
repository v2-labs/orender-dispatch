package launcher

import (
	"reflect"
	"strings"
	"testing"
)

var renderArgs = []string{
	"--bundle", "/b", "--output", "/b/output", "--generated", "/b/generated",
	"--frame", "7", "--threads", "3", "--openrender-home", "/opt/openRender",
}

func without(args []string, name string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == name {
			i++ // the option's value
			continue
		}
		out = append(out, args[i])
	}
	return out
}

func TestParseRequestRender(t *testing.T) {
	got, err := ParseRequest(ModeRender, renderArgs)
	if err != nil {
		t.Fatal(err)
	}
	want := Request{Mode: ModeRender, BundleRoot: "/b", OutputDir: "/b/output", GeneratedDir: "/b/generated", Frame: 7, Threads: 3, OpenRenderHome: "/opt/openRender"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("request = %+v, want %+v", got, want)
	}
}

func TestParseRequestPreStepModesTakeNoOutputFrameOrThreads(t *testing.T) {
	for _, mode := range []Mode{ModeShaders, ModeTextures} {
		args := []string{"--bundle", "/b", "--generated", "/b/generated", "--openrender-home", "auto"}
		got, err := ParseRequest(mode, args)
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		want := Request{Mode: mode, BundleRoot: "/b", GeneratedDir: "/b/generated", OpenRenderHome: "auto"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: request = %+v, want %+v", mode, got, want)
		}
		// The options of render are unknown to them: a template mistake fails loudly.
		for _, extra := range [][]string{{"--output", "/b/output"}, {"--frame", "1"}, {"--threads", "2"}} {
			if _, err := ParseRequest(mode, append(append([]string{}, args...), extra...)); !IsUsage(err) {
				t.Errorf("%s %v: error = %v, want a usage error", mode, extra, err)
			}
		}
	}
}

func TestParseRequestEveryOptionIsRequired(t *testing.T) {
	tests := []struct {
		mode Mode
		args []string
		skip []string
	}{
		{ModeRender, renderArgs, []string{"--bundle", "--output", "--generated", "--frame", "--threads", "--openrender-home"}},
		{ModeShaders, []string{"--bundle", "/b", "--generated", "/b/generated", "--openrender-home", "auto"}, []string{"--bundle", "--generated", "--openrender-home"}},
		{ModeTextures, []string{"--bundle", "/b", "--generated", "/b/generated", "--openrender-home", "auto"}, []string{"--bundle", "--generated", "--openrender-home"}},
	}
	for _, tc := range tests {
		for _, missing := range tc.skip {
			_, err := ParseRequest(tc.mode, without(tc.args, missing))
			if !IsUsage(err) || !strings.Contains(err.Error(), missing) {
				t.Errorf("%s without %s: error = %v, want a usage error that names the option", tc.mode, missing, err)
			}
		}
	}
	// An option given empty is as good as missing.
	args := append(without(renderArgs, "--bundle"), "--bundle", "")
	if _, err := ParseRequest(ModeRender, args); !IsUsage(err) {
		t.Errorf("an empty --bundle: error = %v, want a usage error", err)
	}
}

func TestParseRequestNamesEverythingThatIsWrong(t *testing.T) {
	_, err := ParseRequest(ModeRender, []string{"--bundle", "/b"})
	if !IsUsage(err) {
		t.Fatalf("error = %v", err)
	}
	for _, name := range []string{"--output", "--generated", "--frame", "--threads", "--openrender-home"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error %q does not name %s", err, name)
		}
	}
}

func TestParseRequestRejectsBadNumbersAndStrayArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"a frame that is not a number", append(without(renderArgs, "--frame"), "--frame", "seven")},
		{"zero threads", append(without(renderArgs, "--threads"), "--threads", "0")},
		{"negative threads", append(without(renderArgs, "--threads"), "--threads", "-2")},
		{"an operand", append(append([]string{}, renderArgs...), "extra")},
		{"an unknown option", append(append([]string{}, renderArgs...), "--retries", "3")},
	} {
		if _, err := ParseRequest(ModeRender, tc.args); !IsUsage(err) {
			t.Errorf("%s: error = %v, want a usage error", tc.name, err)
		}
	}
	if _, err := ParseRequest("nonsense", renderArgs); !IsUsage(err) {
		t.Errorf("an unknown mode: error = %v", err)
	}
}

func TestParseRequestAllowsNegativeAndZeroFrames(t *testing.T) {
	for _, frame := range []string{"0", "-3"} {
		req, err := ParseRequest(ModeRender, append(without(renderArgs, "--frame"), "--frame", frame))
		if err != nil {
			t.Fatalf("frame %s: %v", frame, err)
		}
		if got := req.Frame; strings.TrimPrefix(frame, "-") != "0" && got >= 0 {
			t.Errorf("frame %s parsed as %d", frame, got)
		}
	}
}

func TestOpenRenderHomeAutoIsKept(t *testing.T) {
	req, err := ParseRequest(ModeRender, append(without(renderArgs, "--openrender-home"), "--openrender-home", HomeAuto))
	if err != nil || req.OpenRenderHome != HomeAuto {
		t.Fatalf("request %+v, error %v", req, err)
	}
}
