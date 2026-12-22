package bundle

import (
	"errors"
	"os"
	"testing"
)

func TestLoadReadsTheManifestTheTemplateAndTheParameterValues(t *testing.T) {
	opts := collectOptions(t)
	opts.Shaders = []string{absTestdata(t, "scene-per-frame/wood.sl")}
	opts.Threads = 4
	mustCollect(t, opts)
	got, err := Load(os.DirFS(opts.Out))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Manifest.Frames != "1-3" || got.Job.Name != "shot" || len(got.Job.Steps) != 2 {
		t.Errorf("manifest frames %q, job %q with %d steps", got.Manifest.Frames, got.Job.Name, len(got.Job.Steps))
	}
	if v, ok := got.Values["ThreadsPerTask"]; !ok || v.Int != 4 {
		t.Errorf("values = %+v", got.Values)
	}
}

func TestLoadRefusesWhatCannotBeRead(t *testing.T) {
	tests := []struct {
		name  string
		files func(map[string]string)
	}{
		{"no manifest", func(f map[string]string) { delete(f, ManifestFile) }},
		{"no template", func(f map[string]string) { delete(f, TemplateFile) }},
		{"a template that is not JSON", func(f map[string]string) { f[TemplateFile] = "{" }},
		{"parameter values that are not JSON", func(f map[string]string) { f[ParameterValuesFile] = "[" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			files := validBundle(t)
			tc.files(files)
			if _, err := Load(mapFS(files)); !errors.Is(err, ErrUnreadable) {
				t.Errorf("Load = %v, want ErrUnreadable", err)
			}
		})
	}
}
