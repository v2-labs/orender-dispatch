package cli

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// --openrender-version takes the three shapes of openRender's version since its #447, and the
// bundle written with each of them verifies and shows it as given.
func TestBundleCollectAcceptsEveryOpenRenderVersionFormat(t *testing.T) {
	versions := []string{"1.4.0-dev.0.18", "1.4.0-nightly.20261224", "1.4.0"}
	for _, version := range versions {
		t.Run(version, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "b")
			collect := runMain(t, "t", "bundle", "collect", "--openrender-version", version, "--out", out,
				bundleTestdata(t, "scene-per-frame/shot.0001.rib"))
			if collect.code != ExitOK {
				t.Fatalf("collect: code %d\nstdout: %s\nstderr: %s", collect.code, collect.stdout, collect.err)
			}
			if verify := runMain(t, "t", "bundle", "verify", out); verify.code != ExitOK {
				t.Fatalf("verify: code %d\nstdout: %s\nstderr: %s", verify.code, verify.stdout, verify.err)
			}
			show := runMain(t, "t", "bundle", "show", "--json", out)
			var summary struct {
				OpenRenderVersion string `json:"openrender_version"`
			}
			if err := json.Unmarshal([]byte(show.stdout), &summary); err != nil || summary.OpenRenderVersion != version {
				t.Fatalf("show reports %q (%v), want %q", summary.OpenRenderVersion, err, version)
			}
		})
	}
}
