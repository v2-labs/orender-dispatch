package bundle

import (
	"fmt"
	"io/fs"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// Loaded is what a run reads of a bundle: its manifest, its own template and the parameter
// values collect wrote.
type Loaded struct {
	Manifest Manifest
	Job      jobmodel.Job
	// Values are the values of parameter_values.json by parameter name; a bundle without the file
	// has none.
	Values map[string]jobmodel.Value
}

// Load reads the manifest, template.json and parameter_values.json of the bundle in fsys. It
// does not verify the bundle. A file that cannot be read or decoded is an error that wraps
// ErrUnreadable.
func Load(fsys fs.FS) (Loaded, error) {
	data, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		return Loaded{}, fmt.Errorf("%w: reading %s: %v", ErrUnreadable, ManifestFile, err)
	}
	manifest, err := DecodeManifest(data)
	if err != nil {
		return Loaded{}, fmt.Errorf("%w: %s: %v", ErrUnreadable, ManifestFile, err)
	}
	data, err = fs.ReadFile(fsys, TemplateFile)
	if err != nil {
		return Loaded{}, fmt.Errorf("%w: reading %s: %v", ErrUnreadable, TemplateFile, err)
	}
	job, err := jobmodel.Decode(data)
	if err != nil {
		return Loaded{}, fmt.Errorf("%w: %s: %v", ErrUnreadable, TemplateFile, err)
	}
	values, err := parameterValues(fsys)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{Manifest: manifest, Job: job, Values: values}, nil
}
