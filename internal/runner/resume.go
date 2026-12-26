package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// StateStore is where the runner keeps the state of a run. It is declared here, where it is used
// (constitution III): runstate's file store is one implementation and a test's fake another, and
// teststub.StoreContract holds both to the same rules.
type StateStore interface {
	// Load returns the saved state, or an error that errors.Is runstate.ErrNoState.
	Load() (runstate.State, error)
	// Save replaces the saved state as a whole.
	Save(runstate.State) error
}

// StateMode says what to do with a state that an earlier run left.
type StateMode int

const (
	// StateAuto resumes a state that fits and starts afresh when there is none (run).
	StateAuto StateMode = iota
	// StateRestart discards whatever there is, even a state that does not fit or cannot be read
	// (run --restart).
	StateRestart
	// StateMustResume refuses to start without a state (resume).
	StateMustResume
)

// OpenInput is what OpenState needs.
type OpenInput struct {
	Store StateStore
	// Files is the bundle directory, where the outputs of the tasks are.
	Files fs.FS
	// Identity is the identity of this run: the bundle's files and the parameters.
	Identity runstate.Identity
	Mode     StateMode
	Tasks    []Task
	// NewRunID makes the identifier of a run that starts afresh.
	NewRunID func() (string, error)
}

// Opened is the state a run starts from.
type Opened struct {
	// State is what was saved: every task, with the record of the ones that are skipped.
	State runstate.State
	// Skip are the tasks that are done and whose outputs still match.
	Skip []string
	// Resumed is true when an earlier state was used.
	Resumed bool
}

// attemptsBefore is the highest attempt number a task has recorded, 0 when it has none. The
// attempts of a run that resumes it follow that number, and have a retry budget of their own.
func attemptsBefore(t runstate.TaskState) int {
	n := 0
	for _, a := range t.Attempts {
		n = max(n, a.N)
	}
	return n
}

// attemptLogName is the name of a log file of an attempt: attempt-<N>.stdout.log or .stderr.log.
var attemptLogName = regexp.MustCompile(`^attempt-([0-9]+)\.(?:stdout|stderr)\.log$`)

// attemptsOnDisk is the highest attempt number that has a log in the task's log directory under
// runDir, 0 when it has none. An attempt that was killed with SIGKILL, or by the machine dying,
// never reached the state file but left its logs; a resume numbers its attempts past them, so the
// partial logs are kept and never overwritten.
func attemptsOnDisk(runDir string, task Task) int {
	stdout, _ := attemptLogs(task, 1)
	entries, err := os.ReadDir(filepath.Join(runDir, filepath.FromSlash(path.Dir(stdout))))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if m := attemptLogName.FindStringSubmatch(e.Name()); m != nil {
			if v, err := strconv.Atoi(m[1]); err == nil {
				n = max(n, v)
			}
		}
	}
	return n
}

// OpenState loads the state of an earlier run, decides which tasks are done, and saves the state
// this run starts from. It changes nothing when it refuses: a state that belongs to another
// bundle or cannot be read is an error that wraps runstate.ErrIdentity or ErrCorrupt, no state
// under StateMustResume wraps runstate.ErrNoState; StateRestart refuses nothing.
func OpenState(in OpenInput) (Opened, error) {
	ids := make([]string, len(in.Tasks))
	for i, t := range in.Tasks {
		ids[i] = t.ID
	}
	var prev runstate.State
	have := false
	if in.Mode != StateRestart {
		var err error
		switch prev, err = in.Store.Load(); {
		case err == nil:
			have = true
		case errors.Is(err, runstate.ErrNoState) && in.Mode == StateMustResume:
			return Opened{}, fmt.Errorf("there is no saved state to resume: %w", err)
		case errors.Is(err, runstate.ErrNoState):
		default:
			return Opened{}, err
		}
	}
	var skip []string
	var runID string
	if have {
		var err error
		if skip, err = runstate.Resume(prev, in.Identity, ids, in.Files); err != nil {
			return Opened{}, err
		}
		runID = prev.RunID
	} else {
		var err error
		if runID, err = in.NewRunID(); err != nil {
			return Opened{}, err
		}
	}
	state := runstate.New(runID, in.Identity)
	// A task this run does not know (a frame that left the range) keeps its record. A task it
	// runs again keeps its attempts, which its new ones follow, and loses the outputs it no
	// longer has.
	for id, task := range prev.Tasks {
		state.Tasks[id] = task.Clone()
	}
	for _, id := range ids {
		if slices.Contains(skip, id) {
			continue
		}
		attempts := []runstate.Attempt{}
		if have {
			attempts = append(attempts, prev.Tasks[id].Clone().Attempts...)
		}
		state.Tasks[id] = runstate.TaskState{State: runstate.TaskQueued, Attempts: attempts, Outputs: []runstate.Output{}}
	}
	if err := in.Store.Save(state); err != nil {
		return Opened{}, err
	}
	return Opened{State: state, Skip: skip, Resumed: have}, nil
}

