package runner

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/progress"
)

func testManifest() bundle.Manifest {
	return bundle.Manifest{
		Frames: "1-9:2",
		Outputs: map[string][]string{
			"1": {"output/shot.0001.png"}, "3": {"output/shot.0003.png"}, "5": {"output/shot.0005.png"},
			"7": {"output/shot.0007.png"}, "9": {"output/shot.0009.png"},
		},
		Presteps: bundle.Presteps{
			Shaders:  []bundle.ShaderJob{{Source: "wood.sl", Output: "wood.rslo", Format: "rslo"}, {Source: "a/b.sl", Output: "b.slo", Format: "slo"}},
			Textures: []bundle.TextureJob{{Input: "wood.tif", Output: "wood.tx", Mode: "texture"}},
		},
	}
}

func testGraph(t *testing.T, overrides map[string]string) *Graph {
	t.Helper()
	params := newTestParams(t, nil, overrides, nil)
	g, err := BuildGraph(GraphInput{Job: testJob(), Manifest: testManifest(), Params: params, MaxAttempts: 1})
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	return g
}

func ids(tasks []Task) []string {
	out := make([]string, len(tasks))
	for i, task := range tasks {
		out[i] = task.ID
	}
	return out
}

func TestGappedFramesGiveExactlyThoseTasksInDependencyOrder(t *testing.T) {
	g := testGraph(t, nil)
	want := []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=3", "Render/frame=5", "Render/frame=7", "Render/frame=9"}
	if got := ids(g.Tasks()); !slices.Equal(got, want) {
		t.Fatalf("tasks = %q, want %q", got, want)
	}
	tasks := map[string]Task{}
	for _, task := range g.Tasks() {
		tasks[task.ID] = task
	}
	if f := tasks["Render/frame=5"].Frames; !slices.Equal(f, []int{5}) {
		t.Errorf("frame task frames = %v, want [5]", f)
	}
	if f := tasks["CompileShaders"].Frames; f == nil || len(f) != 0 {
		t.Errorf("pre-step frames = %#v, want an empty, non-nil list", f)
	}
	if got := tasks["Render/frame=7"].ExpectedOutputs; !slices.Equal(got, []string{"output/shot.0007.png"}) {
		t.Errorf("frame outputs = %q", got)
	}
	if got := tasks["CompileShaders"].ExpectedOutputs; !slices.Equal(got, []string{"generated/shaders/wood.rslo", "generated/shaders/b.slo"}) {
		t.Errorf("shader outputs = %q", got)
	}
	if got := tasks["BakeTextures"].ExpectedOutputs; !slices.Equal(got, []string{"generated/textures/wood.tx"}) {
		t.Errorf("texture outputs = %q", got)
	}
	argv := tasks["Render/frame=3"].Argv
	if len(argv) < 3 || argv[0] != "orender-dispatch" || argv[1] != "launch" || argv[2] != "render" || !slices.Contains(argv, "3") {
		t.Errorf("render argv = %q", argv)
	}
	if tasks["Render/frame=3"].MaxAttempts != 1 || tasks["Render/frame=3"].Grace != 30*time.Second {
		t.Errorf("attempts %d grace %v, want 1 and the template's 30 s", tasks["Render/frame=3"].MaxAttempts, tasks["Render/frame=3"].Grace)
	}
}

func TestAFramesOverrideChangesTheFrameTasks(t *testing.T) {
	g := testGraph(t, map[string]string{"Frames": "3-5"})
	if got := ids(g.Tasks()); !slices.Equal(got[2:], []string{"Render/frame=3", "Render/frame=4", "Render/frame=5"}) {
		t.Errorf("tasks = %q", got)
	}
	params := newTestParams(t, nil, map[string]string{"Frames": "banana"}, nil)
	if _, err := BuildGraph(GraphInput{Job: testJob(), Manifest: testManifest(), Params: params, MaxAttempts: 1}); !errors.Is(err, ErrParam) {
		t.Errorf("BuildGraph with Frames=banana = %v, want ErrParam", err)
	}
}

func TestAFrameTaskIsNotReadyUntilEveryPreStepSucceeded(t *testing.T) {
	g := testGraph(t, nil)
	if got := g.Ready(); !slices.Equal(got, []string{"CompileShaders", "BakeTextures"}) {
		t.Fatalf("ready at the start = %q", got)
	}
	g.Begin("CompileShaders")
	g.Begin("BakeTextures")
	if got := g.Ready(); len(got) != 0 {
		t.Errorf("ready with the pre-steps running = %q", got)
	}
	g.Finish("CompileShaders", progress.StateSucceeded, "")
	if got := g.Ready(); len(got) != 0 {
		t.Errorf("ready with one pre-step still running = %q, want none (FR-033)", got)
	}
	g.Finish("BakeTextures", progress.StateSucceeded, "")
	if got := g.Ready(); len(got) != 5 || got[0] != "Render/frame=1" {
		t.Errorf("ready after both = %q", got)
	}
}

