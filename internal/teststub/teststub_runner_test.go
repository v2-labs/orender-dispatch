package teststub

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func intp(n int) *int { return &n }

// runTool runs a linked tool in dir with the script and returns its exit status.
func runTool(t *testing.T, tool, dir string, script Script, extraEnv []string, args ...string) (record string, code int) {
	t.Helper()
	tools := t.TempDir()
	LinkTools(t, tools, tool)
	record = filepath.Join(t.TempDir(), "record.jsonl")
	cmd := exec.Command(filepath.Join(tools, tool), args...)
	cmd.Dir = dir
	cmd.Env = append([]string{EnvScript + "=" + NewScript(t, script), EnvRecord + "=" + record}, extraEnv...)
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return record, exitErr.ExitCode()
		}
		t.Fatalf("running %s: %v", tool, err)
	}
	return record, 0
}

func TestStubPicksTheScriptedExitCodeByFrame(t *testing.T) {
	script := Script{Cases: []Case{{Frame: intp(2), Script: Script{Exit: 255}}}}
	tests := []struct {
		args      []string
		wantExit  int
		wantFrame int
	}{
		{[]string{"-t:2", "scene/shot.0002.rib"}, 255, 2},
		{[]string{"-t:2", "scene/shot.0001.rib"}, 0, 1},
		{[]string{"-t:2", "-f", "2", "scene/all.rib"}, 255, 2},
		{[]string{"-t:2", "-f", "1:2:9", "scene/all.rib"}, 0, 1},
		{[]string{"-t:2", "scene/all.rib"}, 0, -1},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		record, code := runTool(t, "orender", t.TempDir(), script, nil, tc.args...)
		if code != tc.wantExit {
			t.Errorf("%v: exit %d, want %d", tc.args, code, tc.wantExit)
		}
		records := ReadRecords(t, record)
		if len(records) != 1 || records[0].Frame != tc.wantFrame {
			t.Errorf("%v: records %+v, want one with frame %d", tc.args, records, tc.wantFrame)
		}
	}
}

func TestStubPicksTheScriptedBehaviourByAttemptNumber(t *testing.T) {
	counters := t.TempDir()
	script := Script{CounterDir: counters, Cases: []Case{
		{Frame: intp(1), Attempt: 1, Script: Script{Exit: 255, Stderr: "first attempt failed\n"}},
		{Frame: intp(1), Attempt: 2, Script: Script{Exit: 1}},
	}}
	want := []int{255, 1, 0, 0}
	var attempts []int
	for i, wantExit := range want {
		record, code := runTool(t, "orender", t.TempDir(), script, nil, "scene/shot.0001.rib")
		if code != wantExit {
			t.Errorf("run %d: exit %d, want %d", i+1, code, wantExit)
		}
		attempts = append(attempts, ReadRecords(t, record)[0].Attempt)
	}
	if !slices.Equal(attempts, []int{1, 2, 3, 4}) {
		t.Errorf("attempt numbers = %v, want 1 to 4", attempts)
	}
	// Another frame counts on its own.
	record, code := runTool(t, "orender", t.TempDir(), script, nil, "scene/shot.0002.rib")
	if got := ReadRecords(t, record)[0].Attempt; code != 0 || got != 1 {
		t.Errorf("frame 2: exit %d attempt %d, want exit 0 and attempt 1", code, got)
	}
}

func TestStubWritesTheOutputsOfTheManifestForItsFrame(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"outputs": {"1": ["output/shot.0001.tif"], "2": ["output/shot.0002.tif", "output/shot.0002.z"]}}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	script := Script{WriteManifestOutputs: true}
	if _, code := runTool(t, "orender", dir, script, nil, "-t:2", "scene/shot.0002.rib"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, name := range []string{"output/shot.0002.tif", "output/shot.0002.z"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Errorf("%s: %v (want a non-empty file)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "output/shot.0001.tif")); err == nil {
		t.Error("the output of another frame was written")
	}
	// With no frame in its arguments it writes every frame's outputs.
	if _, code := runTool(t, "orender", dir, script, nil, "-t:2", "scene/all.rib"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "output/shot.0001.tif")); err != nil {
		t.Errorf("a run with no frame wrote no output for frame 1: %v", err)
	}
}

func TestToolOutputIsTheFileEachPreStepToolWrites(t *testing.T) {
	tests := []struct {
		tool string
		args []string
		want string
	}{
		{"oshader", []string{"-I", "shaders", "--jit", "-o", "generated/shaders/wood.slo", "shaders/wood.sl"}, "generated/shaders/wood.slo"},
		{"oshader", []string{"-o"}, ""},
		{"oshader", []string{"shaders/wood.sl"}, ""},
		{"otexmake", []string{"-shadow", "-filter", "box", "textures/in.tif", "generated/textures/out.tx"}, "generated/textures/out.tx"},
		{"otexmake", nil, ""},
		{"orender", []string{"-t:2", "a.rib"}, ""},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		if got := toolOutput(tc.tool, tc.args); got != tc.want {
			t.Errorf("toolOutput(%s, %v) = %q, want %q", tc.tool, tc.args, got, tc.want)
		}
	}
}

