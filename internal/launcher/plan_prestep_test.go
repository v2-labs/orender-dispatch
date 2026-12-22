package launcher

import (
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// prestepManifest holds two shader entries (one of each format) and two texture entries.
func prestepManifest() bundle.Manifest {
	m := testManifest()
	m.Presteps = bundle.Presteps{
		Shaders: []bundle.ShaderJob{
			{Source: "wood.sl", Output: "wood.rslo", Format: bundle.FormatRslo, Includes: []string{}},
			{Source: "marble.sl", Output: "marble.slo", Format: bundle.FormatSlo, Includes: []string{}},
		},
		Textures: []bundle.TextureJob{
			{Input: "wood.tif", Output: "wood.tx", Mode: bundle.ModeTexture, Options: []string{"-filter", "box"}},
			{Input: "sun.tif", Output: "sun.shd", Mode: bundle.ModeShadow, Options: []string{}},
		},
	}
	return m
}

func preRequest(mode Mode, root string) Request {
	return Request{Mode: mode, BundleRoot: root, GeneratedDir: root + "/generated", OpenRenderHome: HomeAuto}
}

func TestPlanShadersRunsOshaderForEveryEntryInOrder(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	m := prestepManifest()
	root := writeBundle(t, m)
	plan, err := NewPlan(preRequest(ModeShaders, root), m, install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Command{
		{Argv: []string{install.Oshader, "-I", "shaders", "-o", "generated/shaders/wood.rslo", "shaders/wood.sl"}, ExpectedOutputs: []string{"generated/shaders/wood.rslo"}},
		{Argv: []string{install.Oshader, "-I", "shaders", "--jit", "-o", "generated/shaders/marble.slo", "shaders/marble.sl"}, ExpectedOutputs: []string{"generated/shaders/marble.slo"}},
	}
	if len(plan.Commands) != len(want) {
		t.Fatalf("%d commands, want %d: %+v", len(plan.Commands), len(want), plan.Commands)
	}
	for i := range want {
		if !slices.Equal(plan.Commands[i].Argv, want[i].Argv) || !slices.Equal(plan.Commands[i].ExpectedOutputs, want[i].ExpectedOutputs) {
			t.Errorf("command %d = %+v, want %+v", i, plan.Commands[i], want[i])
		}
	}
	for _, command := range plan.Commands {
		if n := strings.Count(strings.Join(command.Argv, " "), " -I "); n != 1 {
			t.Errorf("%v passes -I %d times; only -I shaders is allowed", command.Argv, n)
		}
	}
}

func TestPlanTexturesRunsOtexmakeForEveryEntryInOrder(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	m := prestepManifest()
	root := writeBundle(t, m)
	plan, err := NewPlan(preRequest(ModeTextures, root), m, install, workerEnv(), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Command{
		{Argv: []string{install.Otexmake, "-filter", "box", "textures/wood.tif", "generated/textures/wood.tx"}, ExpectedOutputs: []string{"generated/textures/wood.tx"}},
		{Argv: []string{install.Otexmake, "-shadow", "textures/sun.tif", "generated/textures/sun.shd"}, ExpectedOutputs: []string{"generated/textures/sun.shd"}},
	}
	if len(plan.Commands) != len(want) {
		t.Fatalf("%d commands, want %d: %+v", len(plan.Commands), len(want), plan.Commands)
	}
	for i := range want {
		if !slices.Equal(plan.Commands[i].Argv, want[i].Argv) || !slices.Equal(plan.Commands[i].ExpectedOutputs, want[i].ExpectedOutputs) {
			t.Errorf("command %d = %+v, want %+v", i, plan.Commands[i], want[i])
		}
	}
}

func TestOtexmakeModeFlags(t *testing.T) {
	// The mode of an entry is the flag of otexmake: texture is its default and has none.
	install := fakeInstall(t, teststub.SelfContained)
	for mode, flag := range map[string]string{bundle.ModeTexture: "", bundle.ModeShadow: "-shadow", bundle.ModeEnvLatLong: "-envlatl", bundle.ModeEnvCube: "-envcube"} {
		m := testManifest()
		m.Presteps = bundle.Presteps{Shaders: []bundle.ShaderJob{}, Textures: []bundle.TextureJob{{Input: "a.tif", Output: "a.tx", Mode: mode, Options: []string{"-x", "1"}}}}
		plan, err := NewPlan(preRequest(ModeTextures, writeBundle(t, m)), m, install, nil, osStat{})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{install.Otexmake}
		if flag != "" {
			want = append(want, flag)
		}
		want = append(want, "-x", "1", "textures/a.tif", "generated/textures/a.tx")
		if got := plan.Commands[0].Argv; !slices.Equal(got, want) {
			t.Errorf("mode %s: Argv = %q, want %q", mode, got, want)
		}
	}
}

func TestPrestepPlansHaveTheRulesOfRender(t *testing.T) {
	install := fakeInstall(t, teststub.FHS)
	m := prestepManifest()
	root := writeBundle(t, m)
	for _, mode := range []Mode{ModeShaders, ModeTextures} {
		plan, err := NewPlan(preRequest(mode, root), m, install, workerEnv(), osStat{})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Dir != root {
			t.Errorf("%s: Dir = %q, want the bundle root", mode, plan.Dir)
		}
		parseRC(t, plan.RCLines)
		for _, entry := range plan.Env {
			name, _, _ := strings.Cut(entry, "=")
			if slices.Contains(scrubbed, name) || name == "ORENDERHOME" {
				t.Errorf("%s: Env holds %q", mode, entry)
			}
		}
		if !slices.Contains(plan.RemovedEnv, "SHADERS_INCLUDE") || !slices.Contains(plan.RemovedEnv, "PPINC") {
			t.Errorf("%s: RemovedEnv = %v, want SHADERS_INCLUDE and PPINC among them", mode, plan.RemovedEnv)
		}
	}
}

func TestPrestepModesWithNoEntriesPlanNothing(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	m := testManifest()
	m.Presteps = bundle.Presteps{Shaders: []bundle.ShaderJob{}, Textures: []bundle.TextureJob{}}
	for _, mode := range []Mode{ModeShaders, ModeTextures} {
		plan, err := NewPlan(preRequest(mode, writeBundle(t, m)), m, install, nil, osStat{})
		if err != nil || len(plan.Commands) != 0 {
			t.Errorf("%s: %d commands, error %v; want none", mode, len(plan.Commands), err)
		}
	}
}

func TestPrestepPlanRefusesAnIncompleteInstallToo(t *testing.T) {
	install := fakeInstall(t, teststub.SelfContained)
	install.Home = ""
	m := prestepManifest()
	if _, err := NewPlan(preRequest(ModeShaders, writeBundle(t, m)), m, install, nil, osStat{}); err == nil {
		t.Fatal("an install with no home was accepted")
	}
}
