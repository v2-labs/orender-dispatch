package bundle

import "testing"

// The three shapes of openRender's version since its #447: the manifest takes any version with
// no space or control character.
func TestManifestAcceptsEveryOpenRenderVersionFormat(t *testing.T) {
	versions := []string{"1.4.0-dev.0.18", "1.4.0-nightly.20261224", "1.4.0"}
	for _, version := range versions {
		t.Run(version, func(t *testing.T) {
			m := validManifest()
			m.OpenRenderVersion = version
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate refused %q: %v", version, err)
			}
			encoded, err := m.Encode()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := DecodeManifest(encoded)
			if err != nil {
				t.Fatalf("DecodeManifest refused the manifest of %q: %v", version, err)
			}
			if decoded.OpenRenderVersion != version {
				t.Errorf("the version reads back as %q, want %q", decoded.OpenRenderVersion, version)
			}
		})
	}
}