func TestStubOshaderWritesItsOutputAndRecordsItself(t *testing.T) {
	dir := t.TempDir()
	record, code := runTool(t, "oshader", dir, Script{}, nil, "-I", "shaders", "-o", "generated/shaders/wood.rslo", "shaders/wood.sl")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if info, err := os.Stat(filepath.Join(dir, "generated/shaders/wood.rslo")); err != nil || info.Size() == 0 {
		t.Errorf("the object was not written: %v", err)
	}
	records := ReadRecords(t, record)
	if len(records) != 1 || records[0].Argv[0] != "oshader" {
		t.Fatalf("records = %+v", records)
	}
	// A script can make it fail, write nothing or write an empty file.
	dir = t.TempDir()
	if _, code := runTool(t, "oshader", dir, Script{Exit: 3, NoWrites: true}, nil, "-o", "out.rslo", "a.sl"); code != 3 {
		t.Errorf("exit %d, want 3", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "out.rslo")); err == nil {
		t.Error("NoWrites still wrote the output")
	}
	if _, code := runTool(t, "oshader", dir, Script{Empty: []string{"out.rslo"}}, nil, "-o", "out.rslo", "a.sl"); code != 0 {
		t.Errorf("exit %d", code)
	}
	if info, err := os.Stat(filepath.Join(dir, "out.rslo")); err != nil || info.Size() != 0 {
		t.Errorf("the scripted empty output: %v, %v", info, err)
	}
}

func TestStubRecordsTheRCDirectoryAndTheScrubbedVariables(t *testing.T) {
	home := t.TempDir()
	rc := "Option \"searchpath\" \"shader\" [\"a\"]\n"
	if err := os.WriteFile(filepath.Join(home, ".orenderrc"), []byte(rc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "other"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	names := ScrubbedVariables()
	if len(names) != 9 {
		t.Fatalf("ScrubbedVariables has %d names, want the nine of the contract", len(names))
	}
	env := []string{"ORENDERHOME=" + home, "SHADERS=/worker/shaders", "PPINC=/worker/inc"}
	record, _ := runTool(t, "orender", t.TempDir(), Script{RecordEnv: names}, env, "a.rib")
	got := ReadRecords(t, record)
	if len(got) != 1 {
		t.Fatalf("records = %+v", got)
	}
	if got[0].OrenderRC != rc || !slices.Equal(got[0].OrenderHomeFiles, []string{".orenderrc", "other"}) {
		t.Errorf("rc %q, files %v", got[0].OrenderRC, got[0].OrenderHomeFiles)
	}
	if got[0].Env["SHADERS"] != "/worker/shaders" || got[0].Env["PPINC"] != "/worker/inc" || len(got[0].Env) != 2 {
		t.Errorf("recorded variables = %v, want the two that were set", got[0].Env)
	}
}

func TestConcurrencyGaugeCountsStubsInsideItAtOnce(t *testing.T) {
	gauge := filepath.Join(t.TempDir(), "gauge")
	script := Script{Gauge: gauge, WorkMillis: 400}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runTool(t, "orender", t.TempDir(), script, nil, "a.rib")
		}()
	}
	wg.Wait()
	got := ReadGauge(t, gauge)
	if got.Max < 2 || got.Max > 4 || got.Current != 0 {
		t.Fatalf("gauge = %+v, want a maximum of 2 to 4 and none inside at the end", got)
	}
	// One after another the maximum is 1.
	gauge = filepath.Join(t.TempDir(), "gauge")
	script.Gauge, script.WorkMillis = gauge, 20
	for i := 0; i < 3; i++ {
		runTool(t, "orender", t.TempDir(), script, nil, "a.rib")
	}
	if got := ReadGauge(t, gauge); got.Max != 1 || got.Current != 0 {
		t.Fatalf("sequential gauge = %+v, want a maximum of 1", got)
	}
}

func TestConcurrencyGaugeBreaksAStaleLock(t *testing.T) {
	gauge := filepath.Join(t.TempDir(), "gauge")
	if err := os.WriteFile(gauge+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, code := runTool(t, "orender", t.TempDir(), Script{Gauge: gauge, WorkMillis: 10}, nil, "a.rib"); code != 0 {
		t.Fatalf("exit %d: a lock left by a killed stub blocks every later one", code)
	}
	if time.Since(started) > 8*time.Second {
		t.Errorf("the stub waited %v for a stale lock", time.Since(started))
	}
	if got := ReadGauge(t, gauge); got.Max != 1 {
		t.Errorf("gauge = %+v", got)
	}
}

func TestFakeInstallLinksThePreStepToolsToo(t *testing.T) {
	self, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []Layout{SelfContained, FHS} {
		home := FakeInstall(t, layout)
		bin := filepath.Join(home, "bin")
		if layout == FHS {
			bin = filepath.Join(filepath.Dir(filepath.Dir(home)), "bin")
		}
		for _, tool := range []string{"orender", "oshader", "otexmake"} {
			target, err := filepath.EvalSymlinks(filepath.Join(bin, tool))
			if err != nil || target != self {
				t.Errorf("%s: %s resolves to %q (%v), want the test binary", layout, tool, target, err)
			}
		}
	}
}
