package runner

import (
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/pathmap"
	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

func posixRule(source, destination string) pathmap.Rule {
	return pathmap.Rule{SourcePathFormat: pathmap.FormatPOSIX, SourcePath: source, DestinationPath: destination}
}

func windowsRule(source, destination string) pathmap.Rule {
	return pathmap.Rule{SourcePathFormat: pathmap.FormatWindows, SourcePath: source, DestinationPath: destination}
}

func renderRules(rules ...pathmap.Rule) *pathmap.Rules {
	return &pathmap.Rules{Version: pathmap.Version, Rules: rules}
}

// TestTheRulesAdapterMeetsThePathMapperContract runs the shared suite (T145) against the adapter
// of the rules, and against the one that maps nothing.
func TestTheRulesAdapterMeetsThePathMapperContract(t *testing.T) {
	unmatched := []string{"/other/job", "/Volumes/render2/job", "relative/x", "/Volumes"}
	t.Run("rules", func(t *testing.T) {
		teststub.MapperContract(t, func(*testing.T) teststub.Mapper {
			return NewRulesMapper(renderRules(posixRule("/Volumes/render", "/mnt/render"), posixRule("/Volumes/render/shows/a", "/srv/a")))
		}, unmatched)
	})
	t.Run("a WINDOWS rule alone", func(t *testing.T) {
		teststub.MapperContract(t, func(*testing.T) teststub.Mapper {
			return NewRulesMapper(renderRules(windowsRule(`C:\render`, "/mnt/render")))
		}, append([]string{"/Volumes/render/x"}, unmatched...))
	})
	t.Run("no rules", func(t *testing.T) {
		teststub.MapperContract(t, func(*testing.T) teststub.Mapper { return NewRulesMapper(nil) }, append([]string{"/Volumes/render/x"}, unmatched...))
	})
}

func TestTheRulesAdapterMapsWithTheRules(t *testing.T) {
	m := NewRulesMapper(renderRules(posixRule("/Volumes/render", "/mnt/render"), posixRule("/Volumes/render/shows/a", "/srv/a")))
	for in, want := range map[string]string{
		"/Volumes/render/job/scene": "/mnt/render/job/scene",
		"/Volumes/render/shows/a/x": "/srv/a/x",
		"/Volumes/render2/job":      "/Volumes/render2/job",
		"/Volumes//render///job":    "/mnt/render/job",
		"/Volumes/render/":          "/mnt/render/",
	} {
		if got := m.Map(in); got != want {
			t.Errorf("Map(%q) = %q, want %q", in, got, want)
		}
	}
}

// mappedParams are the parameters of the test template with the rules applied, the bundle at
// /Volumes/render/shows/a/shot.
func mappedParams(t *testing.T, overrides map[string]string, rules ...pathmap.Rule) *Params {
	t.Helper()
	p, err := NewParams(ParamInput{
		Job: testJob(), Overrides: overrides, BundleRoot: "/Volumes/render/shows/a/shot",
		Mapper: NewRulesMapper(renderRules(rules...)),
	})
	if err != nil {
		t.Fatalf("NewParams: %v", err)
	}
	return p
}

func TestOnlyPathParametersAreMappedWhenParamIsResolved(t *testing.T) {
	// A STRING parameter that holds a path under a rule's source is still not mapped, and neither
	// is the number of frames.
	p := mappedParams(t, map[string]string{"OpenRenderHome": "/Volumes/render/ir", "Frames": "1-3"}, posixRule("/Volumes/render", "/mnt/render"))
	got, err := p.Resolve("{{Param.BundleRoot}}|{{Param.OutputDir}}|{{Param.GeneratedDir}}|{{Param.OpenRenderHome}}|{{Param.Frames}}", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "/mnt/render/shows/a/shot|/mnt/render/shows/a/shot/output|/mnt/render/shows/a/shot/generated|/Volumes/render/ir|1-3"
	if got != want {
		t.Errorf("Resolve = %q\nwant      %q", got, want)
	}
}

func TestRawParamIsNeverMappedByTheRules(t *testing.T) {
	p := mappedParams(t, nil, posixRule("/Volumes/render", "/mnt/render"))
	got, err := p.Resolve("{{RawParam.BundleRoot}}|{{RawParam.OutputDir}}|{{RawParam.GeneratedDir}}", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "/Volumes/render/shows/a/shot|/Volumes/render/shows/a/shot/output|/Volumes/render/shows/a/shot/generated"
	if got != want {
		t.Errorf("Resolve = %q\nwant      %q", got, want)
	}
}

func TestARelativePathValueIsJoinedWithTheBundleThenCleanedThenMapped(t *testing.T) {
	p := mappedParams(t, map[string]string{"OutputDir": "../out/./frames/", "GeneratedDir": "gen/../gen2"},
		posixRule("/Volumes/render", "/mnt/render"))
	got, err := p.Resolve("{{Param.OutputDir}}|{{Param.GeneratedDir}}", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "/mnt/render/shows/a/out/frames|/mnt/render/shows/a/shot/gen2"
	if got != want {
		t.Errorf("Resolve = %q\nwant      %q", got, want)
	}
	// The value as it was given is what the identity of a run is made from: no mapping, no join.
	if g := p.Given()["OutputDir"]; g != "../out/./frames/" {
		t.Errorf("Given OutputDir = %q", g)
	}
}

func TestAPathNoRuleAppliesToIsResolvedAsItIs(t *testing.T) {
	p := mappedParams(t, map[string]string{"OutputDir": "/elsewhere/out"}, posixRule("/Volumes/render2", "/mnt/render"))
	got, err := p.Resolve("{{Param.BundleRoot}}|{{Param.OutputDir}}", nil)
	if err != nil || got != "/Volumes/render/shows/a/shot|/elsewhere/out" {
		t.Errorf("Resolve = %q, %v", got, err)
	}
}

func TestTheActionArgumentsCarryTheMappedPaths(t *testing.T) {
	p := mappedParams(t, nil, posixRule("/Volumes/render/shows/a", "/srv/a"))
	render := testJob().Steps[len(testJob().Steps)-1].Script.Actions.OnRun
	argv, err := p.ResolveAction(render, map[string]int{"Frame": 3})
	if err != nil {
		t.Fatalf("ResolveAction: %v", err)
	}
	line := strings.Join(argv, " ")
	for _, want := range []string{"--bundle /srv/a/shot ", "--output /srv/a/shot/output ", "--generated /srv/a/shot/generated "} {
		if !strings.Contains(line+" ", want) {
			t.Errorf("argv %q lacks %q", line, want)
		}
	}
}

// warnRun runs the three-task graph with the options and returns the warnings and the run log.
func warnRun(t *testing.T, options Options) ([]*progress.WarningEvent, string) {
	t.Helper()
	rig := newSchedRig(t, 1, nil)
	cfg := rig.r.cfg
	options.Processes, options.Threads = 1, 2
	cfg.Options = options
	var log strings.Builder
	cfg.Log = &log
	if sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1"})); sum.ExitCode != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	return warningsOf(rig.rec), log.String()
}

func TestAWindowsRuleWarnsOnceInTheEventsAndTheRunLog(t *testing.T) {
	rules := renderRules(posixRule("/a", "/x"), windowsRule(`C:\render`, "/mnt/render"), windowsRule(`D:\render`, "/mnt/other"))
	w, log := warnRun(t, Options{PathMapping: rules})
	if len(w) != 1 {
		t.Fatalf("%d warnings, want exactly 1 for two WINDOWS rules: %+v", len(w), w)
	}
	if w[0].Code != progress.WarnWindowsPathIgnore {
		t.Errorf("code = %q", w[0].Code)
	}
	for _, want := range []string{"WINDOWS", "never match"} {
		if !strings.Contains(w[0].Message, want) {
			t.Errorf("message %q lacks %q", w[0].Message, want)
		}
	}
	if w[0].Details["rules"] != "1,2" || w[0].Details["count"] != "2" || len(w[0].Details) != 2 {
		t.Errorf("details = %v, want rules 1,2 and count 2", w[0].Details)
	}
	if n := strings.Count(log, "warning windows_path_rule_ignored: "+w[0].Message+"\n"); n != 1 {
		t.Errorf("the run log holds the warning %d times:\n%s", n, log)
	}
}

func TestNoWarningWithoutAWindowsRule(t *testing.T) {
	for name, rules := range map[string]*pathmap.Rules{
		"no mapping": nil, "no rules": renderRules(), "POSIX rules": renderRules(posixRule("/a", "/x"), posixRule("/b", "/y")),
	} {
		t.Run(name, func(t *testing.T) {
			w, log := warnRun(t, Options{PathMapping: rules})
			if len(w) != 0 || strings.Contains(log, "windows_path_rule_ignored") {
				t.Errorf("warnings %+v, log %q", w, log)
			}
		})
	}
}

func TestTheWarningOfAWindowsRuleFollowsTheRunStartLikeTheOthers(t *testing.T) {
	rig := newSchedRig(t, 1, nil)
	cfg := rig.r.cfg
	cfg.Options = Options{Processes: 1, Threads: 2, PathMapping: renderRules(windowsRule(`C:\render`, "/mnt/render"))}
	New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1"}))
	events := rig.rec.all()
	if _, ok := events[0].(*progress.RunEvent); !ok {
		t.Fatalf("first event %T", events[0])
	}
	if _, ok := events[1].(*progress.WarningEvent); !ok {
		t.Errorf("second event is %T, want the warning", events[1])
	}
}
