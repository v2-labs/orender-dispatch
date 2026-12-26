package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/framerange"
	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// ErrUsage marks a collect request that is wrong as asked: the command line maps it to exit
// status 2.
var ErrUsage = errors.New("bundle: usage")

// ErrSceneRule marks a scene that breaks a rule of the bundle format so that collect cannot
// write a manifest for it: an output file that two frames share, or a sequence with no
// FrameBegin. The command line maps it to exit status 3, as it does a failed verification.
var ErrSceneRule = errors.New("bundle: scene rule")

// SceneRuleError says which rule the scene breaks and where. It matches ErrSceneRule.
type SceneRuleError struct {
	Rule    string
	Message string
}

// Error names the rule and the message, after the package.
func (e *SceneRuleError) Error() string { return "bundle: " + e.Rule + ": " + e.Message }

// Is makes a SceneRuleError match ErrSceneRule.
func (e *SceneRuleError) Is(target error) bool { return target == ErrSceneRule }

// ErrNoVersion is returned when no openRender version was given and none could be probed.
var ErrNoVersion = errors.New("bundle: no openRender version: give --openrender-version, or let collect find an openRender install")

// defaultThreads is the default of the template's ThreadsPerTask.
const defaultThreads = 2

// CollectOptions says what Collect builds (contracts/cli.md, "bundle collect"). Layout,
// ShaderFormat and Threads take their defaults when empty or 0.
type CollectOptions struct {
	Out               string        // the bundle root to create: absent, or an empty directory
	Layout            string        // per-frame (default) or sequence
	Frames            string        // restricts the recorded frames; empty records all that are found
	SharedRoots       []string      // absolute roots left as written and accepted by verify
	Shaders           []string      // shader sources, one oshader pre-step each
	ShaderIncludes    []string      // directories searched for #include after the including file's own
	ShaderFormat      string        // rslo (default) or slo
	Textures          []TextureSpec // one otexmake pre-step each
	TextureOptions    []string      // otexmake arguments of every texture entry
	OpenRenderVersion string        // the manifest's version, resolved by the caller
	Threads           int           // the default of ThreadsPerTask
	Name              string        // the job name; default the first scene file's base name
	Scenes            []string      // the producer's RIB files
	// Install is the openRender install collect found, whose display drivers decide which
	// Display types are standard (P-28). Nil is no install: the built-in list applies and
	// collect still succeeds.
	Install *openrender.Install
}

// VersionRequest says where the manifest's openRender version comes from: the version given, or
// else the install found through Home (the --openrender-home value, "" or "auto" for none).
type VersionRequest struct {
	Version string
	Home    string
}

// ResolveVersion returns the openRender version for the manifest. A version that is given is
// used as it is and nothing is probed. Otherwise it locates the install and asks its orender,
// treating an install with missing directories as good enough to ask. Failing both, it returns
// an error that wraps ErrNoVersion and the cause.
func ResolveVersion(ctx context.Context, req VersionRequest, env openrender.Getenv, look openrender.LookPath, stat openrender.StatFS, run openrender.Runner) (string, error) {
	if req.Version != "" {
		return req.Version, nil
	}
	install, err := openrender.Locate(req.Home, env, look, stat)
	if err != nil && !(errors.Is(err, openrender.ErrIncomplete) && install.Orender != "") {
		return "", fmt.Errorf("%w: %w", ErrNoVersion, err)
	}
	version, err := openrender.ProbeVersion(ctx, run, install.Orender)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoVersion, err)
	}
	return version, nil
}

// FindInstall locates the openRender install whose display drivers decide which Display types
// are standard (P-28), without running anything. home is the --openrender-home value ("" or
// "auto" for none). It returns nil when no install is found, and for one whose display
// directory cannot be determined: the built-in list then applies and nothing fails.
func FindInstall(home string, env openrender.Getenv, look openrender.LookPath, stat openrender.StatFS) *openrender.Install {
	install, err := openrender.Locate(home, env, look, stat)
	if err != nil && !errors.Is(err, openrender.ErrIncomplete) {
		return nil
	}
	if len(install.SearchDirs[openrender.SearchDisplay]) == 0 {
		return nil
	}
	return &install
}

// sceneFile is one scene RIB of the producer and the frame it stands for.
type sceneFile struct {
	src   string
	frame int
	digit string
}

// scenePlan is what Collect learns about the scene before it writes anything.
type scenePlan struct {
	scene   Scene
	files   []sceneFile // the files to copy, in frame order
	frames  []int
	outputs map[string][]string
	sources map[int]string // the scene file each frame comes from
}

