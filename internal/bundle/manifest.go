package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/v2-labs/orender-dispatch/internal/framerange"
)

// The identifiers the manifest writes (contracts/bundle-format.md).
const (
	// ManifestFormat is the value of the manifest's format field.
	ManifestFormat = "orender-dispatch.manifest"
	// ManifestVersion is the version of the manifest format this package writes.
	ManifestVersion = "1.0.0"
	// LayoutPerFrame is one RIB per frame.
	LayoutPerFrame = "per-frame"
	// LayoutSequence is one RIB for the whole sequence, with FrameBegin blocks.
	LayoutSequence = "sequence"
	// ContentsIgnored marks a directory whose files the manifest does not list.
	ContentsIgnored = "ignored"
)

// The kinds of pre-step object and flag the manifest records.
const (
	FormatRslo      = "rslo"
	FormatSlo       = "slo"
	ModeTexture     = "texture"
	ModeShadow      = "shadow"
	ModeEnvLatLong  = "envlatl"
	ModeEnvCube     = "envcube"
	KindRunProgram  = "RunProgram"
	KindDynamicLoad = "DynamicLoad"
	KindMachO       = "mach-o"
	KindELF         = "elf"
	KindLibraryName = "library-name"
	KindDisplayType = "display-type"
)

// sha256HexLength is the length of a SHA-256 digest in hexadecimal digits.
const sha256HexLength = 64

var manifestVersionPattern = regexp.MustCompile(`^1\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Manifest is manifest.json (contracts/bundle-format.md).
type Manifest struct {
	Format            string              `json:"format"`
	Version           string              `json:"version"`
	OpenRenderVersion string              `json:"openrender_version"`
	Scene             Scene               `json:"scene"`
	Frames            string              `json:"frames"`
	Outputs           map[string][]string `json:"outputs"`
	Directories       []DirEntry          `json:"directories"`
	Files             []FileEntry         `json:"files"`
	Procedurals       []ProceduralFlag    `json:"procedurals"`
	Native            []NativeFlag        `json:"native"`
	SharedRoots       []string            `json:"shared_roots"`
	Presteps          Presteps            `json:"presteps"`
}

// Scene says how the scene RIB is laid out.
type Scene struct {
	Layout  string `json:"layout"`
	Pattern string `json:"pattern,omitempty"`
	Padding int    `json:"padding,omitempty"`
	File    string `json:"file,omitempty"`
}

// DirEntry records a directory whose contents the manifest ignores.
type DirEntry struct {
	Path     string `json:"path"`
	Contents string `json:"contents"`
}

// FileEntry records one file: its path relative to the bundle root, its size and its SHA-256.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ProceduralFlag records one use of Procedural "RunProgram" or "DynamicLoad".
type ProceduralFlag struct {
	Kind      string `json:"kind"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Statement string `json:"statement"`
}

// NativeFlag records native code the bundle carries.
type NativeFlag struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Statement string `json:"statement,omitempty"`
}

// Presteps lists the pre-step jobs the template runs before the frames.
type Presteps struct {
	Shaders  []ShaderJob  `json:"shaders"`
	Textures []TextureJob `json:"textures"`
}

// ShaderJob is one oshader pre-step entry.
type ShaderJob struct {
	Source   string   `json:"source"`
	Output   string   `json:"output"`
	Format   string   `json:"format"`
	Includes []string `json:"includes"`
}

// TextureJob is one otexmake pre-step entry.
type TextureJob struct {
	Input   string   `json:"input"`
	Output  string   `json:"output"`
	Mode    string   `json:"mode"`
	Options []string `json:"options"`
}

// ManifestError is one violation of the manifest's rules. Field is the path of the field, such
// as files[3].sha256.
type ManifestError struct {
	Field   string
	Message string
}

// Error describes the violation.
func (e ManifestError) Error() string { return e.Field + ": " + e.Message }

// Validate checks the manifest against its rules (data-model.md, "Manifest") and returns every
// violation, joined with errors.Join. It returns nil for a valid manifest.
func (m Manifest) Validate() error {
	c := &manifestChecker{manifest: m}
	c.run()
	if len(c.errs) == 0 {
		return nil
	}
	return errors.Join(c.errs...)
}

