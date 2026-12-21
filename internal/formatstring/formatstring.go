package formatstring

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Scope says which kind of value a reference names.
type Scope string

// The scopes of an OpenJD format string that this tool understands.
const (
	ScopeParam        Scope = "Param"
	ScopeRawParam     Scope = "RawParam"
	ScopeTaskParam    Scope = "Task.Param"
	ScopeTaskRawParam Scope = "Task.RawParam"
	ScopeSession      Scope = "Session"
)

// ErrSyntax is wrapped by every error that reports malformed text.
var ErrSyntax = errors.New("formatstring: syntax error")

// namePattern is an OpenJD identifier.
var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Reference is one {{...}} expression. Start and End are byte offsets: text[Start:End] is the
// whole expression including its braces.
type Reference struct {
	Scope Scope
	Name  string
	Start int
	End   int
}

// Lookup supplies the value of a reference.
type Lookup interface {
	Value(ref Reference) (string, error)
}

// scopes lists the scope prefixes, longest first so that Task.Param is not read as Task.
func scopes() []Scope {
	return []Scope{ScopeTaskRawParam, ScopeTaskParam, ScopeRawParam, ScopeParam, ScopeSession}
}

// References lists the references of text in order. An unclosed {{, an empty or invalid name
// and an unknown scope are errors that name the byte offset of the expression.
func References(text string) ([]Reference, error) {
	var refs []Reference
	for from := 0; ; {
		open := strings.Index(text[from:], "{{")
		if open < 0 {
			return refs, nil
		}
		start := from + open
		length := strings.Index(text[start+2:], "}}")
		if length < 0 {
			return nil, fmt.Errorf("%w: unclosed {{ at offset %d", ErrSyntax, start)
		}
		end := start + 2 + length + 2
		ref, err := parseExpression(text[start+2:end-2], start, end)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
		from = end
	}
}

func parseExpression(body string, start, end int) (Reference, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return Reference{}, fmt.Errorf("%w: empty reference at offset %d", ErrSyntax, start)
	}
	for _, scope := range scopes() {
		name, ok := strings.CutPrefix(body, string(scope)+".")
		if !ok {
			continue
		}
		if name == "" {
			return Reference{}, fmt.Errorf("%w: empty name after %s. at offset %d", ErrSyntax, scope, start)
		}
		if !namePattern.MatchString(name) {
			return Reference{}, fmt.Errorf("%w: invalid name %q at offset %d", ErrSyntax, name, start)
		}
		return Reference{Scope: scope, Name: name, Start: start, End: end}, nil
	}
	scope := body
	if dot := strings.LastIndex(body, "."); dot >= 0 {
		scope = body[:dot]
	}
	return Reference{}, fmt.Errorf("%w: unknown scope %q at offset %d", ErrSyntax, scope, start)
}

// Resolve replaces every reference of text with the value lookup gives for it. Text with no
// reference is returned unchanged. A failed lookup is an error that names the offset.
func Resolve(text string, lookup Lookup) (string, error) {
	refs, err := References(text)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	last := 0
	for _, ref := range refs {
		value, err := lookup.Value(ref)
		if err != nil {
			return "", fmt.Errorf("formatstring: offset %d: %s.%s: %w", ref.Start, ref.Scope, ref.Name, err)
		}
		out.WriteString(text[last:ref.Start])
		out.WriteString(value)
		last = ref.End
	}
	out.WriteString(text[last:])
	return out.String(), nil
}