// Collect builds a bundle in opts.Out from the producer's RIB files, then verifies it with the
// rules of bundle verify and returns the report. A bundle that fails verification is left in
// place to be inspected. A collect that cannot produce a manifest returns an error and leaves no
// manifest.json: wrapped ErrUsage for a request that is wrong as asked, wrapped ErrNoVersion
// when no version is known, anything else for a scene that cannot be collected.
func Collect(opts CollectOptions) (Report, error) {
	opts, err := normalise(opts)
	if err != nil {
		return Report{}, err
	}
	plan, err := planScene(opts)
	if err != nil {
		return Report{}, err
	}
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		return Report{}, fmt.Errorf("bundle: %w", err)
	}
	a := newAssets(opts.Out, opts.SharedRoots)
	if a.mainDir, err = filepath.Abs(filepath.Dir(opts.Scenes[0])); err != nil {
		return Report{}, err
	}
	for _, file := range plan.files {
		if err := a.addRIB(file.src, path.Join(SceneDir, filepath.Base(file.src))); err != nil {
			return Report{}, err
		}
	}
	presteps := Presteps{Shaders: []ShaderJob{}, Textures: []TextureJob{}}
	for _, shader := range opts.Shaders {
		includes, err := a.addShader(shader, opts.ShaderIncludes)
		if err != nil {
			return Report{}, err
		}
		base := filepath.Base(shader)
		presteps.Shaders = append(presteps.Shaders, ShaderJob{
			Source:   base,
			Output:   strings.TrimSuffix(base, filepath.Ext(base)) + "." + opts.ShaderFormat,
			Format:   opts.ShaderFormat,
			Includes: includes,
		})
	}
	if presteps.Textures, err = a.addTextures(opts.Textures, opts.TextureOptions); err != nil {
		return Report{}, err
	}
	frames := framerange.Canonical(plan.frames)
	if err := writeJobFiles(opts, frames); err != nil {
		return Report{}, err
	}
	manifest := Manifest{
		Format:            ManifestFormat,
		Version:           ManifestVersion,
		OpenRenderVersion: opts.OpenRenderVersion,
		Scene:             plan.scene,
		Frames:            frames,
		Outputs:           plan.outputs,
		Directories:       []DirEntry{{OutputDir, ContentsIgnored}, {GeneratedDir, ContentsIgnored}, {RunDir, ContentsIgnored}},
		SharedRoots:       opts.SharedRoots,
		Presteps:          presteps,
	}
	if manifest.Files, err = ScanFiles(os.DirFS(opts.Out)); err != nil {
		return Report{}, err
	}
	// The flags are what the scan of the bundle just written finds, which is what verify finds
	// again (FR-047, FR-053).
	flags, err := recomputeFlags(os.DirFS(opts.Out), opts.SharedRoots, entryPaths(manifest.Files), opts.Install)
	if err != nil {
		return Report{}, err
	}
	manifest.Procedurals, manifest.Native = flags.procedurals, flags.native
	data, err := manifest.Encode()
	if err != nil {
		return Report{}, err
	}
	if err := os.WriteFile(filepath.Join(opts.Out, ManifestFile), data, 0o644); err != nil {
		return Report{}, fmt.Errorf("bundle: %w", err)
	}
	return Verify(os.DirFS(opts.Out), opts.Install)
}

// normalise checks the options and fills the defaults. Every refusal wraps ErrUsage, except a
// missing version, which wraps ErrNoVersion.
func normalise(opts CollectOptions) (CollectOptions, error) {
	usage := func(format string, args ...any) (CollectOptions, error) {
		return opts, fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
	}
	if opts.Out == "" {
		return usage("--out is required")
	}
	if len(opts.Scenes) == 0 {
		return usage("give at least one scene RIB")
	}
	if opts.Layout == "" {
		opts.Layout = LayoutPerFrame
	}
	if opts.Layout != LayoutPerFrame && opts.Layout != LayoutSequence {
		return usage("--layout must be per-frame or sequence, found %q", opts.Layout)
	}
	if opts.Layout == LayoutSequence && len(opts.Scenes) != 1 {
		return usage("--layout sequence takes exactly one scene RIB, found %d", len(opts.Scenes))
	}
	if opts.ShaderFormat == "" {
		opts.ShaderFormat = FormatRslo
	}
	if opts.ShaderFormat != FormatRslo && opts.ShaderFormat != FormatSlo {
		return usage("--shader-format must be rslo or slo, found %q", opts.ShaderFormat)
	}
	switch {
	case opts.Threads == 0:
		opts.Threads = defaultThreads
	case opts.Threads < 0:
		return usage("--threads must be positive, found %d", opts.Threads)
	}
	if err := checkTextureOptions(opts.Textures, opts.TextureOptions); err != nil {
		return opts, err
	}
	roots := make([]string, 0, len(opts.SharedRoots))
	for _, root := range opts.SharedRoots {
		if !strings.HasPrefix(root, "/") {
			return usage("--shared-root %q must be an absolute path", root)
		}
		roots = append(roots, path.Clean(root))
	}
	opts.SharedRoots = roots
	if opts.Frames != "" {
		if _, err := framerange.Parse(opts.Frames); err != nil {
			return usage("--frames %q: %v", opts.Frames, err)
		}
	}
	if opts.OpenRenderVersion == "" {
		return opts, ErrNoVersion
	}
	if strings.IndexFunc(opts.OpenRenderVersion, isSpaceOrControl) >= 0 {
		return usage("--openrender-version %q must hold no space or control character", opts.OpenRenderVersion)
	}
	out, err := filepath.Abs(opts.Out)
	if err != nil {
		return opts, err
	}
	opts.Out = out
	if opts.Name == "" {
		base := filepath.Base(opts.Scenes[0])
		opts.Name = strings.TrimSuffix(strings.TrimSuffix(base, ".gz"), ".rib")
	}
	if err := checkOutDir(opts.Out); err != nil {
		return opts, err
	}
	return opts, nil
}

