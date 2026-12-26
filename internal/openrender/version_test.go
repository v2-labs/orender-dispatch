package openrender

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	output  string
	err     error
	calls   int
	argv    []string
	timeout time.Duration
}

func (f *fakeRunner) Output(_ context.Context, argv []string, timeout time.Duration) ([]byte, error) {
	f.calls++
	f.argv, f.timeout = argv, timeout
	return []byte(f.output), f.err
}

const banner = "orender - A RenderMan CLI Renderer\n"

func TestProbeVersion(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   string
	}{
		{"release", banner + "openRender - Open Rendering Tools 1.2.3 (Adheres to the RenderMan Standard)\n", "1.2.3"},
		{"pre-release marker", banner + "openRender - Open Rendering Tools 1.0.0-dev.4 (Adheres to the RenderMan Standard)\n", "1.0.0-dev.4"},
		{"crlf line ends", "orender - A RenderMan CLI Renderer\r\nPixie - Open Rendering Tools 2.0.0 (Adheres)\r\n", "2.0.0"},
		{"no final newline", banner + "x - Open Rendering Tools 3.1.0 (Adheres to the RenderMan Standard)", "3.1.0"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := &fakeRunner{output: tc.output}
			got, err := ProbeVersion(context.Background(), run, "/opt/or/bin/orender")
			if err != nil {
				t.Fatalf("ProbeVersion error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("version = %q, want %q", got, tc.want)
			}
			if run.calls != 1 {
				t.Fatalf("the runner was called %d times, want 1", run.calls)
			}
			if want := []string{"/opt/or/bin/orender", "-v"}; !reflect.DeepEqual(run.argv, want) {
				t.Fatalf("argv = %v, want %v", run.argv, want)
			}
			if run.timeout != 10*time.Second {
				t.Fatalf("timeout = %v, want 10s", run.timeout)
			}
		})
	}
}

func TestProbeVersionErrors(t *testing.T) {
	runFailure := errors.New("exit status 1")
	tests := []struct {
		name   string
		output string
		err    error
		reason string
	}{
		{"empty output", "", nil, "version"},
		{"one line only", banner, nil, "second line"},
		{"second line is not the version line", banner + "something else\n", nil, "Open Rendering Tools"},
		{"the version is on the first line only", "x - Open Rendering Tools 1.0.0 (Adheres)\nnot it\n", nil, "Open Rendering Tools"},
		{"a runner failure is wrapped", "", runFailure, "orender -v"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := &fakeRunner{output: tc.output, err: tc.err}
			got, err := ProbeVersion(context.Background(), run, "orender")
			if err == nil {
				t.Fatalf("version = %q, want an error", got)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("error %q does not contain %q", err, tc.reason)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Errorf("error %v does not wrap the runner's error", err)
			}
		})
	}
}
