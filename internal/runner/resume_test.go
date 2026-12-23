package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// memStateStore is the runner's fake StateStore: it keeps copies, remembers every save and can
// fail the next one.
type memStateStore struct {
	mu      sync.Mutex
	state   runstate.State
	has     bool
	fail    bool
	loadErr error
	history []runstate.State
}

func (m *memStateStore) Load() (runstate.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return runstate.State{}, m.loadErr
	}
	if !m.has {
		return runstate.State{}, runstate.ErrNoState
	}
	return m.state.Clone(), nil
}

func (m *memStateStore) Save(s runstate.State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		m.fail = false
		return errors.New("injected fault")
	}
	m.state, m.has = s.Clone(), true
	m.history = append(m.history, s.Clone())
	return nil
}

func (m *memStateStore) FailNextSave() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = true
}

func (m *memStateStore) saves() []runstate.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.history)
}

func TestTheInMemoryStateStoreKeepsTheStoreContract(t *testing.T) {
	teststub.StoreContract(t, func(*testing.T) teststub.Store { return &memStateStore{} })
}

var testIdentity = runstate.Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"}

func fixedRunID() (string, error) { return "00112233445566778899aabbccddeeff", nil }

// stateRig is a scheduler rig whose fake launcher writes the outputs of the task it runs.
type stateRig struct {
	*schedRig
	g       *Graph
	store   *memStateStore
	log     *strings.Builder
	content string // what the launchers write; a test changes it between runs
}

// outputsByArgv maps a task's command to the files it must leave.
func outputsByArgv(g *Graph) map[string][]string {
	out := map[string][]string{}
	for _, task := range g.Tasks() {
		out[strings.Join(task.Argv[1:], " ")] = task.ExpectedOutputs
	}
	return out
}

func newStateRig(t *testing.T, processes int, attempts int, behave func(StartSpec) behaviour) *stateRig {
	t.Helper()
	g := attemptsGraph(t, map[string]string{"Frames": "1-5:2"}, attempts)
	// Every frame a test may ask for: a later run may have another range.
	byArgv := outputsByArgv(attemptsGraph(t, map[string]string{"Frames": "1-9"}, attempts))
	sr := &stateRig{g: g, store: &memStateStore{}, log: &strings.Builder{}, content: "pass one"}
	sr.schedRig = newSchedRig(t, processes, func(spec StartSpec) behaviour {
		b := behaviour{}
		if behave != nil {
			b = behave(spec)
		}
		b.onStart = func(spec StartSpec) {
			if b.exit != 0 {
				return
			}
			for _, rel := range byArgv[strings.Join(spec.Argv[1:], " ")] {
				path := filepath.Join(spec.Dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Error(err)
					return
				}
				if err := os.WriteFile(path, []byte(sr.content+" "+rel), 0o644); err != nil {
					t.Error(err)
				}
			}
		}
		return b
	})
	return sr
}

// open is OpenState over the rig's store and bundle directory.
func (sr *stateRig) open(t *testing.T, mode StateMode) (Opened, error) {
	t.Helper()
	return OpenState(OpenInput{
		Store: sr.store, Files: os.DirFS(sr.root), Identity: testIdentity, Mode: mode, Tasks: sr.g.Tasks(), NewRunID: fixedRunID,
	})
}

// run starts the runner over the state it opened, with the run log in sr.log.
func (sr *stateRig) run(t *testing.T, opened Opened) Summary {
	t.Helper()
	cfg := sr.r.cfg
	cfg.Store, cfg.Opened, cfg.Log = sr.store, &opened, sr.log
	return New(cfg).Run(t.Context(), sr.g)
}

// freshGraph rebuilds the graph for a second run: a graph is used up by the run it ran.
func (sr *stateRig) freshGraph(t *testing.T, attempts int) {
	t.Helper()
	sr.g = attemptsGraph(t, map[string]string{"Frames": "1-5:2"}, attempts)
}

// framesGraph rebuilds the graph for another run, of the frames the range names.
func (sr *stateRig) framesGraph(t *testing.T, frames string, attempts int) {
	t.Helper()
	sr.g = attemptsGraph(t, map[string]string{"Frames": frames}, attempts)
}

