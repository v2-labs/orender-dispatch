package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/framerange"
)

// ConfigError is a configuration mistake: an unreadable manifest, a frame that is not in the
// manifest, an output parameter that is not the bundle's, an install path that cannot be written
// as a search-path element, a private directory that cannot be made. It is exit code ExitConfig.
type ConfigError struct {
	Message string
	Err     error
}

// Error returns the message.
func (e *ConfigError) Error() string { return e.Message }

// Unwrap returns the cause, if any.
func (e *ConfigError) Unwrap() error { return e.Err }

// Check does steps 1 to 3 of the launcher (contracts/launcher.md): it reads the manifest of the
// bundle, makes sure --output and --generated are the bundle's own directories, and, for the mode
// render, that the frame is one of the manifest's.
func Check(req Request) (bundle.Manifest, error) {
	manifest, err := readManifest(req.BundleRoot)
	if err != nil {
		return bundle.Manifest{}, err
	}
	if req.Mode == ModeRender {
		if err := sameDirectory(req.BundleRoot, bundle.OutputDir, "--output", req.OutputDir); err != nil {
			return bundle.Manifest{}, err
		}
	}
	if err := sameDirectory(req.BundleRoot, bundle.GeneratedDir, "--generated", req.GeneratedDir); err != nil {
		return bundle.Manifest{}, err
	}
	if req.Mode == ModeRender {
		frames, err := framerange.Parse(manifest.Frames)
		if err != nil || !slices.Contains(frames, req.Frame) {
			return bundle.Manifest{}, &ConfigError{Message: fmt.Sprintf("--frame %d is not one of the frames of the manifest (%s)", req.Frame, manifest.Frames)}
		}
	}
	return manifest, nil
}

// readManifest reads and validates <root>/manifest.json. The launcher does not check the files'
// checksums: that is bundle verify's job, and too slow for every task.
func readManifest(root string) (bundle.Manifest, error) {
	path := filepath.Join(root, bundle.ManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return bundle.Manifest{}, &ConfigError{Message: fmt.Sprintf("cannot read the manifest %s: %v", path, err), Err: err}
	}
	manifest, err := bundle.DecodeManifest(data)
	if err != nil {
		return bundle.Manifest{}, &ConfigError{Message: fmt.Sprintf("the manifest %s is not usable: %v", path, err), Err: err}
	}
	return manifest, nil
}

// sameDirectory makes sure the bundle's own directory exists, creating it if it is missing, and
// that the path given as option names that same directory (os.SameFile), so that a task never
// writes outside the bundle's directories (FR-023). It never creates the path it is given.
func sameDirectory(root, name, option, given string) error {
	own := filepath.Join(root, name)
	if err := os.MkdirAll(own, 0o755); err != nil {
		return &ConfigError{Message: fmt.Sprintf("cannot create %s: %v", own, err), Err: err}
	}
	ownInfo, err := os.Stat(own)
	if err != nil {
		return &ConfigError{Message: fmt.Sprintf("cannot examine %s: %v", own, err), Err: err}
	}
	givenInfo, err := os.Stat(given)
	if err != nil || !os.SameFile(ownInfo, givenInfo) {
		return &ConfigError{Message: fmt.Sprintf("%s %s is not the bundle's %s directory %s", option, given, name, own)}
	}
	return nil
}