// Encode validates the manifest and returns its indented JSON. A list that is nil is written as
// an empty array, never as null.
func (m Manifest) Encode() ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("bundle: the manifest is invalid: %w", err)
	}
	data, err := json.MarshalIndent(m.withEmptyLists(), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("bundle: encoding the manifest: %w", err)
	}
	return append(data, '\n'), nil
}

// DecodeManifest reads a manifest strictly, so that an unknown field is an error, and validates
// it.
func DecodeManifest(data []byte) (Manifest, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var m Manifest
	if err := decoder.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("bundle: reading the manifest: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return Manifest{}, errors.New("bundle: reading the manifest: data after the JSON object")
	}
	m = m.withEmptyLists()
	if err := m.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("bundle: the manifest is invalid: %w", err)
	}
	return m, nil
}

// withEmptyLists returns a copy of m whose nil lists are empty, so that they are written as
// [] and a decoded value equals the value that was encoded.
func (m Manifest) withEmptyLists() Manifest {
	if m.Procedurals == nil {
		m.Procedurals = []ProceduralFlag{}
	}
	if m.Native == nil {
		m.Native = []NativeFlag{}
	}
	if m.SharedRoots == nil {
		m.SharedRoots = []string{}
	}
	if m.Presteps.Shaders == nil {
		m.Presteps.Shaders = []ShaderJob{}
	}
	if m.Presteps.Textures == nil {
		m.Presteps.Textures = []TextureJob{}
	}
	shaders := slices.Clone(m.Presteps.Shaders)
	for i := range shaders {
		if shaders[i].Includes == nil {
			shaders[i].Includes = []string{}
		}
	}
	m.Presteps.Shaders = shaders
	textures := slices.Clone(m.Presteps.Textures)
	for i := range textures {
		if textures[i].Options == nil {
			textures[i].Options = []string{}
		}
	}
	m.Presteps.Textures = textures
	return m
}

// manifestChecker collects the violations of one Validate call.
type manifestChecker struct {
	manifest Manifest
	errs     []error
}

func (c *manifestChecker) add(field, format string, args ...any) {
	c.errs = append(c.errs, ManifestError{Field: field, Message: fmt.Sprintf(format, args...)})
}

func (c *manifestChecker) run() {
	m := c.manifest
	if m.Format != ManifestFormat {
		c.add("format", "must be %q, found %q", ManifestFormat, m.Format)
	}
	if !manifestVersionPattern.MatchString(m.Version) {
		c.add("version", "must be a 1.x.y version, found %q", m.Version)
	}
	if m.OpenRenderVersion == "" || strings.IndexFunc(m.OpenRenderVersion, isSpaceOrControl) >= 0 {
		c.add("openrender_version", "must be a version with no space or control character, found %q", m.OpenRenderVersion)
	}
	c.scene()
	c.framesAndOutputs()
	c.directories()
	files := c.files()
	for i, root := range m.SharedRoots {
		if !strings.HasPrefix(root, "/") {
			c.add(fmt.Sprintf("shared_roots[%d]", i), "must be an absolute path, found %q", root)
		}
	}
	c.shaders(files)
	c.textures()
	c.flags()
}

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

func (c *manifestChecker) scene() {
	scene := c.manifest.Scene
	switch scene.Layout {
	case LayoutPerFrame:
		c.perFrameScene(scene)
	case LayoutSequence:
		if scene.Pattern != "" || scene.Padding != 0 {
			c.add("scene.pattern", "a sequence scene has no pattern or padding")
		}
		c.scenePath("scene.file", scene.File)
	default:
		c.add("scene.layout", "must be %q or %q, found %q", LayoutPerFrame, LayoutSequence, scene.Layout)
	}
}

func (c *manifestChecker) perFrameScene(scene Scene) {
	if scene.File != "" {
		c.add("scene.file", "a per-frame scene has no file")
	}
	c.scenePath("scene.pattern", scene.Pattern)
	hashes := strings.Count(scene.Pattern, "#")
	if hashes == 0 || strings.Count(scene.Pattern, "#") != len(hashRun(scene.Pattern)) {
		c.add("scene.pattern", "must hold one run of # that marks the frame digits, found %q", scene.Pattern)
	}
	if scene.Padding != hashes || scene.Padding < 1 {
		c.add("scene.padding", "must equal the count of # in the pattern (%d), found %d", hashes, scene.Padding)
	}
}