// launched are the frames the launchers of the rig started, in the order they started (one
// process runs them one at a time), as numbers in text.
func (sr *stateRig) launched() []string {
	var out []string
	for _, spec := range sr.f.started() {
		if f := frameOf(spec); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func TestTheStateIsSavedAtTheStartAndAfterEveryAttempt(t *testing.T) {
	var starts counter
	sr := newStateRig(t, 1, 2, func(spec StartSpec) behaviour {
		if frameOf(spec) == "3" && starts.next("3") == 1 {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	opened, err := sr.open(t, StateAuto)
	if err != nil || opened.Resumed || len(opened.Skip) != 0 {
		t.Fatalf("OpenState = %+v, %v", opened, err)
	}
	if sum := sr.run(t, opened); sum.ExitCode != 0 || sum.StateError != nil {
		t.Fatalf("summary = %+v", sum)
	}
	saves := sr.store.saves()
	// One save for the start and one for each of the six attempts (five tasks and a retry).
	if len(saves) != 7 {
		t.Fatalf("%d saves, want 7", len(saves))
	}
	first := saves[0]
	if first.RunID != "00112233445566778899aabbccddeeff" || first.Identity != testIdentity || first.Format != runstate.Format || len(first.Tasks) != 5 {
		t.Errorf("the first save = %+v", first)
	}
	for id, task := range first.Tasks {
		if task.State != runstate.TaskQueued || len(task.Attempts) != 0 || len(task.Outputs) != 0 {
			t.Errorf("task %s at the start: %+v", id, task)
		}
	}
	total := func(s runstate.State) int {
		n := 0
		for _, task := range s.Tasks {
			n += len(task.Attempts)
		}
		return n
	}
	for i, s := range saves {
		if total(s) != i {
			t.Errorf("save %d records %d attempts, want %d: a save follows every attempt", i, total(s), i)
		}
	}
	final := saves[len(saves)-1]
	frame3 := final.Tasks["Render/frame=3"]
	if frame3.State != runstate.TaskSucceeded || len(frame3.Attempts) != 2 {
		t.Fatalf("frame 3 = %+v", frame3)
	}
	a1, a2 := frame3.Attempts[0], frame3.Attempts[1]
	if a1.N != 1 || a1.Outcome != "failed" || a1.Reason != "exit_255" || a1.ExitCode == nil || *a1.ExitCode != 255 ||
		a1.StdoutLog != "logs/Render/frame=3/attempt-1.stdout.log" || a1.StderrLog != "logs/Render/frame=3/attempt-1.stderr.log" ||
		a1.Started == "" || a1.Ended == "" {
		t.Errorf("first attempt = %+v", a1)
	}
	if a2.N != 2 || a2.Outcome != "succeeded" || a2.Reason != "ok" || a2.ExitCode == nil || *a2.ExitCode != 0 || a2.StdoutLog != "logs/Render/frame=3/attempt-2.stdout.log" {
		t.Errorf("second attempt = %+v", a2)
	}
	want := runstate.Output{Path: "output/shot.0003.png", Size: int64(len("pass one output/shot.0003.png")), SHA256: runstate.SHA256Hex([]byte("pass one output/shot.0003.png"))}
	if len(frame3.Outputs) != 1 || frame3.Outputs[0] != want {
		t.Errorf("outputs of frame 3 = %+v, want %+v", frame3.Outputs, want)
	}
	// A pre-step is recorded like a frame (A-6).
	if shaders := final.Tasks["CompileShaders"]; shaders.State != runstate.TaskSucceeded || len(shaders.Outputs) != 2 || shaders.Outputs[0].Path != "generated/shaders/wood.rslo" {
		t.Errorf("the shaders pre-step = %+v", shaders)
	}
	if got, _ := sr.store.Load(); !equalState(got, final) {
		t.Errorf("the stored state is not the last save")
	}
}

func equalState(a, b runstate.State) bool {
	x, _ := runstate.Encode(a)
	y, _ := runstate.Encode(b)
	return string(x) == string(y)
}

func TestAFailedTaskIsRecordedAsFailedAndRunsAgainOnResume(t *testing.T) {
	sr := newStateRig(t, 1, 2, func(spec StartSpec) behaviour {
		if frameOf(spec) == "5" {
			return behaviour{exit: 21}
		}
		return behaviour{}
	})
	opened, _ := sr.open(t, StateAuto)
	if sum := sr.run(t, opened); sum.ExitCode != ExitTaskFailed || sum.Counts.Failed != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	got, _ := sr.store.Load()
	frame5 := got.Tasks["Render/frame=5"]
	if frame5.State != runstate.TaskFailed || len(frame5.Attempts) != 2 || len(frame5.Outputs) != 0 || frame5.Attempts[1].Reason != "exit_1" {
		t.Errorf("frame 5 = %+v", frame5)
	}
	if got.Tasks["Render/frame=1"].State != runstate.TaskSucceeded {
		t.Errorf("frame 1 = %+v", got.Tasks["Render/frame=1"])
	}

	// The same bundle again: only the failed frame is left to do.
	sr.freshGraph(t, 2)
	again, err := sr.open(t, StateAuto)
	if err != nil || !again.Resumed {
		t.Fatalf("OpenState = %+v, %v", again, err)
	}
	if want := []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=3"}; !slices.Equal(again.Skip, want) {
		t.Errorf("skipped %q, want %q", again.Skip, want)
	}
}

func TestResumeRendersOnlyWhatIsNotDoneAndSaysWhatItSkipped(t *testing.T) {
	sr := newStateRig(t, 1, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "5" {
			return behaviour{exit: 21}
		}
		return behaviour{}
	})
	opened, _ := sr.open(t, StateAuto)
	sr.run(t, opened)

	// Frame 3's file is replaced by another of the same size, and the baked texture is deleted.
	if err := os.WriteFile(filepath.Join(sr.root, "output", "shot.0003.png"), []byte("PASS ONE output/shot.0003.png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(sr.root, "generated", "textures", "wood.tx")); err != nil {
		t.Fatal(err)
	}
	sr.freshGraph(t, 1)
	sr.f.mu.Lock()
	before := len(sr.f.specs)
	sr.f.mu.Unlock()
	opened, err := sr.open(t, StateAuto)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"CompileShaders", "Render/frame=1"}; !slices.Equal(opened.Skip, want) {
		t.Fatalf("skipped %q, want %q", opened.Skip, want)
	}
	// The frame that ran before the pre-step that now runs is redone only when its own output is.
	sr.rec.mu.Lock()
	sr.rec.events = nil
	sr.rec.mu.Unlock()
	sum := sr.run(t, opened)
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 2, Failed: 1, Skipped: 2}) {
		t.Fatalf("summary = %+v", sum)
	}
	var ran []string
	for _, spec := range sr.f.started()[before:] {
		ran = append(ran, strings.Join(spec.Argv[2:], " "))
	}
	slices.Sort(ran)
	if len(ran) != 3 {
		t.Fatalf("the second run started %q, want the texture and frames 3, 5 and none of the done ones", ran)
	}
	for _, id := range []string{"CompileShaders", "Render/frame=1"} {
		events := sr.rec.taskEvents(id)
		if len(events) != 2 || events[0].State != progress.StateQueued || events[1].State != progress.StateSkipped || events[1].Reason != "outputs-match" || events[1].Attempt != 0 {
			t.Errorf("%s: %v", id, states(events))
		}
	}
	for _, id := range []string{"BakeTextures", "Render/frame=3", "Render/frame=5"} {
		if got := states(sr.rec.taskEvents(id)); !slices.Contains(got, progress.StateStarted) {
			t.Errorf("%s did not run: %q", id, got)
		}
	}
	var run *progress.RunEvent
	for _, e := range sr.rec.all() {
		if r, ok := e.(*progress.RunEvent); ok && r.State == progress.StateStarted {
			run = r
		}
	}
	if run == nil || !run.Resumed {
		t.Errorf("the run event = %+v, want resumed", run)
	}
	// A step whose tasks were all skipped is succeeded: it never started.
	var shaders []string
	for _, e := range sr.rec.all() {
		if s, ok := e.(*progress.StepEvent); ok && s.Step == "CompileShaders" {
			shaders = append(shaders, s.State)
		}
	}
	if !slices.Equal(shaders, []string{progress.StateQueued, progress.StateSucceeded}) {
		t.Errorf("the shaders step went %q", shaders)
	}
	if !strings.Contains(sr.log.String(), "skipped: outputs-match") {
		t.Errorf("the run log lacks the skipped lines:\n%s", sr.log)
	}
}

func TestAStateOfAnotherBundleIsRefusedAndNothingIsChanged(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	other := runstate.New("someone-else", runstate.Identity{ManifestSHA256: "x", TemplateSHA256: "t", ParametersSHA256: "p"})
	if err := sr.store.Save(other); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []StateMode{StateAuto, StateMustResume} {
		opened, err := sr.open(t, mode)
		var refusal *runstate.IdentityError
		if !errors.Is(err, runstate.ErrIdentity) || !errors.As(err, &refusal) || !slices.Equal(refusal.Differs, []string{"manifest.json"}) {
			t.Errorf("mode %d: OpenState = %+v, %v, want an identity refusal naming manifest.json", mode, opened, err)
		}
	}
	if got := sr.store.saves(); len(got) != 1 || got[0].RunID != "someone-else" {
		t.Errorf("a refusal changed the saved state: %d saves", len(got))
	}
	if n := len(sr.f.started()); n != 0 {
		t.Errorf("%d launchers started", n)
	}
}

func TestRestartDiscardsTheStateEvenOneThatDoesNotFit(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	opened, _ := sr.open(t, StateAuto)
	sr.run(t, opened)

	// Nothing is skipped under --restart, though everything is done and matches.
	sr.freshGraph(t, 1)
	restarted, err := sr.open(t, StateRestart)
	if err != nil || restarted.Resumed || len(restarted.Skip) != 0 {
		t.Fatalf("OpenState(restart) = %+v, %v", restarted, err)
	}
	got, _ := sr.store.Load()
	for id, task := range got.Tasks {
		if task.State != runstate.TaskQueued || len(task.Attempts) != 0 || len(task.Outputs) != 0 {
			t.Errorf("after --restart %s = %+v", id, task)
		}
	}
	// A state of another bundle and one that cannot be read are discarded too.
	sr.store.state = runstate.New("other", runstate.Identity{ManifestSHA256: "x"})
	if _, err := sr.open(t, StateRestart); err != nil {
		t.Errorf("--restart over another bundle's state: %v", err)
	}
	sr.store.loadErr = runstate.ErrCorrupt
	if _, err := sr.open(t, StateRestart); err != nil {
		t.Errorf("--restart over a state that cannot be read: %v", err)
	}
	if _, err := sr.open(t, StateAuto); !errors.Is(err, runstate.ErrCorrupt) {
		t.Errorf("a state that cannot be read without --restart: %v, want ErrCorrupt", err)
	}
}

func TestResumeNeedsAStateAndRunDoesNot(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	if _, err := sr.open(t, StateMustResume); !errors.Is(err, runstate.ErrNoState) {
		t.Errorf("resume with no state: %v, want ErrNoState", err)
	}
	if got := sr.store.saves(); len(got) != 0 {
		t.Errorf("a refused resume saved %d states", len(got))
	}
	opened, err := sr.open(t, StateAuto)
	if err != nil || opened.Resumed || opened.State.RunID != "00112233445566778899aabbccddeeff" || len(opened.State.Tasks) != 5 {
		t.Errorf("run with no state: %+v, %v", opened, err)
	}
	if got := sr.store.saves(); len(got) != 1 {
		t.Errorf("the start saved %d states, want the one of the first start", len(got))
	}
}

func TestAResumedRunKeepsItsRunID(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	opened, _ := sr.open(t, StateAuto)
	sr.run(t, opened)
	sr.freshGraph(t, 1)
	n := 0
	again, err := OpenState(OpenInput{
		Store: sr.store, Files: os.DirFS(sr.root), Identity: testIdentity, Mode: StateAuto, Tasks: sr.g.Tasks(),
		NewRunID: func() (string, error) { n++; return "ffffffffffffffffffffffffffffffff", nil },
	})
	if err != nil || again.State.RunID != "00112233445566778899aabbccddeeff" || n != 0 {
		t.Errorf("resumed run id %q (new ids made: %d), %v", again.State.RunID, n, err)
	}
}

func TestAStateThatCannotBeSavedDoesNotStopTheRun(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	opened, _ := sr.open(t, StateAuto)
	sr.store.FailNextSave() // the first save of the run, after the first attempt
	sum := sr.run(t, opened)
	if sum.ExitCode != 0 || sum.Counts.Succeeded != 5 {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.StateError == nil || !strings.Contains(sum.StateError.Error(), "injected fault") {
		t.Errorf("StateError = %v", sum.StateError)
	}
	if !strings.Contains(sr.log.String(), "could not save the run state") {
		t.Errorf("the run log does not say that a save failed:\n%s", sr.log)
	}
	// The later saves went through, so the file is whole at the end.
	if got, _ := sr.store.Load(); got.Tasks["Render/frame=5"].State != runstate.TaskSucceeded {
		t.Errorf("the state after the failed save: %+v", got.Tasks["Render/frame=5"])
	}
}

func TestACancelledRunRecordsWhatItDidNotFinishAsNotDone(t *testing.T) {
	sr := newStateRig(t, 1, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "3" {
			return behaviour{hang: true}
		}
		return behaviour{}
	})
	opened, _ := sr.open(t, StateAuto)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cfg := sr.r.cfg
	cfg.Store, cfg.Opened = sr.store, &opened
	done := make(chan Summary, 1)
	go func() { done <- New(cfg).Run(ctx, sr.g) }()
	until(t, "frame 3 to start", func() bool { return len(sr.rec.taskEvents("Render/frame=3")) >= 2 })
	cancel()
	sum := waitSummary(t, done)
	if sum.ExitCode != ExitCancelled {
		t.Fatalf("summary = %+v", sum)
	}
	got, _ := sr.store.Load()
	if got.Tasks["Render/frame=1"].State != runstate.TaskSucceeded {
		t.Errorf("frame 1 = %+v", got.Tasks["Render/frame=1"])
	}
	for _, id := range []string{"Render/frame=3", "Render/frame=5"} {
		task := got.Tasks[id]
		if task.State != runstate.TaskCancelled || len(task.Outputs) != 0 {
			t.Errorf("%s = %+v", id, task)
		}
	}
	if attempts := got.Tasks["Render/frame=3"].Attempts; len(attempts) != 1 || attempts[0].Outcome != "cancelled" || attempts[0].Reason != "cancelled" {
		t.Errorf("the attempt that was cancelled: %+v", attempts)
	}
	// Resume does them again: only the pre-steps and frame 1 are done.
	sr.freshGraph(t, 1)
	again, err := sr.open(t, StateMustResume)
	if err != nil || !slices.Equal(again.Skip, []string{"CompileShaders", "BakeTextures", "Render/frame=1"}) {
		t.Errorf("resume after the cancel: skipped %q, %v", again.Skip, err)
	}
}

func TestARunWithNoStoreKeepsNoState(t *testing.T) {
	sr := newStateRig(t, 2, 1, nil)
	cfg := sr.r.cfg
	if sum := New(cfg).Run(t.Context(), sr.g); sum.ExitCode != 0 || sum.StateError != nil {
		t.Fatalf("summary = %+v", sum)
	}
	if _, err := os.Stat(filepath.Join(sr.root, "run", runstate.FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a run with no store wrote a state file: %v", err)
	}
}

func TestAWiderRangeSkipsWhatMatchesAndQueuesTheNewFrames(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	sr.framesGraph(t, "1-3:2", 1) // frames 1 and 3
	opened, _ := sr.open(t, StateAuto)
	if sum := sr.run(t, opened); sum.ExitCode != 0 {
		t.Fatalf("first run: %+v", sum)
	}

	sr.framesGraph(t, "1-7:2", 1) // frames 1, 3, 5 and 7
	again, err := sr.open(t, StateAuto)
	if err != nil || !again.Resumed {
		t.Fatalf("OpenState = %+v, %v", again, err)
	}
	if want := []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=3"}; !slices.Equal(again.Skip, want) {
		t.Errorf("skipped %q, want %q", again.Skip, want)
	}
	for _, id := range []string{"Render/frame=5", "Render/frame=7"} {
		if task, ok := again.State.Tasks[id]; !ok || task.State != runstate.TaskQueued {
			t.Errorf("%s in the new state = %+v, %v: a frame new to the range is queued", id, task, ok)
		}
	}
	started := len(sr.launched())
	if sum := sr.run(t, again); sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 2, Skipped: 4}) {
		t.Fatalf("second run: %+v", sum)
	}
	if got := sr.launched()[started:]; !slices.Equal(got, []string{"5", "7"}) {
		t.Errorf("the second run rendered %v, want 5 and 7", got)
	}
}

