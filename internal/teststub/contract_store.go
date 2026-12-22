package teststub

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// Store is a place a run's state is kept. The runner's StateStore is adapted to it by the tests of
// their consumers.
type Store interface {
	// Load returns the state, or an error that errors.Is runstate.ErrNoState when nothing was saved.
	Load() (runstate.State, error)
	// Save replaces the state.
	Save(runstate.State) error
}

// FaultInjector is the hook the failed-save case needs: the store, or the adapter a test puts
// round it, fails its next Save. A store without it fails that case: the case never passes by
// skipping.
type FaultInjector interface {
	FailNextSave()
}

// StoreCase is one assertion of the state-store contract.
type StoreCase struct {
	Name string
	// Check runs the case against the stores newStore makes and returns what is wrong, or nil.
	Check func(t testing.TB, newStore func(testing.TB) Store) error
}

func storeSample(runID string) runstate.State {
	code := 255
	s := runstate.New(runID, runstate.Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"})
	s.Tasks["Render/frame=1"] = runstate.TaskState{
		State: runstate.TaskSucceeded,
		Attempts: []runstate.Attempt{
			{N: 1, Started: "2026-12-22T10:00:00.000Z", Ended: "2026-12-22T10:00:01.000Z", Outcome: "failed", ExitCode: &code, Reason: "exit_255", StdoutLog: "o1", StderrLog: "e1"},
			{N: 2, Started: "2026-12-22T10:00:03.000Z", Ended: "2026-12-22T10:00:04.000Z", Outcome: "succeeded", Reason: "ok", StdoutLog: "o2", StderrLog: "e2"},
		},
		Outputs: []runstate.Output{{Path: "output/a.tif", Size: 3, SHA256: "ab"}},
	}
	s.Tasks["Render/frame=2"] = runstate.TaskState{State: runstate.TaskQueued, Attempts: []runstate.Attempt{}, Outputs: []runstate.Output{}}
	return s
}

// scribble changes every part of s that a store could share with its caller.
func scribble(s *runstate.State) {
	s.RunID = "scribbled"
	for id, t := range s.Tasks {
		for i := range t.Attempts {
			t.Attempts[i].Reason = "scribbled"
			if t.Attempts[i].ExitCode != nil {
				*t.Attempts[i].ExitCode = -1
			}
		}
		for i := range t.Outputs {
			t.Outputs[i].Path = "scribbled"
		}
		t.State = "scribbled"
		s.Tasks[id] = t
	}
	s.Tasks["scribbled"] = runstate.TaskState{}
}

func mustLoad(s Store) (runstate.State, error) {
	got, err := s.Load()
	if err != nil {
		return runstate.State{}, fmt.Errorf("Load: %w", err)
	}
	return got, nil
}

func differs(what string, got, want runstate.State) error {
	if reflect.DeepEqual(got, want) {
		return nil
	}
	return fmt.Errorf("%s: got\n%+v\nwant\n%+v", what, got, want)
}

// StoreContractCases are the assertions of the state-store contract.
func StoreContractCases() []StoreCase {
	return []StoreCase{
		{"a store with nothing saved is ErrNoState", func(t testing.TB, newStore func(testing.TB) Store) error {
			got, err := newStore(t).Load()
			if !errors.Is(err, runstate.ErrNoState) {
				return fmt.Errorf("Load of an empty store = %+v, %v, want an error that is runstate.ErrNoState", got, err)
			}
			return nil
		}},
		{"save then load gives an equal state", func(t testing.TB, newStore func(testing.TB) Store) error {
			s, want := newStore(t), storeSample("a")
			if err := s.Save(want); err != nil {
				return fmt.Errorf("Save: %w", err)
			}
			got, err := mustLoad(s)
			if err != nil {
				return err
			}
			return differs("the loaded state", got, want)
		}},
		{"a later save replaces the earlier one", func(t testing.TB, newStore func(testing.TB) Store) error {
			s, second := newStore(t), storeSample("b")
			second.Tasks["Render/frame=2"] = runstate.TaskState{State: runstate.TaskFailed, Attempts: []runstate.Attempt{}, Outputs: []runstate.Output{}}
			for _, state := range []runstate.State{storeSample("a"), second} {
				if err := s.Save(state); err != nil {
					return fmt.Errorf("Save: %w", err)
				}
			}
			got, err := mustLoad(s)
			if err != nil {
				return err
			}
			return differs("after two saves", got, second)
		}},
		{"the loaded value is a copy", func(t testing.TB, newStore func(testing.TB) Store) error {
			s, want := newStore(t), storeSample("a")
			if err := s.Save(storeSample("a")); err != nil {
				return fmt.Errorf("Save: %w", err)
			}
			first, err := mustLoad(s)
			if err != nil {
				return err
			}
			scribble(&first)
			again, err := mustLoad(s)
			if err != nil {
				return err
			}
			return differs("after the caller changed what Load returned", again, want)
		}},
		{"the saved value is a copy", func(t testing.TB, newStore func(testing.TB) Store) error {
			s, given := newStore(t), storeSample("a")
			if err := s.Save(given); err != nil {
				return fmt.Errorf("Save: %w", err)
			}
			scribble(&given)
			got, err := mustLoad(s)
			if err != nil {
				return err
			}
			return differs("after the caller changed what it saved", got, storeSample("a"))
		}},
		{"a save that fails leaves the previous state loadable and unchanged", func(t testing.TB, newStore func(testing.TB) Store) error {
			s, want := newStore(t), storeSample("a")
			faults, ok := s.(FaultInjector)
			if !ok {
				return errors.New("the store has no FailNextSave: it cannot be shown to survive a failed save")
			}
			if err := s.Save(want); err != nil {
				return fmt.Errorf("Save: %w", err)
			}
			faults.FailNextSave()
			if err := s.Save(storeSample("b")); err == nil {
				return errors.New("a save that was made to fail returned no error")
			}
			got, err := mustLoad(s)
			if err != nil {
				return fmt.Errorf("after a failed save: %w", err)
			}
			return differs("after a failed save", got, want)
		}},
	}
}

// StoreContract asserts the state-store contract (constitution III, Liskov) of every Store that
// newStore makes: a fresh, empty one on each call.
func StoreContract(t *testing.T, newStore func(t *testing.T) Store) {
	t.Helper()
	for _, c := range StoreContractCases() {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Check(t, func(testing.TB) Store { return newStore(t) }); err != nil {
				t.Error(err)
			}
		})
	}
}
