package cli_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// What a flagged scene can hold, each part on a line of its own, and how a report quotes it (the
// scanner keeps no numbers, so the bound array shows empty).
const (
	runProgramLine  = `Procedural "RunProgram" ["gen" "1 2"] [0 1 0 1 0 1]`
	dynamicLoadLine = `Procedural "DynamicLoad" ["gen.so" "1 2"] [0 1 0 1 0 1]`

	runProgramQuoted  = `Procedural "RunProgram" [ "gen" "1 2" ] [ ]`
	dynamicLoadQuoted = `Procedural "DynamicLoad" [ "gen.so" "1 2" ] [ ]`
)

// elfFile is an empty ELF64 shared object: debug/elf takes it, so collect flags it.
func elfFile() []byte {
	h := make([]byte, 64)
	copy(h, "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(h[16:], 3)
	binary.LittleEndian.PutUint16(h[18:], 0x3e)
	binary.LittleEndian.PutUint32(h[20:], 1)
	binary.LittleEndian.PutUint16(h[52:], 64)
	binary.LittleEndian.PutUint16(h[54:], 56)
	binary.LittleEndian.PutUint16(h[58:], 64)
	return h
}

// flaggedScene is what to put in a scene.
type flaggedScene struct {
	displayType string
	runProgram  bool
	dynamicLoad bool
	elf         bool
}

// newFlaggedRig collects a sequence bundle of one frame that holds what scene says.
func newFlaggedRig(t *testing.T, scene flaggedScene) *runRig {
	t.Helper()
	src := t.TempDir()
	if scene.displayType == "" {
		scene.displayType = "file"
	}
	var world strings.Builder
	if scene.elf {
		if err := os.WriteFile(filepath.Join(src, "plain.bin"), elfFile(), 0o644); err != nil {
			t.Fatal(err)
		}
		world.WriteString("    Surface \"s\" \"string blob\" [\"" + filepath.Join(src, "plain.bin") + "\"]\n")
	}
	if scene.runProgram {
		world.WriteString("    " + runProgramLine + "\n")
	}
	if scene.dynamicLoad {
		world.WriteString("    " + dynamicLoadLine + "\n")
	}
	text := "FrameBegin 1\n  Display \"output/s.#3f.tif\" \"" + scene.displayType + "\" \"rgba\"\n  Format 64 48 1\n  WorldBegin\n" + world.String() + "  WorldEnd\nFrameEnd\n"
	file := filepath.Join(src, "main.rib")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return newRunRig(t, "bundle", okScript(), func(o *bundle.CollectOptions) {
		o.Layout, o.Scenes, o.Shaders, o.Textures, o.Name = bundle.LayoutSequence, []string{file}, nil, nil, "main"
	})
}

func (r *runRig) args(t *testing.T, extra ...string) []string {
	t.Helper()
	return append(append(capacity(t, 1, 2), extra...), "--openrender-home", r.home, r.dir)
}

// started is every tool the stub recorded, the probe of the version included.
func (r *runRig) started(t *testing.T) []teststub.Record {
	t.Helper()
	return teststub.ReadRecords(t, r.record)
}

// requireRefused checks the exit status, that nothing started and that stderr holds every part.
func requireRefused(t *testing.T, r *runRig, got outcome, want ...string) {
	t.Helper()
	if got.code != cli.ExitRefused {
		t.Fatalf("exit %d, want %d (refused)\n%s", got.code, cli.ExitRefused, got.stderr)
	}
	if records := r.started(t); len(records) != 0 {
		t.Fatalf("a process was started before the refusal: %+v", records)
	}
	for _, part := range want {
		if !strings.Contains(got.stderr, part) {
			t.Errorf("the message lacks %q:\n%s", part, got.stderr)
		}
	}
}

// requireRan checks the run went through and the stub was used, so that "nothing started" in the
// refusals proves the refusal and not a stub that never records.
func requireRan(t *testing.T, r *runRig, got outcome) {
	t.Helper()
	if got.code != 0 {
		t.Fatalf("exit %d, want 0\n%s", got.code, got.stderr)
	}
	if len(r.started(t)) == 0 {
		t.Fatal("the run succeeded and the stub recorded nothing: the control proves nothing")
	}
}

func TestRunRefusesFlaggedCodeBeforeAnyProcess(t *testing.T) {
	tests := []struct {
		name  string
		scene flaggedScene
		want  []string
	}{
		{"RunProgram", flaggedScene{runProgram: true}, []string{runProgramQuoted, "scene/main.rib:", "--allow-run-program"}},
		{"DynamicLoad", flaggedScene{dynamicLoad: true}, []string{dynamicLoadQuoted, "scene/main.rib:", "--allow-dynamic-load"}},
		{"an ELF file", flaggedScene{elf: true}, []string{"textures/plain.bin", "elf", "--allow-native-code"}},
		{"all three", flaggedScene{runProgram: true, dynamicLoad: true, elf: true}, []string{runProgramQuoted, dynamicLoadQuoted, "textures/plain.bin", "--allow-run-program", "--allow-dynamic-load", "--allow-native-code"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFlaggedRig(t, tc.scene)
			requireRefused(t, r, r.run(t, r.deps(), r.args(t)...), tc.want...)
		})
	}
}

func TestEachAllowOptionPermitsOnlyItsOwnKind(t *testing.T) {
	all := flaggedScene{runProgram: true, dynamicLoad: true, elf: true}
	tests := []struct {
		name       string
		allow      []string
		stillAsked []string
		notAsked   []string
	}{
		{"--allow-run-program", []string{"--allow-run-program"}, []string{"--allow-dynamic-load", "--allow-native-code"}, []string{"--allow-run-program"}},
		{"--allow-dynamic-load", []string{"--allow-dynamic-load"}, []string{"--allow-run-program", "--allow-native-code"}, []string{"--allow-dynamic-load"}},
		{"--allow-native-code", []string{"--allow-native-code"}, []string{"--allow-run-program", "--allow-dynamic-load"}, []string{"--allow-native-code"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFlaggedRig(t, all)
			got := r.run(t, r.deps(), r.args(t, tc.allow...)...)
			requireRefused(t, r, got, tc.stillAsked...)
			for _, option := range tc.notAsked {
				if strings.Contains(got.stderr, "permit it with "+option) {
					t.Errorf("%s was given and is still asked for:\n%s", option, got.stderr)
				}
			}
		})
	}
	t.Run("all three together", func(t *testing.T) {
		r := newFlaggedRig(t, all)
		requireRan(t, r, r.run(t, r.deps(), r.args(t, "--allow-run-program", "--allow-dynamic-load", "--allow-native-code")...))
	})
}

func TestRunRefusesWhatTheManifestNoLongerSays(t *testing.T) {
	r := newFlaggedRig(t, flaggedScene{runProgram: true, elf: true})
	path := filepath.Join(r.dir, bundle.ManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := bundle.DecodeManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Procedurals) == 0 || len(m.Native) == 0 {
		t.Fatalf("the collected manifest has no flags to hand-edit away: %+v %+v", m.Procedurals, m.Native)
	}
	m.Procedurals, m.Native = []bundle.ProceduralFlag{}, []bundle.NativeFlag{}
	if data, err = m.Encode(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	requireRefused(t, r, r.run(t, r.deps(), r.args(t)...), runProgramQuoted, "textures/plain.bin", "--allow-run-program", "--allow-native-code")
}

func TestRunDecidesDisplayTypesAgainstTheInstallAtStepFour(t *testing.T) {
	tests := []struct {
		name    string
		typ     string
		drivers []string
		allow   []string
		refused bool
	}{
		{"a type the install ships is not refused although the built-in list lacks it", "mydriver", []string{"mydriver.dsply"}, nil, false},
		{"a type no list holds is refused", "mydriver", nil, nil, true},
		{"a built-in type whose driver the install lacks is refused", "openexr", nil, nil, true},
		{"a built-in type whose driver the install ships runs", "openexr", []string{"openexr.dsply"}, nil, false},
		{"a standard type that needs no driver runs", "tiff", nil, nil, false},
		{"--allow-native-code permits an unknown type", "mydriver", nil, []string{"--allow-native-code"}, false},
		{"another allow option does not", "mydriver", nil, []string{"--allow-run-program", "--allow-dynamic-load"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFlaggedRig(t, flaggedScene{displayType: tc.typ})
			displays := filepath.Join(r.home, "displays")
			for _, name := range tc.drivers {
				if err := os.WriteFile(filepath.Join(displays, name), []byte("driver"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := r.run(t, r.deps(), r.args(t, tc.allow...)...)
			if tc.refused {
				requireRefused(t, r, got, `"`+tc.typ+`"`, "scene/main.rib:", "--allow-native-code")
				return
			}
			requireRan(t, r, got)
		})
	}
}

func TestStepThreeRefusesBeforeTheInstallIsLookedFor(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-openrender-here")
	t.Run("a procedural is refused (exit 6) whether or not an install exists", func(t *testing.T) {
		r := newFlaggedRig(t, flaggedScene{runProgram: true})
		got := r.run(t, r.deps(), append(capacity(t, 1, 2), "--openrender-home", missing, r.dir)...)
		requireRefused(t, r, got, runProgramQuoted)
	})
	t.Run("a display type is decided after locating, so no install is exit 7", func(t *testing.T) {
		r := newFlaggedRig(t, flaggedScene{displayType: "mydriver"})
		got := r.run(t, r.deps(), append(capacity(t, 1, 2), "--openrender-home", missing, r.dir)...)
		if got.code != cli.ExitEnvironment {
			t.Fatalf("exit %d, want %d (no install to decide against)\n%s", got.code, cli.ExitEnvironment, got.stderr)
		}
		if records := r.started(t); len(records) != 0 {
			t.Fatalf("a process was started: %+v", records)
		}
	})
}

func TestARunOfACleanBundleIsNotRefused(t *testing.T) {
	r := newFlaggedRig(t, flaggedScene{})
	got := r.run(t, r.deps(), r.args(t)...)
	requireRan(t, r, got)
	if strings.Contains(got.stderr, "permit it with") {
		t.Errorf("a clean bundle is asked for a permission:\n%s", got.stderr)
	}
}
