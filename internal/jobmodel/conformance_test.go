package jobmodel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openjdSkipReason is the text of contracts/template-subset.md ("Conformance").
const openjdSkipReason = "openjd not installed: conformance check skipped (install openjd-cli to run it)"

// openjdCheck runs "openjd check <file>" as an argument vector and returns its output and exit
// code. A failure to start it is reported as a test failure.
func openjdCheck(t *testing.T, openjd, file string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, openjd, "check", file).CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("openjd check %s did not run: %v", file, err)
	return "", -1
}

func writeTemplate(t *testing.T, job Job, name string) string {
	t.Helper()
	data, err := Encode(job)
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// The conformance test (FR-011, SC-001). The checks of this package's own validator run with or
// without openjd; the run of "openjd check" runs only when it is installed, and the test then
// ends as skipped with the reason.
func TestConformanceWithOpenJD(t *testing.T) {
	openjd, lookErr := exec.LookPath("openjd")
	installed := lookErr == nil

	frames := []string{"1", "1-10", "1-100:5", "1,3,5-9", "10-1:-3", "-5-5", "1-3, 7, 9-11"}
	var jobs []struct {
		name string
		job  Job
	}
	for _, shape := range []struct {
		name              string
		shaders, textures bool
	}{
		{"no pre-step", false, false},
		{"shader pre-step", true, false},
		{"texture pre-step", false, true},
		{"both pre-steps", true, true},
	} {
		for _, f := range frames {
			spec := RenderJobSpec{Name: "conformance", Frames: f, ThreadsPerTask: 2, WithShaders: shape.shaders, WithTextures: shape.textures}
			jobs = append(jobs, struct {
				name string
				job  Job
			}{shape.name + " frames " + f, NewRenderJob(spec)})
		}
	}
	if len(jobs) < len(frames)*4 {
		t.Fatalf("the table holds %d templates", len(jobs))
	}

	for _, tc := range jobs {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.job); err != nil {
				t.Fatalf("Validate rejects a generated template: %v", err)
			}
			file := writeTemplate(t, tc.job, "template.json")
			if !installed {
				return
			}
			if out, code := openjdCheck(t, openjd, file); code != 0 {
				t.Fatalf("openjd check exit %d:\n%s", code, out)
			}
		})
	}

	// The mutation case: a template that asks for task chunking is outside the subset. The
	// validator must refuse it with rule chunking, and openjd, when it is installed, must too.
	t.Run("mutation: the TASK_CHUNKING extension", func(t *testing.T) {
		job := NewRenderJob(teapotSpec(true, true))
		job.Extensions = []string{"TASK_CHUNKING"}
		violations := Violations(Validate(job))
		found := false
		for _, v := range violations {
			if v.Rule == "chunking" && strings.HasPrefix(v.Path, "extensions[") {
				found = true
			}
		}
		if !found {
			t.Fatalf("Validate did not refuse TASK_CHUNKING with rule chunking: %+v", violations)
		}
		if !installed {
			return
		}
		file := writeTemplate(t, job, "chunking.json")
		if out, code := openjdCheck(t, openjd, file); code == 0 {
			t.Fatalf("openjd check accepted a template with extensions [TASK_CHUNKING]:\n%s", out)
		}
	})

	if !installed {
		t.Skip(openjdSkipReason)
	}
}
