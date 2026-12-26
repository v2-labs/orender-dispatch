package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

var (
	runProgramFlag = bundle.ProceduralFlag{Kind: bundle.KindRunProgram, File: "scene/a.rib", Line: 7, Statement: `Procedural "RunProgram" ["gen" "1"] [0 1 0 1 0 1]`}
	dynamicFlag    = bundle.ProceduralFlag{Kind: bundle.KindDynamicLoad, File: "scene/b.rib", Line: 9, Statement: `Procedural "DynamicLoad" ["gen.so" "1"] [0 1 0 1 0 1]`}
	elfFlag        = bundle.NativeFlag{Path: "textures/plain.bin", Kind: bundle.KindELF}
	machFlag       = bundle.NativeFlag{Path: "textures/mach.dat", Kind: bundle.KindMachO}
	libFlag        = bundle.NativeFlag{Path: "shaders/x.so", Kind: bundle.KindLibraryName}
)

func displayUse(typ string, line int) bundle.DisplayUse {
	return bundle.DisplayUse{Type: typ, File: "scene/a.rib", Line: line, Statement: `Display "output/x.tif" "` + typ + `" "rgba"`}
}

func displayFlag(use bundle.DisplayUse) bundle.NativeFlag {
	return bundle.NativeFlag{Path: use.File, Kind: bundle.KindDisplayType, Statement: bundle.DisplayStatement(use)}
}

func manifestOf(procedurals []bundle.ProceduralFlag, native []bundle.NativeFlag) bundle.Manifest {
	return bundle.Manifest{Procedurals: procedurals, Native: native}
}

func reportOf(procedurals []bundle.ProceduralFlag, native []bundle.NativeFlag, displays ...bundle.DisplayUse) bundle.Report {
	return bundle.Report{Procedurals: procedurals, Native: native, Displays: displays}
}

func refusals(t *testing.T, err error) []Refusal {
	t.Helper()
	var refused *RefusedError
	if !errors.As(err, &refused) || !errors.Is(err, ErrRefused) {
		t.Fatalf("error = %v, want a *RefusedError wrapping ErrRefused", err)
	}
	return refused.Items
}

func TestCheckCodeAllowsABundleWithNoFlags(t *testing.T) {
	if err := CheckCode(manifestOf(nil, nil), reportOf(nil, nil), Options{}); err != nil {
		t.Fatalf("CheckCode of a clean bundle: %v", err)
	}
}

func TestCheckCodeRefusesEveryKindWithoutPermissionAndNamesIt(t *testing.T) {
	m := manifestOf([]bundle.ProceduralFlag{runProgramFlag, dynamicFlag}, []bundle.NativeFlag{elfFlag, machFlag, libFlag})
	err := CheckCode(m, reportOf(m.Procedurals, m.Native), Options{})
	items := refusals(t, err)
	if len(items) != 5 {
		t.Fatalf("refusals = %+v, want one for each of the 5 flags", items)
	}
	text := err.Error()
	for _, want := range []string{
		"scene/a.rib:7", `Procedural "RunProgram"`, "--allow-run-program",
		"scene/b.rib:9", `Procedural "DynamicLoad"`, "--allow-dynamic-load",
		"textures/plain.bin", "elf", "textures/mach.dat", "mach-o", "shaders/x.so", "library-name", "--allow-native-code",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the message lacks %q:\n%s", want, text)
		}
	}
}

func TestEachAllowOptionPermitsOnlyItsOwnKind(t *testing.T) {
	m := manifestOf([]bundle.ProceduralFlag{runProgramFlag, dynamicFlag}, []bundle.NativeFlag{elfFlag})
	r := reportOf(m.Procedurals, m.Native)
	tests := []struct {
		name      string
		opts      Options
		wantLeft  []string // the options still asked for
		wantClean bool
	}{
		{"none", Options{}, []string{"--allow-run-program", "--allow-dynamic-load", "--allow-native-code"}, false},
		{"run program", Options{AllowRunProgram: true}, []string{"--allow-dynamic-load", "--allow-native-code"}, false},
		{"dynamic load", Options{AllowDynamicLoad: true}, []string{"--allow-run-program", "--allow-native-code"}, false},
		{"native code", Options{AllowNativeCode: true}, []string{"--allow-run-program", "--allow-dynamic-load"}, false},
		{"all three", Options{AllowRunProgram: true, AllowDynamicLoad: true, AllowNativeCode: true}, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckCode(m, r, tc.opts)
			if tc.wantClean {
				if err != nil {
					t.Fatalf("everything allowed, error = %v", err)
				}
				return
			}
			var got []string
			for _, item := range refusals(t, err) {
				got = append(got, item.Option)
			}
			if strings.Join(got, " ") != strings.Join(tc.wantLeft, " ") {
				t.Fatalf("options still asked for = %q, want %q", got, tc.wantLeft)
			}
		})
	}
}

func TestCheckCodeUsesTheUnionOfTheManifestAndTheRecomputedFlags(t *testing.T) {
	for name, tc := range map[string]struct {
		m bundle.Manifest
		r bundle.Report
	}{
		"the manifest was hand-edited to empty flags":  {manifestOf(nil, nil), reportOf([]bundle.ProceduralFlag{runProgramFlag}, []bundle.NativeFlag{elfFlag})},
		"the recompute finds nothing the manifest has": {manifestOf([]bundle.ProceduralFlag{runProgramFlag}, []bundle.NativeFlag{elfFlag}), reportOf(nil, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			if items := refusals(t, CheckCode(tc.m, tc.r, Options{})); len(items) != 2 {
				t.Fatalf("refusals = %+v, want the RunProgram and the ELF file", items)
			}
		})
	}
	t.Run("a flag held by both is named once", func(t *testing.T) {
		m := manifestOf([]bundle.ProceduralFlag{runProgramFlag}, []bundle.NativeFlag{elfFlag})
		if items := refusals(t, CheckCode(m, reportOf(m.Procedurals, m.Native), Options{})); len(items) != 2 {
			t.Fatalf("refusals = %+v, want 2", items)
		}
	})
}

