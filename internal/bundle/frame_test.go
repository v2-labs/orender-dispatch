package bundle

import (
	"slices"
	"testing"
)

func TestFrameScene(t *testing.T) {
	perFrame := fixtureManifest()
	sequence := fixtureManifest()
	sequence.Scene = Scene{Layout: LayoutSequence, File: "scene/seq.rib"}
	wide := fixtureManifest()
	wide.Scene = Scene{Layout: LayoutPerFrame, Pattern: "scene/a.b.##.rib", Padding: 2}
	tests := []struct {
		name     string
		manifest Manifest
		frame    int
		want     string
	}{
		{"per-frame, padded", perFrame, 7, "scene/shot.0007.rib"},
		{"per-frame, wider than the padding", perFrame, 12345, "scene/shot.12345.rib"},
		{"per-frame, the hashes are the first run", wide, 3, "scene/a.b.03.rib"},
		{"per-frame, a negative frame", perFrame, -2, "scene/shot.-002.rib"},
		{"sequence, every frame is the one file", sequence, 7, "scene/seq.rib"},
	}
	for _, tc := range tests {
		if got := tc.manifest.FrameScene(tc.frame); got != tc.want {
			t.Errorf("%s: FrameScene(%d) = %q, want %q", tc.name, tc.frame, got, tc.want)
		}
	}
}

func TestFrameOutputs(t *testing.T) {
	m := fixtureManifest()
	if got, want := m.FrameOutputs(2), []string{"output/shot.0002.tif"}; !slices.Equal(got, want) {
		t.Errorf("FrameOutputs(2) = %v, want %v", got, want)
	}
	if got := m.FrameOutputs(9); len(got) != 0 {
		t.Errorf("FrameOutputs(9) = %v, want none for a frame that is not in the manifest", got)
	}
}
