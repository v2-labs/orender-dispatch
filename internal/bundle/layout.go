package bundle

// The fixed names of a bundle (contracts/bundle-format.md, "Layout"). All are relative to the
// bundle root.
const (
	// TemplateFile is the OpenJD template.
	TemplateFile = "template.json"
	// ParameterValuesFile holds the job parameter values collect knows.
	ParameterValuesFile = "parameter_values.json"
	// AssetReferencesFile is the optional Deadline Cloud asset list. Collect does not write it.
	AssetReferencesFile = "asset_references.json"
	// ManifestFile is the manifest. It does not list itself.
	ManifestFile = "manifest.json"
	// SceneDir holds the RIB and the archives it reads.
	SceneDir = "scene"
	// TexturesDir holds textures and their sources.
	TexturesDir = "textures"
	// ShadersDir holds shader sources and headers.
	ShadersDir = "shaders"
	// OutputDir is written by the frames' Display statements.
	OutputDir = "output"
	// GeneratedDir is written by the pre-steps.
	GeneratedDir = "generated"
	// RunDir is the local runner's default run directory.
	RunDir = "run"
)

// ignoredDirs returns the directories whose contents the manifest does not list and bundle
// verify never opens (FR-024).
func ignoredDirs() []string {
	return []string{OutputDir, GeneratedDir, RunDir}
}

// isIgnoredDir reports whether name is one of the ignored directories.
func isIgnoredDir(name string) bool {
	for _, dir := range ignoredDirs() {
		if name == dir {
			return true
		}
	}
	return false
}