// hashRun returns the first run of # in s.
func hashRun(s string) string {
	start := strings.IndexByte(s, '#')
	if start < 0 {
		return ""
	}
	end := start
	for end < len(s) && s[end] == '#' {
		end++
	}
	return s[start:end]
}

// scenePath checks that value is a valid bundle path under scene/.
func (c *manifestChecker) scenePath(field, value string) {
	if problem := pathProblem(value); problem != "" {
		c.add(field, "%s: %q", problem, value)
		return
	}
	if !strings.HasPrefix(value, SceneDir+"/") {
		c.add(field, "must lie under %s/, found %q", SceneDir, value)
	}
}

func (c *manifestChecker) framesAndOutputs() {
	m := c.manifest
	list, err := framerange.Parse(m.Frames)
	if err != nil {
		c.add("frames", "%v", err)
		return
	}
	if canonical := framerange.Canonical(list); canonical != m.Frames {
		c.add("frames", "must be the canonical range %q, found %q", canonical, m.Frames)
	}
	wanted := make(map[string]bool, len(list))
	for _, frame := range list {
		key := strconv.Itoa(frame)
		wanted[key] = true
		if len(m.Outputs[key]) == 0 {
			c.add("outputs", "frame %s has no output file", key)
		}
	}
	owner := map[string]string{}
	for _, key := range sortedKeys(m.Outputs) {
		if !wanted[key] {
			c.add("outputs", "%q is not a frame of %q", key, m.Frames)
			continue
		}
		for _, path := range m.Outputs[key] {
			if path == "" {
				c.add("outputs", "frame %s lists an empty output path", key)
				continue
			}
			if path == noDisplayOutput {
				continue // the placeholder of a frame with no Display: verify reports it as no-display
			}
			if other, taken := owner[path]; taken {
				c.add("outputs", "%q is the output of frames %s and %s", path, other, key)
				continue
			}
			owner[path] = key
		}
	}
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		x, errX := strconv.Atoi(a)
		y, errY := strconv.Atoi(b)
		if errX != nil || errY != nil {
			return strings.Compare(a, b)
		}
		return x - y
	})
	return keys
}

func (c *manifestChecker) directories() {
	got := map[string]string{}
	for _, dir := range c.manifest.Directories {
		got[dir.Path] = dir.Contents
	}
	if len(c.manifest.Directories) != len(ignoredDirs()) {
		c.add("directories", "must hold exactly %s, found %d entries", strings.Join(ignoredDirs(), ", "), len(c.manifest.Directories))
	}
	for _, name := range ignoredDirs() {
		if got[name] != ContentsIgnored {
			c.add("directories", "%s must be recorded with contents %q", name, ContentsIgnored)
		}
	}
}

// files checks the file entries and returns the set of their paths.
func (c *manifestChecker) files() map[string]bool {
	paths := make(map[string]bool, len(c.manifest.Files))
	previous := ""
	for i, file := range c.manifest.Files {
		base := fmt.Sprintf("files[%d]", i)
		c.filePath(base+".path", file.Path)
		if i > 0 && strings.Compare(file.Path, previous) <= 0 {
			c.add(base, "must come after %q: the entries are sorted by path and unique", previous)
		}
		previous = file.Path
		paths[file.Path] = true
		if file.Size < 0 {
			c.add(base+".size", "must not be negative, found %d", file.Size)
		}
		if !isLowerHex(file.SHA256, sha256HexLength) {
			c.add(base+".sha256", "must be %d lower-case hexadecimal digits, found %q", sha256HexLength, file.SHA256)
		}
	}
	return paths
}

func (c *manifestChecker) filePath(field, path string) {
	if problem := pathProblem(path); problem != "" {
		c.add(field, "%s: %q", problem, path)
		return
	}
	if path == ManifestFile {
		c.add(field, "the manifest does not list itself")
	}
	if first, _, _ := strings.Cut(path, "/"); isIgnoredDir(first) {
		c.add(field, "%q lies under %s/, whose files the manifest does not list", path, first)
	}
}

func isLowerHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (c *manifestChecker) shaders(files map[string]bool) {
	for i, job := range c.manifest.Presteps.Shaders {
		base := fmt.Sprintf("presteps.shaders[%d]", i)
		if problem := pathProblem(job.Source); problem != "" {
			c.add(base+".source", "%s: %q", problem, job.Source)
		}
		c.fileName(base+".output", job.Output)
		if job.Format != FormatRslo && job.Format != FormatSlo {
			c.add(base+".format", "must be %q or %q, found %q", FormatRslo, FormatSlo, job.Format)
		}
		if !slices.IsSorted(job.Includes) {
			c.add(base+".includes", "must be sorted")
		}
		for j, include := range job.Includes {
			field := fmt.Sprintf("%s.includes[%d]", base, j)
			switch {
			case !strings.HasPrefix(include, ShadersDir+"/"):
				c.add(field, "must lie under %s/, found %q", ShadersDir, include)
			case !files[include]:
				c.add(field, "%q is not an entry of files", include)
			}
		}
	}
}

func (c *manifestChecker) textures() {
	for i, job := range c.manifest.Presteps.Textures {
		base := fmt.Sprintf("presteps.textures[%d]", i)
		if problem := pathProblem(job.Input); problem != "" {
			c.add(base+".input", "%s: %q", problem, job.Input)
		}
		c.fileName(base+".output", job.Output)
		switch job.Mode {
		case ModeTexture, ModeShadow, ModeEnvLatLong, ModeEnvCube:
		default:
			c.add(base+".mode", "must be texture, shadow, envlatl or envcube, found %q", job.Mode)
		}
		for j, option := range job.Options {
			if option == "" {
				c.add(fmt.Sprintf("%s.options[%d]", base, j), "must not be empty")
			}
		}
	}
}

// fileName checks that value is a bundle path of one component.
func (c *manifestChecker) fileName(field, value string) {
	if problem := pathProblem(value); problem != "" {
		c.add(field, "%s: %q", problem, value)
	} else if strings.Contains(value, "/") {
		c.add(field, "must be a file name with no slash, found %q", value)
	}
}

func (c *manifestChecker) flags() {
	for i, flag := range c.manifest.Procedurals {
		if flag.Kind != KindRunProgram && flag.Kind != KindDynamicLoad {
			c.add(fmt.Sprintf("procedurals[%d].kind", i), "must be %s or %s, found %q", KindRunProgram, KindDynamicLoad, flag.Kind)
		}
	}
	for i, flag := range c.manifest.Native {
		switch flag.Kind {
		case KindMachO, KindELF, KindLibraryName, KindDisplayType:
		default:
			c.add(fmt.Sprintf("native[%d].kind", i), "must be mach-o, elf, library-name or display-type, found %q", flag.Kind)
		}
	}
}

// pathProblem says why p is not a valid bundle path, or returns "" when it is (contracts/
// bundle-format.md, "Allowed path characters"): a path is relative and slash-separated, valid
// UTF-8, with no empty, "." or ".." component, no colon and no control character.
func pathProblem(p string) string {
	switch {
	case p == "":
		return "the path is empty"
	case !utf8.ValidString(p):
		return "the path is not valid UTF-8"
	case strings.HasPrefix(p, "/"):
		return "the path is absolute"
	}
	for _, r := range p {
		switch {
		case r == ':':
			return "the path contains a colon"
		case r < 0x20 || r == 0x7f:
			return "the path contains a control character"
		}
	}
	for _, component := range strings.Split(p, "/") {
		switch component {
		case "":
			return "the path has an empty component"
		case ".", "..":
			return fmt.Sprintf("the path has a %q component", component)
		}
	}
	return ""
}

// FrameScene is the RIB file orender reads for one frame, relative to the bundle root: the
// pattern with its run of # replaced by the frame number, zero-padded to the run's width, for a
// per-frame scene, and the one scene file for a sequence.
func (m Manifest) FrameScene(frame int) string {
	if m.Scene.Layout == LayoutSequence {
		return m.Scene.File
	}
	run := hashRun(m.Scene.Pattern)
	return strings.Replace(m.Scene.Pattern, run, fmt.Sprintf("%0*d", len(run), frame), 1)
}

// FrameOutputs are the files the render of one frame must produce, relative to the bundle root.
func (m Manifest) FrameOutputs(frame int) []string { return m.Outputs[strconv.Itoa(frame)] }
