package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// An attempt that was killed by SIGKILL, or by the machine dying, never reached the state file but
// did leave its logs. A resume numbers its next attempt past the highest attempt of the state and
// the highest attempt-N log in the task's log directory, so those partial logs are kept.
func TestTheNextAttemptIsPastEveryAttemptTheStateAndTheLogDirectoryKnow(t *testing.T) {
	tests := []struct {
		name    string
		planted []string // files in the task's log directory that the state does not know
		restart bool
		want    int // the attempt the resumed run makes
	}{
		{"nothing planted: the state's attempt 1 and then 2", nil, false, 2},
		{"a stdout log of attempt 3", []string{"attempt-3.stdout.log"}, false, 4},
		{"a stderr log of attempt 5 alone", []string{"attempt-5.stderr.log"}, false, 6},
		{"both logs of attempt 3 and 4", []string{"attempt-3.stdout.log", "attempt-3.stderr.log", "attempt-4.stdout.log"}, false, 5},
		{"a log below the state's own attempt", []string{"attempt-1.stdout.log"}, false, 2},
		{"a two-digit attempt, a number and not a string", []string{"attempt-9.stdout.log", "attempt-10.stdout.log"}, false, 11},
		{"files that are not attempt logs", []string{"attempt-9.txt", "attempt-.stdout.log", "attempt-07x.stdout.log", "attempt-8.log", "notes-9.stdout.log"}, false, 2},
		{"--restart discards the state and its numbering", []string{"attempt-3.stdout.log"}, true, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var starts counter
			sr := newStateRig(t, 1, 1, numbered(&starts, 1)) // start 1 of frame 3 fails, no retry
			opened, err := sr.open(t, StateAuto)
			if err != nil {
				t.Fatal(err)
			}
			if sum := sr.run(t, opened); sum.ExitCode != ExitTaskFailed {
				t.Fatalf("first run: %+v", sum)
			}
			logs := filepath.Join(sr.root, "run", "logs", "Render", "frame=3")
			planted := map[string][]byte{}
			for _, name := range tc.planted {
				data := []byte("partial output of " + name + "\nwithout a final newline")
				if err := os.WriteFile(filepath.Join(logs, name), data, 0o644); err != nil {
					t.Fatal(err)
				}
				planted[name] = data
			}
			if len(tc.planted) > 0 && len(planted) == 0 {
				t.Fatal("nothing was planted")
			}

			sr.freshGraph(t, 1)
			mode := StateAuto
			if tc.restart {
				mode = StateRestart
			}
			again, err := sr.open(t, mode)
			if err != nil {
				t.Fatal(err)
			}
			if sum := sr.run(t, again); sum.ExitCode != 0 {
				t.Fatalf("resume: %+v", sum)
			}

			var started []int
			for _, e := range sr.rec.taskEvents("Render/frame=3") {
				if e.State == progress.StateStarted {
					started = append(started, e.Attempt)
				}
			}
			// The recorder holds both runs: the first run's attempt 1 comes first.
			if len(started) != 2 || started[1] != tc.want {
				t.Fatalf("frame 3 started with attempts %v, want [1 %d]", started, tc.want)
			}
			if !tc.restart {
				// What is planted is kept to the byte, and the skipped numbers are not in the state.
				for name, want := range planted {
					if got, err := os.ReadFile(filepath.Join(logs, name)); err != nil || string(got) != string(want) {
						t.Errorf("%s changed on resume: %q, %v", name, got, err)
					}
				}
				final, err := sr.store.Load()
				if err != nil {
					t.Fatal(err)
				}
				var numbers []int
				for _, a := range final.Tasks["Render/frame=3"].Attempts {
					numbers = append(numbers, a.N)
				}
				if !slices.Equal(numbers, []int{1, tc.want}) {
					t.Errorf("the state records attempts %v, want [1 %d]: a skipped number is not recorded", numbers, tc.want)
				}
				for _, stream := range []string{"stdout", "stderr"} {
					name := "attempt-" + strconv.Itoa(tc.want) + "." + stream + ".log"
					if _, err := os.Stat(filepath.Join(logs, name)); err != nil {
						t.Errorf("the resumed attempt wrote no %s: %v", name, err)
					}
				}
			}
		})
	}
}

func TestATaskNeverRunBeforeHasNoLogDirectoryAndNumbersFromOne(t *testing.T) {
	sr := newStateRig(t, 1, 1, nil)
	opened, err := sr.open(t, StateAuto)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sr.run(t, opened); sum.ExitCode != 0 {
		t.Fatalf("run: %+v", sum)
	}
	for _, e := range sr.rec.all() {
		if task, ok := e.(*progress.TaskEvent); ok && task.State == progress.StateStarted && task.Attempt != 1 {
			t.Errorf("%s started with attempt %d, want 1", task.TaskID, task.Attempt)
		}
	}
	if got, _ := sr.store.Load(); got.Tasks["Render/frame=3"].State != runstate.TaskSucceeded {
		t.Errorf("frame 3 = %+v", got.Tasks["Render/frame=3"])
	}
}