// keeper holds the state of a running run and saves it. It is used from Run's goroutine alone.
type keeper struct {
	store StateStore
	state runstate.State
	log   io.Writer
	err   error // the first failure to save
}

// newKeeper returns the keeper of a run that has a store and a state to start from, else nil. A
// nil keeper records nothing.
func newKeeper(cfg Config) *keeper {
	if cfg.Store == nil || cfg.Opened == nil {
		return nil
	}
	return &keeper{store: cfg.Store, state: cfg.Opened.State.Clone(), log: cfg.Log}
}

// save writes the state. A failure is kept and said once in the run log, and the run goes on.
func (k *keeper) save() {
	err := k.store.Save(k.state)
	if err == nil || k.err != nil {
		return
	}
	k.err = err
	if k.log != nil {
		fmt.Fprintf(k.log, "warning: could not save the run state, a resume may redo work: %v\n", err)
	}
}

func (k *keeper) task(id string) runstate.TaskState {
	if t, ok := k.state.Tasks[id]; ok {
		return t
	}
	return runstate.TaskState{Attempts: []runstate.Attempt{}, Outputs: []runstate.Output{}}
}

// attemptEnded records an attempt that ended, the state the task is in after it and the outputs
// it left, and saves.
func (k *keeper) attemptEnded(task Task, n int, res Result, state string, outputs []runstate.Output) {
	if k == nil {
		return
	}
	t := k.task(task.ID)
	stdout, stderr := attemptLogs(task, n)
	outcome := "failed"
	switch {
	case res.Reason == ResultOK:
		outcome = "succeeded"
	case res.Interrupted:
		outcome = "cancelled"
	}
	a := runstate.Attempt{
		N: n, Started: stamp(res.Started), Ended: stamp(res.Ended), Outcome: outcome, Signal: res.Signal, Reason: res.Reason,
		StdoutLog: stdout, StderrLog: stderr,
	}
	if res.ExitCode != nil {
		code := *res.ExitCode
		a.ExitCode = &code
	}
	t.Attempts = append(t.Attempts[:len(t.Attempts):len(t.Attempts)], a)
	t.State = state
	if outputs != nil {
		t.Outputs = outputs
	}
	k.state.Tasks[task.ID] = t
	k.save()
}

// cancelled records tasks that were cancelled without an attempt, and saves.
func (k *keeper) cancelled(ids ...string) {
	if k == nil || len(ids) == 0 {
		return
	}
	for _, id := range ids {
		t := k.task(id)
		t.State = runstate.TaskCancelled
		k.state.Tasks[id] = t
	}
	k.save()
}

// stamp is a time as the state file and the progress events write it.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// describeOutputs checksums the files a task left, after a successful attempt.
func describeOutputs(root string, task Task) ([]runstate.Output, error) {
	files := os.DirFS(root)
	outs := make([]runstate.Output, 0, len(task.ExpectedOutputs))
	for _, rel := range task.ExpectedOutputs {
		o, err := runstate.Describe(files, rel)
		if err != nil {
			return nil, err
		}
		outs = append(outs, o)
	}
	return outs, nil
}