func TestAFailedStepCancelsItsDependantsAndLeavesTheIndependentOnesRunning(t *testing.T) {
	g := testGraph(t, nil)
	g.Begin("CompileShaders")
	g.Begin("BakeTextures")
	changes := g.Finish("CompileShaders", progress.StateFailed, "launcher exit 22")
	if got := ids(tasksOf(g, changes.Cancelled)); len(got) != 5 {
		t.Fatalf("cancelled = %q, want the five frame tasks", got)
	}
	for _, c := range changes.Cancelled {
		if c.Reason != ReasonDependencyFailed {
			t.Errorf("task %s cancelled with %q, want %q", c.ID, c.Reason, ReasonDependencyFailed)
		}
	}
	wantSteps := []StepChange{
		{Step: "CompileShaders", State: progress.StateFailed, Reason: "launcher exit 22"},
		{Step: "Render", State: progress.StateCancelled, Reason: ReasonDependencyFailed},
	}
	if !slices.Equal(changes.Steps, wantSteps) {
		t.Errorf("step changes = %+v, want %+v", changes.Steps, wantSteps)
	}
	if got := g.Ready(); len(got) != 0 {
		t.Errorf("ready = %q: the independent task is running, not ready", got)
	}
	again := g.Finish("BakeTextures", progress.StateSucceeded, "")
	if len(again.Cancelled) != 0 || !slices.Equal(again.Steps, []StepChange{{Step: "BakeTextures", State: progress.StateSucceeded}}) {
		t.Errorf("the independent step ended with %+v", again)
	}
}

func tasksOf(g *Graph, cancelled []Cancelled) []Task {
	var out []Task
	for _, c := range cancelled {
		for _, task := range g.Tasks() {
			if task.ID == c.ID {
				out = append(out, task)
			}
		}
	}
	return out
}

func TestAStepSucceedsWhenAllItsTasksDid(t *testing.T) {
	g := testGraph(t, map[string]string{"Frames": "1-2"})
	for _, id := range []string{"CompileShaders", "BakeTextures"} {
		g.Begin(id)
		g.Finish(id, progress.StateSucceeded, "")
	}
	g.Begin("Render/frame=1")
	g.Begin("Render/frame=2")
	if c := g.Finish("Render/frame=1", progress.StateSucceeded, ""); len(c.Steps) != 0 {
		t.Errorf("the step ended with one task left: %+v", c.Steps)
	}
	c := g.Finish("Render/frame=2", progress.StateSucceeded, "")
	if !slices.Equal(c.Steps, []StepChange{{Step: "Render", State: progress.StateSucceeded}}) {
		t.Errorf("step changes = %+v", c.Steps)
	}
	if got := g.Counts(); got != (progress.Counts{Succeeded: 4}) {
		t.Errorf("counts = %+v", got)
	}
}

func TestCancelAllCancelsEveryQueuedTask(t *testing.T) {
	g := testGraph(t, map[string]string{"Frames": "1-2"})
	g.Begin("CompileShaders")
	c := g.CancelQueued(ReasonRunCancelled)
	if len(c.Cancelled) != 3 { // BakeTextures and the two frames; CompileShaders is running
		t.Errorf("cancelled = %+v", c.Cancelled)
	}
	if g.Done() {
		t.Error("Done with a task still running")
	}
	g.Finish("CompileShaders", progress.StateCancelled, ReasonUserCancelled)
	if !g.Done() {
		t.Error("not Done with every task terminal")
	}
	if got := g.Counts(); got.Cancelled != 4 {
		t.Errorf("counts = %+v", got)
	}
}

func TestNewGraphRefusesWhatCannotBeRun(t *testing.T) {
	tests := []struct {
		name  string
		specs []StepSpec
	}{
		{"an unknown dependency", []StepSpec{{Name: "A", DependsOn: []string{"B"}, Tasks: []Task{{ID: "A", Step: "A"}}}}},
		{"a cycle", []StepSpec{
			{Name: "A", DependsOn: []string{"B"}, Tasks: []Task{{ID: "A", Step: "A"}}},
			{Name: "B", DependsOn: []string{"A"}, Tasks: []Task{{ID: "B", Step: "B"}}},
		}},
		{"a repeated task id", []StepSpec{{Name: "A", Tasks: []Task{{ID: "A", Step: "A"}, {ID: "A", Step: "A"}}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewGraph(tc.specs); err == nil {
				t.Error("NewGraph accepted it")
			}
		})
	}
}