// checkOutDir accepts a directory that does not exist, or one that is empty.
func checkOutDir(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w: --out %s: %v", ErrUsage, dir, err)
	case len(entries) > 0:
		return fmt.Errorf("%w: --out %s exists and is not empty", ErrUsage, dir)
	}
	return nil
}

// writeJobFiles writes template.json and parameter_values.json.
func writeJobFiles(opts CollectOptions, frames string) error {
	job := jobmodel.NewRenderJob(jobmodel.RenderJobSpec{
		Name:           opts.Name,
		Frames:         frames,
		ThreadsPerTask: opts.Threads,
		WithShaders:    len(opts.Shaders) > 0,
		WithTextures:   len(opts.Textures) > 0,
	})
	template, err := jobmodel.Encode(job)
	if err != nil {
		return fmt.Errorf("bundle: encoding the template: %w", err)
	}
	type value struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	}
	values, err := json.MarshalIndent(struct {
		ParameterValues []value `json:"parameterValues"`
	}{[]value{{"Frames", frames}, {"ThreadsPerTask", opts.Threads}, {"OpenRenderHome", "auto"}}}, "", "  ")
	if err != nil {
		return fmt.Errorf("bundle: encoding the parameter values: %w", err)
	}
	for name, data := range map[string][]byte{TemplateFile: template, ParameterValuesFile: append(values, '\n')} {
		if err := os.WriteFile(filepath.Join(opts.Out, name), data, 0o644); err != nil {
			return fmt.Errorf("bundle: %w", err)
		}
	}
	return nil
}

// numberedName splits a per-frame file name at its last run of digits.
var numberedName = regexp.MustCompile(`^(.*?)([0-9]+)([^0-9]*)$`)

// newReader makes the scene reader of a collect: the main scene file is the first one given.
func newReader(opts CollectOptions) (*sceneReader, error) {
	main, err := filepath.Abs(opts.Scenes[0])
	if err != nil {
		return nil, err
	}
	return newSceneReader(filepath.Dir(main), opts.SharedRoots), nil
}

// planScene reads the producer's RIB files, without writing anything, to learn the layout, the
// frames and the files each frame writes.
func planScene(opts CollectOptions) (scenePlan, error) {
	if opts.Layout == LayoutSequence {
		return planSequence(opts)
	}
	return planPerFrame(opts)
}

