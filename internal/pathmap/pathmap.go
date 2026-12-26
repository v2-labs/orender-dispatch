package pathmap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// The formats of a rule's source path (OpenJD pathmapping-1.0).
const (
	FormatPOSIX   = "POSIX"
	FormatWindows = "WINDOWS"
	// formatURI is refused: it needs the EXPR extension, which this tool does not support (P-10).
	formatURI = "URI"
)

// Version is the one document version this tool reads.
const Version = "pathmapping-1.0"

// Rule is one source-to-destination mapping.
type Rule struct {
	SourcePathFormat string `json:"source_path_format"`
	SourcePath       string `json:"source_path"`
	DestinationPath  string `json:"destination_path"`
}

// Rules is an OpenJD pathmapping-1.0 document.
type Rules struct {
	Version string `json:"version"`
	Rules   []Rule `json:"path_mapping_rules"`
}

// Parse reads a rules document. The error names the rule it refuses by its index in
// path_mapping_rules, counted from 0 as in the document.
func Parse(data []byte) (*Rules, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var rules Rules
	if err := dec.Decode(&rules); err != nil {
		return nil, fmt.Errorf("not a pathmapping JSON document: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not a pathmapping JSON document: data after the document")
	}
	if rules.Version != Version {
		return nil, fmt.Errorf("version %q is not %q", rules.Version, Version)
	}
	for i, rule := range rules.Rules {
		if err := rule.check(); err != nil {
			return nil, fmt.Errorf("path_mapping_rules[%d]: %w", i, err)
		}
	}
	return &rules, nil
}

func (r Rule) check() error {
	switch r.SourcePathFormat {
	case FormatPOSIX, FormatWindows:
	case formatURI:
		return errors.New(`source_path_format "URI" needs the EXPR extension, which this tool does not support`)
	default:
		return fmt.Errorf(`source_path_format %q is not POSIX or WINDOWS`, r.SourcePathFormat)
	}
	if !r.absoluteSource() {
		return fmt.Errorf("source_path %q is not absolute", r.SourcePath)
	}
	if r.DestinationPath == "" {
		return errors.New("destination_path is empty")
	}
	return nil
}

// absoluteSource reports whether the source is absolute in its own format: a POSIX path begins
// with a slash; a WINDOWS one with a drive and a separator, a separator, or two backslashes.
func (r Rule) absoluteSource() bool {
	s := r.SourcePath
	if r.SourcePathFormat == FormatPOSIX {
		return strings.HasPrefix(s, "/")
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\`) {
		return true
	}
	return len(s) >= 3 && isLetter(s[0]) && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// components splits a POSIX path at "/" and drops the empty parts, so that repeated and trailing
// separators do not matter.
func components(path string) []string {
	var out []string
	for part := range strings.SplitSeq(path, "/") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Map maps path with the rule whose source has the most components and is a prefix of the path's
// components, the last of equal ones, and returns that rule. The comparison is component by
// component and case-sensitive, so /Volumes/render2 is not under /Volumes/render. A relative
// path, a path no rule applies to and a WINDOWS rule's source (which never matches) leave path
// unchanged, with a nil rule.
func (r *Rules) Map(path string) (string, *Rule) {
	if r == nil || !strings.HasPrefix(path, "/") {
		return path, nil
	}
	value := components(path)
	var best *Rule
	bestLen := -1
	var bestParts []string
	for i := range r.Rules {
		rule := &r.Rules[i]
		if rule.SourcePathFormat != FormatPOSIX {
			continue
		}
		source := components(rule.SourcePath)
		if len(source) < bestLen || len(source) > len(value) || !hasPrefix(value, source) {
			continue
		}
		best, bestLen, bestParts = rule, len(source), source
	}
	if best == nil {
		return path, nil
	}
	rest := value[len(bestParts):]
	mapped := best.DestinationPath
	if len(rest) > 0 {
		mapped = strings.TrimRight(mapped, "/") + "/" + strings.Join(rest, "/")
	}
	if strings.HasSuffix(path, "/") && !strings.HasSuffix(mapped, "/") {
		mapped += "/"
	}
	return mapped, best
}

func hasPrefix(value, prefix []string) bool {
	for i, part := range prefix {
		if value[i] != part {
			return false
		}
	}
	return true
}

// WindowsRules are the indexes of the WINDOWS rules, which are accepted and never match (P-10).
func (r *Rules) WindowsRules() []int {
	if r == nil {
		return nil
	}
	var out []int
	for i, rule := range r.Rules {
		if rule.SourcePathFormat == FormatWindows {
			out = append(out, i)
		}
	}
	return out
}
