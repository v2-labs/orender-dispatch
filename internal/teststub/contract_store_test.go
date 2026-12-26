package teststub

import (
	"errors"
	"fmt"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/runstate"
)

// memStore is a conforming store: it keeps copies, replaces on save and can fail its next save.
type memStore struct {
	state runstate.State
	has   bool
	fail  bool
}

func (m *memStore) Load() (runstate.State, error) {
	if !m.has {
		return runstate.State{}, runstate.ErrNoState
	}
	return m.state.Clone(), nil
}

func (m *memStore) Save(s runstate.State) error {
	if m.fail {
		m.fail = false
		return errors.New("injected fault")
	}
	m.state, m.has = s.Clone(), true
	return nil
}

func (m *memStore) FailNextSave() { m.fail = true }

// brokenStore is wrong in every way a store can be: it keeps what it is given, hands out what it
// keeps, answers an empty store with an empty state, forgets the old state when a save fails and
// has no hook to fail a save.
type brokenStore struct {
	state runstate.State
}

func (b *brokenStore) Load() (runstate.State, error) { return b.state, nil }
func (b *brokenStore) Save(s runstate.State) error {
	b.state = runstate.State{}
	b.state = s
	return nil
}

func TestStoreContractHoldsForAConformingStore(t *testing.T) {
	StoreContract(t, func(*testing.T) Store { return &memStore{} })
}

func TestStoreContractHasTheCasesOfTheTask(t *testing.T) {
	var names []string
	for _, c := range StoreContractCases() {
		names = append(names, c.Name)
	}
	for _, want := range []string{
		"a store with nothing saved is ErrNoState", "save then load gives an equal state", "a later save replaces the earlier one",
		"the loaded value is a copy", "the saved value is a copy", "a save that fails leaves the previous state loadable and unchanged",
	} {
		found := false
		for _, name := range names {
			found = found || name == want
		}
		if !found {
			t.Errorf("no case %q in %v", want, names)
		}
	}
}

// TestStoreContractFailsOnABrokenStore makes the suite fail on stores that are wrong, so that it
// cannot pass for lack of assertions.
func TestStoreContractFailsOnABrokenStore(t *testing.T) {
	violated := map[string]bool{}
	for _, c := range StoreContractCases() {
		if err := c.Check(t, func(testing.TB) Store { return &brokenStore{} }); err != nil {
			violated[c.Name] = true
		}
	}
	if len(violated) == 0 {
		t.Fatal("the broken store passed every case")
	}
	for _, name := range []string{
		"a store with nothing saved is ErrNoState", "the loaded value is a copy", "the saved value is a copy",
		"a save that fails leaves the previous state loadable and unchanged",
	} {
		if !violated[name] {
			t.Errorf("the broken store passed the case %q", name)
		}
	}
}

// mutant wraps a conforming store with one fault.
type mutantStore struct {
	*memStore
	load func(*memStore) (runstate.State, error)
	save func(*memStore, runstate.State) error
}

func (m mutantStore) Load() (runstate.State, error) {
	if m.load != nil {
		return m.load(m.memStore)
	}
	return m.memStore.Load()
}

func (m mutantStore) Save(s runstate.State) error {
	if m.save != nil {
		return m.save(m.memStore, s)
	}
	return m.memStore.Save(s)
}

// noHook is a conforming store with no way to fail a save.
type noHook struct{ m *memStore }

func (n noHook) Load() (runstate.State, error) { return n.m.Load() }
func (n noHook) Save(s runstate.State) error   { return n.m.Save(s) }

func TestStoreContractFailsOnTargetedMutants(t *testing.T) {
	mutants := []struct {
		name  string
		store func() Store
		cases []string // the cases that must catch it
	}{
		{"an empty store answers with a zero state", func() Store {
			return mutantStore{memStore: &memStore{}, load: func(m *memStore) (runstate.State, error) {
				if !m.has {
					return runstate.State{}, nil
				}
				return m.state.Clone(), nil
			}}
		}, []string{"a store with nothing saved is ErrNoState"}},
		{"Load hands out what it keeps", func() Store {
			return mutantStore{memStore: &memStore{}, load: func(m *memStore) (runstate.State, error) {
				if !m.has {
					return runstate.State{}, runstate.ErrNoState
				}
				return m.state, nil
			}}
		}, []string{"the loaded value is a copy"}},
		{"Save keeps what it is given", func() Store {
			return mutantStore{memStore: &memStore{}, save: func(m *memStore, s runstate.State) error {
				m.state, m.has = s, true
				return nil
			}}
		}, []string{"the saved value is a copy"}},
		{"the first save wins", func() Store {
			return mutantStore{memStore: &memStore{}, save: func(m *memStore, s runstate.State) error {
				if m.has {
					return nil
				}
				return m.Save(s)
			}}
		}, []string{"a later save replaces the earlier one"}},
		{"a failed save forgets the old state", func() Store {
			return mutantStore{memStore: &memStore{}, save: func(m *memStore, s runstate.State) error {
				if m.fail {
					m.fail, m.has, m.state = false, false, runstate.State{}
					return errors.New("injected fault")
				}
				return m.Save(s)
			}}
		}, []string{"a save that fails leaves the previous state loadable and unchanged"}},
		{"a failed save is reported as a success", func() Store {
			return mutantStore{memStore: &memStore{}, save: func(m *memStore, s runstate.State) error {
				if m.fail {
					m.fail = false
					return nil
				}
				return m.Save(s)
			}}
		}, []string{"a save that fails leaves the previous state loadable and unchanged"}},
		{"a store with no fault hook cannot pass the failed-save case", func() Store { return noHook{&memStore{}} },
			[]string{"a save that fails leaves the previous state loadable and unchanged"}},
	}
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			caught := map[string]bool{}
			for _, c := range StoreContractCases() {
				if err := c.Check(t, func(testing.TB) Store { return m.store() }); err != nil {
					caught[c.Name] = true
				}
			}
			for _, name := range m.cases {
				if !caught[name] {
					t.Errorf("the case %q did not catch the mutant (caught %s)", name, fmt.Sprint(caught))
				}
			}
		})
	}
}
