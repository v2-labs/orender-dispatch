package bundle

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseTextureSpec(t *testing.T) {
	good := []struct {
		arg  string
		want TextureSpec
	}{
		{"wood.tif=wood.tx", TextureSpec{"wood.tif", "wood.tx", ModeTexture}},
		{"/a/b/wood.tif=wood.tx,mode=shadow", TextureSpec{"/a/b/wood.tif", "wood.tx", ModeShadow}},
		{"sky.hdr=sky.env,mode=envlatl", TextureSpec{"sky.hdr", "sky.env", ModeEnvLatLong}},
		{"cube.tif=cube.env,mode=envcube", TextureSpec{"cube.tif", "cube.env", ModeEnvCube}},
		{"a=b,mode=texture", TextureSpec{"a", "b", ModeTexture}},
	}
	for _, tc := range good {
		got, err := ParseTextureSpec(tc.arg)
		if err != nil {
			t.Errorf("ParseTextureSpec(%q): %v", tc.arg, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseTextureSpec(%q) = %+v, want %+v", tc.arg, got, tc.want)
		}
	}
	bad := []struct{ arg, mention string }{
		{"wood.tif", "="},
		{"=wood.tx", "input"},
		{"wood.tif=", "output"},
		{"wood.tif=a/b.tx", "output"},
		{"wood.tif=wood.tx,mode=cube", "cube"},
		{"wood.tif=wood.tx,mode=", "mode"},
		{"wood.tif=wood.tx,speed=fast", "speed"},
		{"wood.tif=wood.tx,mode=shadow,mode=texture", "mode"},
		{"wood.tif=a=b", "wood.tif=a=b"},
		{"", "--texture"},
	}
	for _, tc := range bad {
		_, err := ParseTextureSpec(tc.arg)
		if !errors.Is(err, ErrUsage) {
			t.Errorf("ParseTextureSpec(%q) error = %v, want ErrUsage", tc.arg, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.mention) {
			t.Errorf("ParseTextureSpec(%q) error %q does not mention %q", tc.arg, err, tc.mention)
		}
	}
}

func TestCheckTextureOptions(t *testing.T) {
	spec := []TextureSpec{{"a.tif", "a.tx", ModeTexture}}
	tests := []struct {
		name    string
		specs   []TextureSpec
		options []string
		mention string // empty: accepted
	}{
		{"no option, no texture", nil, nil, ""},
		{"no option, a texture", spec, nil, ""},
		{"options and a texture", spec, []string{"-filter", "box"}, ""},
		{"an empty option", spec, []string{"-filter", ""}, "--texture-option"},
		{"an option and no texture", nil, []string{"-filter"}, "-filter"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTextureOptions(tc.specs, tc.options)
			if tc.mention == "" {
				if err != nil {
					t.Fatalf("error = %v, want none", err)
				}
				return
			}
			if !errors.Is(err, ErrUsage) {
				t.Fatalf("error = %v, want ErrUsage", err)
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %q does not name %q", err, tc.mention)
			}
		})
	}
}

func TestAddTexturesCopiesInputsAndCarriesTheOptionsInOrder(t *testing.T) {
	src := sourceTree(t, map[string]string{"in/wood.tif": "wood", "other/sky.hdr": "sky"})
	root := newBundleRoot(t)
	a := newAssets(root, nil)
	specs := []TextureSpec{
		{Input: filepath.Join(src, "in/wood.tif"), Output: "wood.tx", Mode: ModeTexture},
		{Input: filepath.Join(src, "other/sky.hdr"), Output: "sky.env", Mode: ModeEnvLatLong},
	}
	jobs, err := a.addTextures(specs, []string{"-filter", "box", "-smode", "clamp"})
	if err != nil {
		t.Fatalf("addTextures: %v", err)
	}
	wantOptions := []string{"-filter", "box", "-smode", "clamp"}
	want := []TextureJob{
		{Input: "wood.tif", Output: "wood.tx", Mode: ModeTexture, Options: wantOptions},
		{Input: "sky.hdr", Output: "sky.env", Mode: ModeEnvLatLong, Options: wantOptions},
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs = %+v", jobs)
	}
	for i := range want {
		if jobs[i].Input != want[i].Input || jobs[i].Output != want[i].Output || jobs[i].Mode != want[i].Mode || !slices.Equal(jobs[i].Options, wantOptions) {
			t.Errorf("job %d = %+v, want %+v", i, jobs[i], want[i])
		}
	}
	jobs[0].Options[0] = "changed"
	if jobs[1].Options[0] != "-filter" {
		t.Error("the jobs share one options slice")
	}
	if got, want := treeFiles(t, root), []string{"textures/sky.hdr", "textures/wood.tif"}; !slices.Equal(got, want) {
		t.Fatalf("the bundle holds %v, want %v", got, want)
	}
}

func TestAddTexturesWithNoOptionGivesEmptyOptions(t *testing.T) {
	src := sourceTree(t, map[string]string{"wood.tif": "wood"})
	jobs, err := newAssets(newBundleRoot(t), nil).addTextures([]TextureSpec{{Input: filepath.Join(src, "wood.tif"), Output: "wood.tx", Mode: ModeTexture}}, nil)
	if err != nil {
		t.Fatalf("addTextures: %v", err)
	}
	if len(jobs) != 1 || jobs[0].Options == nil || len(jobs[0].Options) != 0 {
		t.Fatalf("jobs = %+v, want one job with empty, non-nil options", jobs)
	}
}

func TestAddTexturesRefusesTwoInputsWithOneBaseName(t *testing.T) {
	src := sourceTree(t, map[string]string{"a/wood.tif": "1", "b/wood.tif": "2"})
	_, err := newAssets(newBundleRoot(t), nil).addTextures([]TextureSpec{
		{Input: filepath.Join(src, "a/wood.tif"), Output: "a.tx", Mode: ModeTexture},
		{Input: filepath.Join(src, "b/wood.tif"), Output: "b.tx", Mode: ModeTexture},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(src, "a/wood.tif")) || !strings.Contains(err.Error(), filepath.Join(src, "b/wood.tif")) {
		t.Fatalf("error = %v, want one that names both sources", err)
	}
}

func TestAddTexturesRefusesAMissingInput(t *testing.T) {
	_, err := newAssets(newBundleRoot(t), nil).addTextures([]TextureSpec{{Input: "/no/such/wood.tif", Output: "w.tx", Mode: ModeTexture}}, nil)
	if err == nil || !strings.Contains(err.Error(), "/no/such/wood.tif") {
		t.Fatalf("error = %v, want one that names the input", err)
	}
}
