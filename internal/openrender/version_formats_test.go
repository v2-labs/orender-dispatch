package openrender

import (
	"context"
	"testing"
)

// openRender's version has three shapes since its #447: a development build 1.4.0-dev.0.18, a
// nightly 1.4.0-nightly.20261224 and a release 1.4.0. The version is an opaque word to this tool.
var openRenderVersions = []string{"1.4.0-dev.0.18", "1.4.0-nightly.20261224", "1.4.0"}

func TestProbeVersionReadsEveryOpenRenderVersionFormat(t *testing.T) {
	if len(openRenderVersions) == 0 {
		t.Fatal("empty table")
	}
	for _, want := range openRenderVersions {
		t.Run(want, func(t *testing.T) {
			run := &fakeRunner{output: banner + "openRender - Open Rendering Tools " + want + " (Adheres to the RenderMan Standard)\n"}
			got, err := ProbeVersion(context.Background(), run, "/opt/or/bin/orender")
			if err != nil {
				t.Fatalf("ProbeVersion error: %v", err)
			}
			if got != want {
				t.Fatalf("version = %q, want %q", got, want)
			}
		})
	}
}