func planPerFrame(opts CollectOptions) (scenePlan, error) {
	reader, err := newReader(opts)
	if err != nil {
		return scenePlan{}, err
	}
	var files []sceneFile
	var prefix, suffix string
	padding := 0
	for i, scene := range opts.Scenes {
		base := filepath.Base(scene)
		match := numberedName.FindStringSubmatch(base)
		if match == nil {
			return scenePlan{}, fmt.Errorf("%w: %s: a per-frame scene file needs its frame number in its name, as in shot.0001.rib", ErrUsage, scene)
		}
		frame, err := strconv.Atoi(match[2])
		if err != nil {
			return scenePlan{}, fmt.Errorf("%w: %s: the frame number of the name is too large", ErrUsage, scene)
		}
		if i == 0 {
			prefix, suffix, padding = match[1], match[3], len(match[2])
		}
		if match[1] != prefix || match[3] != suffix {
			return scenePlan{}, fmt.Errorf("%w: %s does not follow the pattern %s<frame>%s of the first scene file", ErrUsage, scene, prefix, suffix)
		}
		padding = min(padding, len(match[2]))
		files = append(files, sceneFile{src: scene, frame: frame, digit: match[2]})
	}
	slices.SortFunc(files, func(a, b sceneFile) int { return a.frame - b.frame })
	for i, file := range files {
		if fmt.Sprintf("%0*d", padding, file.frame) != file.digit {
			return scenePlan{}, fmt.Errorf("%w: %s: the frame number is not written with a width of %d like the other scene files", ErrUsage, file.src, padding)
		}
		if i > 0 && files[i-1].frame == file.frame {
			return scenePlan{}, fmt.Errorf("%w: %s and %s are both frame %d", ErrUsage, files[i-1].src, file.src, file.frame)
		}
	}
	wanted, err := wantedFrames(opts.Frames, func(frame int) bool {
		return slices.ContainsFunc(files, func(f sceneFile) bool { return f.frame == frame })
	}, "has no scene file")
	if err != nil {
		return scenePlan{}, err
	}
	plan := scenePlan{
		scene:   Scene{Layout: LayoutPerFrame, Pattern: path.Join(SceneDir, prefix+strings.Repeat("#", padding)+suffix), Padding: padding},
		outputs: map[string][]string{},
		sources: map[int]string{},
	}
	for _, file := range files {
		if wanted != nil && !slices.Contains(wanted, file.frame) {
			continue
		}
		statements, err := reader.expand(file.src)
		if err != nil {
			return scenePlan{}, err
		}
		found, _ := displayOutputs(statements, LayoutPerFrame, []int{file.frame})
		plan.files = append(plan.files, file)
		plan.frames = append(plan.frames, file.frame)
		plan.sources[file.frame] = file.src
		plan.outputs[strconv.Itoa(file.frame)] = found[file.frame]
	}
	return plan, plan.checkCollisions()
}

func planSequence(opts CollectOptions) (scenePlan, error) {
	file := opts.Scenes[0]
	reader, err := newReader(opts)
	if err != nil {
		return scenePlan{}, err
	}
	statements, err := reader.expand(file)
	if err != nil {
		return scenePlan{}, err
	}
	blocks := frameNumbers(statements)
	if len(blocks) == 0 {
		return scenePlan{}, &SceneRuleError{Rule: RuleSequenceWithoutFrameBegin,
			Message: file + " has no FrameBegin, so it cannot be split into per-frame tasks"}
	}
	var frames []int
	switch {
	case opts.Frames != "":
		frames, _ = framerange.Parse(opts.Frames)
		for _, frame := range frames {
			if !slices.Contains(blocks, frame) {
				return scenePlan{}, fmt.Errorf("%w: frame %d has no FrameBegin block in %s", ErrUsage, frame, file)
			}
		}
	default:
		frames = blocks
	}
	found, _ := displayOutputs(statements, LayoutSequence, frames)
	plan := scenePlan{
		scene:   Scene{Layout: LayoutSequence, File: path.Join(SceneDir, filepath.Base(file))},
		files:   []sceneFile{{src: file}},
		frames:  frames,
		outputs: map[string][]string{},
		sources: map[int]string{},
	}
	for _, frame := range frames {
		plan.outputs[strconv.Itoa(frame)] = found[frame]
		plan.sources[frame] = file
	}
	return plan, plan.checkCollisions()
}

// wantedFrames lists the frames the --frames option asks for, or nil for all of them. A frame
// that exists reports false for has, and is an error that says why.
func wantedFrames(frames string, has func(int) bool, problem string) ([]int, error) {
	if frames == "" {
		return nil, nil
	}
	list, _ := framerange.Parse(frames)
	for _, frame := range list {
		if !has(frame) {
			return nil, fmt.Errorf("%w: --frames %q asks for frame %d, which %s", ErrUsage, frames, frame, problem)
		}
	}
	return list, nil
}

// checkCollisions refuses a scene whose frames name one output file twice, with a SceneRuleError:
// the manifest cannot say which frame owns it.
func (p scenePlan) checkCollisions() error {
	owner := map[string]int{}
	for _, frame := range p.frames {
		for _, name := range p.outputs[strconv.Itoa(frame)] {
			if name == noDisplayOutput {
				continue // a frame with no Display: verify reports it as no-display
			}
			if other, taken := owner[name]; taken && other != frame {
				return &SceneRuleError{Rule: RuleOutputCollision, Message: fmt.Sprintf(
					"frames %d and %d both write %s (%s and %s): the manifest cannot say which frame owns it",
					other, frame, name, p.sources[other], p.sources[frame])}
			}
			owner[name] = frame
		}
	}
	return nil
}
