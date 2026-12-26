package teststub

import (
	"fmt"
	"strings"
	"testing"
)

// prefixMapper is a conforming mapper: /Volumes/render/... becomes /mnt/render/..., and every
// other path is unchanged.
type prefixMapper struct{}

func (prefixMapper) Map(path string) string {
	if rest, ok := strings.CutPrefix(path, "/Volumes/render"); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
		return "/mnt/render" + rest
	}
	return path
}

var mapperUnmatched = []string{"/other/job", "/Volumes/render2/job", "relative/x"}

func TestMapperContractHoldsForAConformingMapper(t *testing.T) {
	MapperContract(t, func(*testing.T) Mapper { return prefixMapper{} }, mapperUnmatched)
}

func TestMapperContractHasTheCasesOfTheTask(t *testing.T) {
	var names []string
	for _, c := range MapperContractCases() {
		names = append(names, c.Name)
	}
	for _, want := range []string{
		"the same input always gives the same output", "an unmatched input comes back unchanged",
		"no state is carried between calls", "the output for a non-empty input is non-empty",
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

// flaky answers differently on its second call.
type flaky struct{ calls int }

func (f *flaky) Map(path string) string {
	f.calls++
	if f.calls == 2 {
		return path + "?"
	}
	return prefixMapper{}.Map(path)
}

type emptyMapper struct{}

func (emptyMapper) Map(string) string { return "" }

// everyNth answers differently on every 50th call, so only a long run sees it.
type everyNth struct{ calls int }

func (e *everyNth) Map(path string) string {
	e.calls++
	if e.calls%50 == 0 {
		return path + "?"
	}
	return prefixMapper{}.Map(path)
}

// rewritesUnmatched maps a path nothing applies to.
type rewritesUnmatched struct{}

func (rewritesUnmatched) Map(path string) string { return "/mnt" + path }

// counting carries state from one input to the next: its answer depends on how many paths it has
// been asked about, whatever the path.
type counting struct{ seen int }

func (c *counting) Map(path string) string {
	c.seen++
	out := prefixMapper{}.Map(path)
	if c.seen > 3 && out != path {
		return out + "/"
	}
	return out
}

// emptyForSome returns the empty string for one non-empty input.
type emptyForSome struct{}

func (emptyForSome) Map(path string) string {
	if path == "/" {
		return ""
	}
	return prefixMapper{}.Map(path)
}

func TestMapperContractFailsOnTargetedMutants(t *testing.T) {
	mutants := []struct {
		name   string
		mapper func() Mapper
		cases  []string // the cases that must catch it
	}{
		{"one that answers differently on its second call", func() Mapper { return &flaky{} }, []string{"the same input always gives the same output"}},
		{"one that answers differently only after many calls", func() Mapper { return &everyNth{} }, []string{"the same input always gives the same output"}},
		{"one that returns the empty string", func() Mapper { return emptyMapper{} }, []string{"the output for a non-empty input is non-empty"}},
		{"one that returns the empty string for one input", func() Mapper { return emptyForSome{} }, []string{"the output for a non-empty input is non-empty"}},
		{"one that maps an unmatched path", func() Mapper { return rewritesUnmatched{} }, []string{"an unmatched input comes back unchanged"}},
		{"one that carries state between inputs", func() Mapper { return &counting{} }, []string{"no state is carried between calls"}},
	}
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			caught := map[string]bool{}
			for _, c := range MapperContractCases() {
				if err := c.Check(t, func(testing.TB) Mapper { return m.mapper() }, mapperUnmatched); err != nil {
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

// TestMapperContractFailsWithoutUnmatchedInputs makes the suite refuse to pass for lack of input.
func TestMapperContractFailsWithoutUnmatchedInputs(t *testing.T) {
	failed := false
	for _, c := range MapperContractCases() {
		if c.Check(t, func(testing.TB) Mapper { return prefixMapper{} }, nil) != nil {
			failed = true
		}
	}
	if !failed {
		t.Error("the suite passed with no unmatched input: a mapper that maps everything could pass")
	}
}