func TestANarrowerRangeRunsOnlyItsFramesAndKeepsTheRecordOfTheOthers(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	sr.framesGraph(t, "1-9:2", 1) // frames 1, 3, 5, 7 and 9
	opened, _ := sr.open(t, StateAuto)
	if sum := sr.run(t, opened); sum.ExitCode != 0 {
		t.Fatalf("first run: %+v", sum)
	}
	before, _ := sr.store.Load()

	// Frame 3 changed on disk, and frames 1, 7 and 9 are out of the new range.
	if err := os.WriteFile(filepath.Join(sr.root, "output", "shot.0003.png"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	sr.framesGraph(t, "3-5:2", 1) // frames 3 and 5
	again, err := sr.open(t, StateAuto)
	if err != nil || !again.Resumed {
		t.Fatalf("OpenState = %+v, %v", again, err)
	}
	if want := []string{"CompileShaders", "BakeTextures", "Render/frame=5"}; !slices.Equal(again.Skip, want) {
		t.Errorf("skipped %q, want %q", again.Skip, want)
	}
	gone := []string{"Render/frame=1", "Render/frame=7", "Render/frame=9"}
	for _, id := range gone {
		if got := again.State.Tasks[id]; !equalTask(got, before.Tasks[id]) {
			t.Errorf("%s left the range and its record changed: %+v, was %+v", id, got, before.Tasks[id])
		}
	}
	started := len(sr.launched())
	sum := sr.run(t, again)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 1, Skipped: 3}) {
		t.Fatalf("second run: %+v", sum)
	}
	if got := sr.launched()[started:]; !slices.Equal(got, []string{"3"}) {
		t.Errorf("the second run rendered %v, want only frame 3", got)
	}
	final, _ := sr.store.Load()
	for _, id := range gone {
		if !equalTask(final.Tasks[id], before.Tasks[id]) {
			t.Errorf("%s is not as it was after the run: %+v", id, final.Tasks[id])
		}
	}
	if len(final.Tasks) != 7 {
		t.Errorf("the state holds %d tasks, want the 7 it ever knew", len(final.Tasks))
	}
}

