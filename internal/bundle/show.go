package bundle

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// ShowParameter is one job parameter with the value the bundle gives it: the value of
// parameter_values.json, else the default of the template.
type ShowParameter struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// Summary describes a bundle for bundle show. It reads the manifest, the template and the
// parameter values, and does not check the files against the manifest: that is bundle verify.
type Summary struct {
	Job               string           `json:"job"`
	Layout            string           `json:"layout"`
	Scene             string           `json:"scene"`
	Frames            string           `json:"frames"`
	FrameCount        int              `json:"frame_count"`
	OpenRenderVersion string           `json:"openrender_version"`
	Steps             []string         `json:"steps"`
	Parameters        []ShowParameter  `json:"parameters"`
	Presteps          Presteps         `json:"presteps"`
	Procedurals       []ProceduralFlag `json:"procedurals"`
	Native            []NativeFlag     `json:"native"`
	SharedRoots       []string         `json:"shared_roots"`
	FileCount         int              `json:"file_count"`
	TotalSize         int64            `json:"total_size"`
}

// Show summarises the bundle in fsys. A bundle whose manifest or template cannot be read is an
// error that wraps ErrUnreadable. The procedural and native flags it shows are recomputed from
// the scene and the files, as verify does (A-2), united with the manifest's own, which is what
// run refuses on. install is as for Verify: nil uses the built-in list of Display types.
func Show(fsys fs.FS, install *openrender.Install) (Summary, error) {
	data, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		return Summary{}, fmt.Errorf("%w: reading %s: %v", ErrUnreadable, ManifestFile, err)
	}
	manifest, err := DecodeManifest(data)
	if err != nil {
		return Summary{}, fmt.Errorf("%w: %s: %v", ErrUnreadable, ManifestFile, err)
	}
	data, err = fs.ReadFile(fsys, TemplateFile)
	if err != nil {
		return Summary{}, fmt.Errorf("%w: reading %s: %v", ErrUnreadable, TemplateFile, err)
	}
	job, err := jobmodel.Decode(data)
	if err != nil {
		return Summary{}, fmt.Errorf("%w: %s: %v", ErrUnreadable, TemplateFile, err)
	}
	given, err := parameterValues(fsys)
	if err != nil {
		return Summary{}, err
	}
	paths, err := flagPaths(fsys)
	if err != nil {
		return Summary{}, err
	}
	found, err := recomputeFlags(fsys, manifest.SharedRoots, paths, install)
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{
		Job:               job.Name,
		Layout:            manifest.Scene.Layout,
		Scene:             manifest.Scene.Pattern + manifest.Scene.File,
		Frames:            manifest.Frames,
		OpenRenderVersion: manifest.OpenRenderVersion,
		Steps:             []string{},
		Parameters:        []ShowParameter{},
		Presteps:          manifest.withEmptyLists().Presteps,
		Procedurals:       MergeProcedurals(manifest.Procedurals, found.procedurals),
		Native:            MergeNative(manifest.Native, found.native),
		SharedRoots:       manifest.withEmptyLists().SharedRoots,
		FileCount:         len(manifest.Files),
	}
	summary.FrameCount = len(manifest.Outputs)
	for _, step := range job.Steps {
		summary.Steps = append(summary.Steps, step.Name)
	}
	for _, file := range manifest.Files {
		summary.TotalSize += file.Size
	}
	for _, definition := range job.Parameters {
		value, ok := given[definition.Name]
		if !ok && definition.Default != nil {
			value, ok = *definition.Default, true
		}
		if ok {
			summary.Parameters = append(summary.Parameters, ShowParameter{Name: definition.Name, Type: string(definition.Type), Value: plainValue(value)})
		}
	}
	return summary, nil
}

// flagPaths lists the files the flag scans look at: every file outside the ignored directories
// whose name an fs.FS can open.
func flagPaths(fsys fs.FS) ([]string, error) {
	paths, err := listFiles(fsys)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(paths, func(p string) bool { return !fs.ValidPath(p) }), nil
}

// parameterValues reads parameter_values.json; a bundle without one gives no values.
func parameterValues(fsys fs.FS) (map[string]jobmodel.Value, error) {
	data, err := fs.ReadFile(fsys, ParameterValuesFile)
	if err != nil {
		return map[string]jobmodel.Value{}, nil
	}
	var file struct {
		ParameterValues []struct {
			Name  string         `json:"name"`
			Value jobmodel.Value `json:"value"`
		} `json:"parameterValues"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrUnreadable, ParameterValuesFile, err)
	}
	values := make(map[string]jobmodel.Value, len(file.ParameterValues))
	for _, v := range file.ParameterValues {
		values[v.Name] = v.Value
	}
	return values, nil
}

// plainValue turns a parameter value into the Go value it holds.
func plainValue(v jobmodel.Value) any {
	switch v.Kind {
	case jobmodel.KindInt:
		return v.Int
	case jobmodel.KindFloat:
		return v.Float
	}
	return v.String
}

// Text renders the summary for a terminal, one line for each fact.
func (s Summary) Text() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("Job:        %s", s.Job)
	line("Frames:     %s (%d frames)", s.Frames, s.FrameCount)
	line("Layout:     %s (%s)", s.Layout, s.Scene)
	line("openRender: %s", s.OpenRenderVersion)
	line("Steps:      %s", strings.Join(s.Steps, ", "))
	for _, shader := range s.Presteps.Shaders {
		line("Shader:     %s -> %s (%s), %d includes", shader.Source, shader.Output, shader.Format, len(shader.Includes))
	}
	for _, texture := range s.Presteps.Textures {
		line("Texture:    %s -> %s (%s)", texture.Input, texture.Output, texture.Mode)
	}
	line("Parameters:")
	for _, p := range s.Parameters {
		line("  %s = %v", p.Name, p.Value)
	}
	if len(s.SharedRoots) > 0 {
		line("Shared roots: %s", strings.Join(s.SharedRoots, ", "))
	}
	if len(s.Procedurals) == 0 {
		line("Procedurals: none")
	}
	for _, p := range s.Procedurals {
		line("Procedural: %s at %s:%d", p.Kind, p.File, p.Line)
	}
	if len(s.Native) == 0 {
		line("Native code: none")
	}
	for _, n := range s.Native {
		line("Native code: %s (%s)", n.Path, n.Kind)
	}
	line("Files:      %d files, %s bytes", s.FileCount, strconv.FormatInt(s.TotalSize, 10))
	return b.String()
}

// JSON renders the summary as one JSON object on one line.
func (s Summary) JSON() ([]byte, error) { return marshalJSON(s) }
