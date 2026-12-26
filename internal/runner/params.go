package runner

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/v2-labs/orender-dispatch/internal/formatstring"
	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// ErrParam marks a parameter value that does not fit its definition, or a name the template does
// not define. The command line maps it to a usage error.
var ErrParam = errors.New("runner: parameter")

// PathMapper maps a path of the submitter's machine to this machine (US7). The default is the
// identity.
type PathMapper interface {
	Map(path string) string
}

type identityMapper struct{}

func (identityMapper) Map(path string) string { return path }

// ParamInput is what NewParams reads: the template, the parameter_values.json values, the
// overrides of the command line, the bundle directory and the mapper of PATH values.
type ParamInput struct {
	Job        jobmodel.Job
	File       map[string]jobmodel.Value
	Overrides  map[string]string
	BundleRoot string
	Mapper     PathMapper
}

// Params are the effective values of a job's parameters.
type Params struct {
	defs   map[string]jobmodel.ParameterDefinition
	values map[string]string // the effective value as text; a PATH is joined and cleaned
	given  map[string]string // the effective value as it was given, before a PATH is joined
	mapper PathMapper
}

// NewParams resolves every parameter: the template default, then parameter_values.json, then the
// override. A value is checked against its definition, and a name the template does not define
// is an error that wraps ErrParam.
func NewParams(in ParamInput) (*Params, error) {
	p := &Params{defs: map[string]jobmodel.ParameterDefinition{}, values: map[string]string{}, given: map[string]string{}, mapper: in.Mapper}
	if p.mapper == nil {
		p.mapper = identityMapper{}
	}
	for _, def := range in.Job.Parameters {
		p.defs[def.Name] = def
	}
	for _, def := range in.Job.Parameters {
		text, given := "", false
		if def.Default != nil {
			text, given = valueText(*def.Default), true
		}
		if v, ok := in.File[def.Name]; ok {
			text, given = valueText(v), true
		}
		if v, ok := in.Overrides[def.Name]; ok {
			text, given = v, true
		}
		if !given {
			return nil, paramError(def.Name, "has no default and no value")
		}
		if err := checkValue(def, text); err != nil {
			return nil, err
		}
		p.given[def.Name] = text
		if def.Type == jobmodel.ParameterPath {
			text = joinBundle(in.BundleRoot, text)
		}
		p.values[def.Name] = text
	}
	for _, source := range []struct {
		what  string
		names []string
	}{{"parameter_values.json", fileNames(in.File)}, {"--param", overrideNames(in.Overrides)}} {
		for _, name := range source.names {
			if _, ok := p.defs[name]; !ok {
				return nil, paramError(name, "is not a parameter of the template ("+source.what+")")
			}
		}
	}
	return p, nil
}

func fileNames(m map[string]jobmodel.Value) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func overrideNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func paramError(name, message string) error {
	return fmt.Errorf("%w %s: %s", ErrParam, name, message)
}

// valueText writes a Value as the text a command line would give.
func valueText(v jobmodel.Value) string {
	switch v.Kind {
	case jobmodel.KindInt:
		return strconv.FormatInt(v.Int, 10)
	case jobmodel.KindFloat:
		return strconv.FormatFloat(v.Float, 'g', -1, 64)
	}
	return v.String
}

// joinBundle joins a relative PATH value with the bundle directory and cleans it; an absolute
// value is only cleaned. No Unicode normalisation is done (A-1).
func joinBundle(root, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(root, value)
}