func TestCheckCodeLeavesDisplayTypesToStepFour(t *testing.T) {
	use := displayUse("mydriver", 3)
	m := manifestOf(nil, []bundle.NativeFlag{displayFlag(use)})
	if err := CheckCode(m, reportOf(nil, m.Native, use), Options{}); err != nil {
		t.Fatalf("step 3 refused on a provisional display-type flag: %v", err)
	}
}

// installWith is an install whose display directory holds the named driver files.
func installWith(t *testing.T, drivers ...string) openrender.Install {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "displays")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range drivers {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("driver"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return openrender.Install{Home: filepath.Dir(dir), SearchDirs: map[openrender.SearchKind][]string{openrender.SearchDisplay: {dir}}}
}

func TestCheckDisplayTypesDecidesAgainstTheInstall(t *testing.T) {
	tests := []struct {
		name    string
		install openrender.Install
		types   []string
		opts    Options
		refused []string // the types named in the refusal
	}{
		{"every standard type", installWith(t), []string{"file", "tiff", "png", "shadow", "zfile", "tsm"}, Options{}, nil},
		{"a type the install ships", installWith(t, "mydriver.dsply"), []string{"mydriver"}, Options{}, nil},
		{"a type no list holds", installWith(t, "other.dsply"), []string{"mydriver"}, Options{}, []string{"mydriver"}},
		{"openexr without its driver", installWith(t), []string{"openexr"}, Options{}, []string{"openexr"}},
		{"openexr with its driver", installWith(t, "openexr.dsply"), []string{"openexr"}, Options{}, nil},
		{"case matters", installWith(t, "mydriver.dsply"), []string{"MyDriver", "File"}, Options{}, []string{"MyDriver", "File"}},
		{"a slash is never standard", installWith(t, "x.dsply"), []string{"./x", "/abs/x"}, Options{}, []string{"./x", "/abs/x"}},
		{"allowed native code", installWith(t), []string{"mydriver", "openexr"}, Options{AllowNativeCode: true}, nil},
		{"only native code permits a type", installWith(t), []string{"mydriver"}, Options{AllowRunProgram: true, AllowDynamicLoad: true}, []string{"mydriver"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var uses []bundle.DisplayUse
			for i, typ := range tc.types {
				uses = append(uses, displayUse(typ, i+1))
			}
			if len(uses) == 0 {
				t.Fatal("no display")
			}
			// The recompute of step 2 has no install, so its own flags are provisional and are not read.
			err := CheckDisplayTypes(manifestOf(nil, nil), reportOf(nil, nil, uses...), tc.install, tc.opts)
			if len(tc.refused) == 0 {
				if err != nil {
					t.Fatalf("error = %v, want none", err)
				}
				return
			}
			items := refusals(t, err)
			if len(items) != len(tc.refused) {
				t.Fatalf("refusals = %+v, want %q", items, tc.refused)
			}
			for i, typ := range tc.refused {
				if !strings.Contains(items[i].What, `"`+typ+`"`) || !strings.Contains(items[i].What, "scene/a.rib:") || items[i].Option != "--allow-native-code" {
					t.Errorf("refusal %d = %+v, want the type %q, its file and line and --allow-native-code", i, items[i], typ)
				}
			}
		})
	}
}

func TestCheckDisplayTypesDecidesTheManifestsEntriesAgainstTheInstallToo(t *testing.T) {
	install := installWith(t, "mydriver.dsply")
	shipped, unknown := displayUse("mydriver", 3), displayUse("nodriver", 4)
	// The manifest holds both, as collect with no install wrote them, and the report holds neither.
	m := manifestOf(nil, []bundle.NativeFlag{displayFlag(shipped), displayFlag(unknown)})
	items := refusals(t, CheckDisplayTypes(m, reportOf(nil, nil), install, Options{}))
	if len(items) != 1 || !strings.Contains(items[0].What, `"nodriver"`) {
		t.Fatalf("refusals = %+v, want only the type no list holds", items)
	}
	t.Run("an entry the type cannot be read from is refused", func(t *testing.T) {
		broken := bundle.NativeFlag{Path: "scene/a.rib", Kind: bundle.KindDisplayType, Statement: "not a statement"}
		items := refusals(t, CheckDisplayTypes(manifestOf(nil, []bundle.NativeFlag{broken}), reportOf(nil, nil), install, Options{}))
		if len(items) != 1 || !strings.Contains(items[0].What, "scene/a.rib") {
			t.Fatalf("refusals = %+v, want the file named", items)
		}
	})
	t.Run("a display held by both is named once", func(t *testing.T) {
		m := manifestOf(nil, []bundle.NativeFlag{displayFlag(unknown)})
		if items := refusals(t, CheckDisplayTypes(m, reportOf(nil, m.Native, unknown), install, Options{})); len(items) != 1 {
			t.Fatalf("refusals = %+v, want 1", items)
		}
	})
	t.Run("file flags are step three's", func(t *testing.T) {
		if err := CheckDisplayTypes(manifestOf(nil, []bundle.NativeFlag{elfFlag}), reportOf([]bundle.ProceduralFlag{runProgramFlag}, []bundle.NativeFlag{elfFlag}), install, Options{}); err != nil {
			t.Fatalf("step 4 refused on a flag of step 3: %v", err)
		}
	})
}
