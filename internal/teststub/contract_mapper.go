package teststub

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// Mapper maps a path of the submitter's machine to this machine. The runner's PathMapper is
// adapted to it by the tests of their consumers.
type Mapper interface {
	Map(path string) string
}

// MapperCase is one assertion of the path-mapper contract.
type MapperCase struct {
	Name string
	// Check runs the case against the mappers newMapper makes (a fresh one on each call) and
	// returns what is wrong, or nil. unmatched are paths that no rule of the mapper applies to.
	Check func(t testing.TB, newMapper func(testing.TB) Mapper, unmatched []string) error
}

// mapperProbes are the inputs every case runs besides the unmatched ones: paths of both kinds, so
// that a mapper with a rule has something to map and one without has none.
func mapperProbes() []string {
	return []string{
		"/Volumes/render", "/Volumes/render/job/scene", "/Volumes/render/", "/Volumes//render///job",
		"/mnt/render/job", "/", "/a", "/a/b/c", "relative/x", "/with space/é", "/Volumes/render/shows/a/x",
	}
}

// table is the inputs of a case: the unmatched ones first, then the probes, the empty string
// excluded (a mapper owes it nothing).
func table(unmatched []string) []string {
	var out []string
	for _, p := range slices.Concat(unmatched, mapperProbes()) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// answers asks m about each input in the order given and returns the answers by input.
func answers(m Mapper, inputs []string) map[string]string {
	out := make(map[string]string, len(inputs))
	for _, in := range inputs {
		out[in] = m.Map(in)
	}
	return out
}

// MapperContractCases are the assertions of the path-mapper contract.
func MapperContractCases() []MapperCase {
	return []MapperCase{
		{"the same input always gives the same output", func(t testing.TB, newMapper func(testing.TB) Mapper, unmatched []string) error {
			inputs := table(unmatched)
			// Each input in turn, 100 times in a row, then all together 100 times: a mapper that
			// answers differently on one call of many is seen either way.
			for _, in := range inputs {
				m := newMapper(t)
				first := m.Map(in)
				for call := 2; call <= 100; call++ {
					if got := m.Map(in); got != first {
						return fmt.Errorf("Map(%q) gave %q on call 1 and %q on call %d", in, first, got, call)
					}
				}
			}
			m := newMapper(t)
			first := answers(m, inputs)
			for round := 2; round <= 100; round++ {
				for _, in := range inputs {
					if got := m.Map(in); got != first[in] {
						return fmt.Errorf("Map(%q) gave %q in round 1 and %q in round %d", in, first[in], got, round)
					}
				}
			}
			return nil
		}},
		{"an unmatched input comes back unchanged", func(t testing.TB, newMapper func(testing.TB) Mapper, unmatched []string) error {
			if len(unmatched) == 0 {
				return errors.New("no unmatched input was given: the case would assert nothing")
			}
			m := newMapper(t)
			for _, in := range unmatched {
				if got := m.Map(in); got != in {
					return fmt.Errorf("Map(%q) = %q, want it unchanged", in, got)
				}
			}
			return nil
		}},
		{"no state is carried between calls", func(t testing.TB, newMapper func(testing.TB) Mapper, unmatched []string) error {
			inputs := table(unmatched)
			backwards := slices.Clone(inputs)
			slices.Reverse(backwards)
			forward := answers(newMapper(t), inputs)
			// The same table in the other order, on a fresh mapper and on one that has just been
			// asked all of it.
			used := newMapper(t)
			answers(used, inputs)
			for what, got := range map[string]map[string]string{
				"on a fresh mapper in reverse order": answers(newMapper(t), backwards),
				"on a used mapper in reverse order":  answers(used, backwards),
				"on a used mapper, forward again":    answers(used, inputs),
			} {
				for _, in := range inputs {
					if got[in] != forward[in] {
						return fmt.Errorf("Map(%q) = %q %s, but %q the first time", in, got[in], what, forward[in])
					}
				}
			}
			return nil
		}},
		{"the output for a non-empty input is non-empty", func(t testing.TB, newMapper func(testing.TB) Mapper, unmatched []string) error {
			m := newMapper(t)
			for _, in := range table(unmatched) {
				if got := m.Map(in); got == "" {
					return fmt.Errorf("Map(%q) is the empty string", in)
				}
			}
			return nil
		}},
	}
}

// MapperContract asserts the path-mapper contract (constitution III, Liskov) of every Mapper
// that newMapper makes: a fresh one on each call. unmatched are paths that no rule of the
// mapper applies to, which it must give back unchanged; the suite fails when there are none.
func MapperContract(t *testing.T, newMapper func(t *testing.T) Mapper, unmatched []string) {
	t.Helper()
	for _, c := range MapperContractCases() {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Check(t, func(testing.TB) Mapper { return newMapper(t) }, unmatched); err != nil {
				t.Error(err)
			}
		})
	}
}