// checkValue checks text against the definition: the type, the allowed values, the bounds and the
// length.
func checkValue(def jobmodel.ParameterDefinition, text string) error {
	var number float64
	switch def.Type {
	case jobmodel.ParameterInt:
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return paramError(def.Name, fmt.Sprintf("%q is not an integer", text))
		}
		number = float64(n)
	case jobmodel.ParameterFloat:
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return paramError(def.Name, fmt.Sprintf("%q is not a number", text))
		}
		number = f
	}
	if len(def.AllowedValues) > 0 && !slices.ContainsFunc(def.AllowedValues, func(v jobmodel.Value) bool { return sameValue(def.Type, v, text) }) {
		return paramError(def.Name, fmt.Sprintf("%q is not one of the allowed values", text))
	}
	if def.Type == jobmodel.ParameterInt || def.Type == jobmodel.ParameterFloat {
		if def.MinValue != nil && number < numberOf(*def.MinValue) {
			return paramError(def.Name, fmt.Sprintf("%s is below the minimum %s", text, valueText(*def.MinValue)))
		}
		if def.MaxValue != nil && number > numberOf(*def.MaxValue) {
			return paramError(def.Name, fmt.Sprintf("%s is above the maximum %s", text, valueText(*def.MaxValue)))
		}
		return nil
	}
	length := utf8.RuneCountInString(text)
	if def.MinLength != nil && length < *def.MinLength {
		return paramError(def.Name, fmt.Sprintf("is %d characters, below the minimum length %d", length, *def.MinLength))
	}
	if def.MaxLength != nil && length > *def.MaxLength {
		return paramError(def.Name, fmt.Sprintf("is %d characters, above the maximum length %d", length, *def.MaxLength))
	}
	return nil
}

func numberOf(v jobmodel.Value) float64 {
	if v.Kind == jobmodel.KindInt {
		return float64(v.Int)
	}
	return v.Float
}

// sameValue reports whether an allowed value is the one in text.
func sameValue(t jobmodel.ParameterType, allowed jobmodel.Value, text string) bool {
	switch t {
	case jobmodel.ParameterInt, jobmodel.ParameterFloat:
		f, err := strconv.ParseFloat(text, 64)
		return err == nil && f == numberOf(allowed)
	}
	return valueText(allowed) == text
}

// Raw is the effective value of a parameter as text. A PATH value is joined with the bundle and
// cleaned but not mapped.
func (p *Params) Raw(name string) (string, bool) {
	v, ok := p.values[name]
	return v, ok
}

// Given is every effective value as text, as it was given: a PATH value is not joined with the
// bundle directory, so the same job gives the same values wherever the bundle is. The identity of
// a run is made from it.
func (p *Params) Given() map[string]string { return maps.Clone(p.given) }

// Int is the effective value of an INT parameter.
func (p *Params) Int(name string) (int, bool) {
	n, err := strconv.Atoi(p.values[name])
	return n, err == nil && p.defs[name].Type == jobmodel.ParameterInt
}

// Resolve substitutes the format strings of text. task holds the task parameters. Param.X is the
// parameter's value, with a PATH value mapped; RawParam.X is never mapped. Session references
// are not supported.
func (p *Params) Resolve(text string, task map[string]int) (string, error) {
	return formatstring.Resolve(text, paramLookup{p, task})
}

type paramLookup struct {
	p    *Params
	task map[string]int
}

func (l paramLookup) Value(ref formatstring.Reference) (string, error) {
	switch ref.Scope {
	case formatstring.ScopeParam, formatstring.ScopeRawParam:
		value, ok := l.p.values[ref.Name]
		if !ok {
			return "", fmt.Errorf("no parameter %s", ref.Name)
		}
		if ref.Scope == formatstring.ScopeParam && l.p.defs[ref.Name].Type == jobmodel.ParameterPath {
			return l.p.mapper.Map(value), nil
		}
		return value, nil
	case formatstring.ScopeTaskParam, formatstring.ScopeTaskRawParam:
		n, ok := l.task[ref.Name]
		if !ok {
			return "", fmt.Errorf("no task parameter %s", ref.Name)
		}
		return strconv.Itoa(n), nil
	}
	return "", fmt.Errorf("%s references are not supported", ref.Scope)
}

// ResolveAction resolves an action's command and arguments into an argument vector.
func (p *Params) ResolveAction(a jobmodel.Action, task map[string]int) ([]string, error) {
	argv := make([]string, 0, 1+len(a.Args))
	for _, text := range append([]string{a.Command}, a.Args...) {
		resolved, err := p.Resolve(text, task)
		if err != nil {
			return nil, fmt.Errorf("%w in %q", err, strings.TrimSpace(text))
		}
		argv = append(argv, resolved)
	}
	return argv, nil
}
