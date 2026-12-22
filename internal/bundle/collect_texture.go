package bundle

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// TextureSpec is one texture bake job of a collect: an input image, the name of the baked file
// and the bake mode.
type TextureSpec struct {
	Input  string
	Output string
	Mode   string
}

// ParseTextureSpec reads one --texture argument, <in>=<out>[,mode=<mode>]. The mode is texture,
// shadow, envlatl or envcube, and texture when it is not given. Every failure wraps ErrUsage.
func ParseTextureSpec(arg string) (TextureSpec, error) {
	fail := func(format string, args ...any) (TextureSpec, error) {
		return TextureSpec{}, fmt.Errorf("%w: --texture %q: %s", ErrUsage, arg, fmt.Sprintf(format, args...))
	}
	if arg == "" {
		return fail("expected <in>=<out>[,mode=<mode>]")
	}
	head, rest, hasOptions := strings.Cut(arg, ",")
	input, output, found := strings.Cut(head, "=")
	switch {
	case !found:
		return fail("expected <in>=<out>[,mode=<mode>]: there is no =")
	case input == "":
		return fail("the input image is empty")
	case output == "":
		return fail("the output name is empty")
	case strings.ContainsAny(output, "/=") || pathProblem(output) != "":
		return fail("the output must be a file name: no slash, no =, no colon and no control character")
	}
	spec := TextureSpec{Input: input, Output: output, Mode: ModeTexture}
	if !hasOptions {
		return spec, nil
	}
	seenMode := false
	for _, pair := range strings.Split(rest, ",") {
		key, value, ok := strings.Cut(pair, "=")
		switch {
		case !ok || key != "mode":
			return fail("%q is not a known setting: only mode=<mode> is", pair)
		case seenMode:
			return fail("mode is given twice")
		case value == "":
			return fail("mode has no value")
		}
		seenMode = true
		switch value {
		case ModeTexture, ModeShadow, ModeEnvLatLong, ModeEnvCube:
			spec.Mode = value
		default:
			return fail("mode %q is not texture, shadow, envlatl or envcube", value)
		}
	}
	return spec, nil
}

// checkTextureOptions refuses an empty --texture-option, and options given with no --texture.
// Both wrap ErrUsage.
func checkTextureOptions(specs []TextureSpec, options []string) error {
	for i, option := range options {
		if option == "" {
			return fmt.Errorf("%w: --texture-option number %d is empty", ErrUsage, i+1)
		}
	}
	if len(options) > 0 && len(specs) == 0 {
		return fmt.Errorf("%w: --texture-option %q needs at least one --texture", ErrUsage, options[0])
	}
	return nil
}

// addTextures copies the input of each spec into textures/ and returns the pre-step entries,
// each carrying its own copy of the options, in order. Two inputs with one base name are an
// error that names both.
func (a *assets) addTextures(specs []TextureSpec, options []string) ([]TextureJob, error) {
	jobs := make([]TextureJob, 0, len(specs))
	for _, spec := range specs {
		abs, err := filepath.Abs(spec.Input)
		if err != nil {
			return nil, err
		}
		if !regularFile(abs) {
			return nil, fmt.Errorf("bundle: the texture input %s is not a file", spec.Input)
		}
		name := filepath.Base(abs)
		if err := a.addFile(abs, path.Join(TexturesDir, name)); err != nil {
			return nil, err
		}
		jobs = append(jobs, TextureJob{Input: name, Output: spec.Output, Mode: spec.Mode, Options: append([]string{}, slices.Clone(options)...)})
	}
	return jobs, nil
}