func equalTask(a, b runstate.TaskState) bool {
	return equalState(runstate.State{Tasks: map[string]runstate.TaskState{"t": a}}, runstate.State{Tasks: map[string]runstate.TaskState{"t": b}})
}

// numbered answers every launcher with a stdout and a stderr of its own, by the order of starts.
func numbered(c *counter, exitUntil int) func(StartSpec) behaviour {
	return func(spec StartSpec) behaviour {
		if frameOf(spec) != "3" {
			return behaviour{}
		}
		n := c.next("3")
		b := behaviour{stdout: "stdout of start " + string(rune('0'+n)) + "\n", stderr: "stderr of start " + string(rune('0'+n)) + "\n"}
		if n <= exitUntil {
			b.exit = 22
		}
		return b
	}
}

func TestAttemptNumbersContinueOnResumeWithAFreshBudgetAndTheEarlierLogsSurvive(t *testing.T) {
	var starts counter
	sr := newStateRig(t, 1, 2, numbered(&starts, 3)) // starts 1 to 3 of frame 3 fail
	opened, _ := sr.open(t, StateAuto)
	if sum := sr.run(t, opened); sum.ExitCode != ExitTaskFailed {
		t.Fatalf("first run: %+v", sum)
	}
	logs := filepath.Join(sr.root, "run", "logs", "Render", "frame=3")
	kept := map[string]string{}
	for _, n := range []string{"1", "2"} {
		for _, stream := range []string{"stdout", "stderr"} {
			name := "attempt-" + n + "." + stream + ".log"
			data, err := os.ReadFile(filepath.Join(logs, name))
			if err != nil || len(data) == 0 {
				t.Fatalf("%s after the first run: %q, %v", name, data, err)
			}
			kept[name] = string(data)
		}
	}
	if got, _ := sr.store.Load(); len(got.Tasks["Render/frame=3"].Attempts) != 2 {
		t.Fatalf("the first run recorded %+v", got.Tasks["Render/frame=3"].Attempts)
	}

	// The resume: attempts 3 and 4 (start 3 fails, start 4 succeeds), after a fresh back-off of 2s.
	sr.freshGraph(t, 2)
	again, err := sr.open(t, StateAuto)
	if err != nil {
		t.Fatal(err)
	}
	if task := again.State.Tasks["Render/frame=3"]; task.State != runstate.TaskQueued || len(task.Attempts) != 2 || len(task.Outputs) != 0 {
		t.Errorf("frame 3 in the state a resume starts from = %+v: its attempts are kept, its outputs are not", task)
	}
	waits := len(sr.r.cfg.Clock.(*stepClock).waits())
	if sum := sr.run(t, again); sum.ExitCode != 0 {
		t.Fatalf("resume: %+v", sum)
	}
	events := sr.rec.taskEvents("Render/frame=3")
	var started []*progress.TaskEvent
	for _, e := range events {
		if e.State == progress.StateStarted {
			started = append(started, e)
		}
	}
	if len(started) != 4 {
		t.Fatalf("%d start events over the two runs, want 4", len(started))
	}
	started = started[2:] // the recorder holds both runs
	if started[0].Attempt != 3 || started[1].Attempt != 4 || started[0].MaxAttempts != 4 || started[1].MaxAttempts != 4 ||
		started[0].Logs.Stdout != "logs/Render/frame=3/attempt-3.stdout.log" {
		t.Errorf("started events = %+v", started)
	}
	if got := sr.r.cfg.Clock.(*stepClock).waits()[waits:]; !slices.Equal(got, []time.Duration{2 * time.Second}) {
		t.Errorf("the resume waited %v, want a back-off of 2s: the budget is fresh", got)
	}
	final, _ := sr.store.Load()
	task := final.Tasks["Render/frame=3"]
	var numbers []int
	for _, a := range task.Attempts {
		numbers = append(numbers, a.N)
	}
	if task.State != runstate.TaskSucceeded || !slices.Equal(numbers, []int{1, 2, 3, 4}) {
		t.Errorf("frame 3 = %+v, attempts %v, want 1 to 4", task, numbers)
	}
	for name, want := range kept {
		if got, err := os.ReadFile(filepath.Join(logs, name)); err != nil || string(got) != want {
			t.Errorf("%s changed on resume: %q, %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"attempt-3.stdout.log", "attempt-4.stderr.log"} {
		if _, err := os.Stat(filepath.Join(logs, name)); err != nil {
			t.Errorf("the resume did not write %s: %v", name, err)
		}
	}
	// A task that was not redone has no new attempt.
	if got := final.Tasks["Render/frame=1"]; len(got.Attempts) != 1 {
		t.Errorf("frame 1 = %+v", got)
	}
}
