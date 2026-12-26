package schemacheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// maxDepth bounds the nesting a validation follows, so a $ref that leads back to itself ends in
// an error and not in a stack overflow.
const maxDepth = 64

// maxReported bounds the violations an error lists.
const maxReported = 20

// Schema is a compiled JSON Schema. It is immutable after Compile and safe for concurrent use.
type Schema struct {
	root *node
}

// node is one schema object.
type node struct {
	types      []string
	required   []string
	properties map[string]*node
	// additional is nil when additionalProperties is absent or true; forbidden is true for false.
	additional *node
	forbidden  bool
	enum       []any
	hasEnum    bool
	constant   any
	hasConst   bool
	minimum    *float64
	maximum    *float64
	pattern    *regexp.Regexp
	items      *node
	oneOf      []*node
	refName    string
	ref        *node
}

// isAnnotation reports whether k is a keyword a schema may carry that changes nothing.
func isAnnotation(k string) bool {
	switch k {
	case "$schema", "$id", "$comment", "title", "description":
		return true
	}
	return false
}

// isJSONType reports whether name is one a type keyword may use.
func isJSONType(name string) bool {
	switch name {
	case "object", "array", "string", "integer", "number", "boolean", "null":
		return true
	}
	return false
}

// Compile reads a JSON Schema. It fails on a document that is not a schema, on a keyword it does
// not implement and on a $ref it cannot resolve.
func Compile(schema []byte) (*Schema, error) {
	var doc any
	if err := decodeOne(schema, &doc); err != nil {
		return nil, fmt.Errorf("schemacheck: the schema is not a JSON document: %w", err)
	}
	raw, ok := doc.(map[string]any)
	if !ok {
		return nil, errors.New("schemacheck: the schema is not a JSON object")
	}
	c := &compiler{defs: map[string]*node{}}
	if defs, present := raw["$defs"]; present {
		table, ok := defs.(map[string]any)
		if !ok {
			return nil, errors.New("schemacheck: $defs must be an object of schemas")
		}
		// Every definition exists before any of them is built, so they may refer to each other.
		for name := range table {
			c.defs[name] = &node{}
		}
		for name, body := range table {
			built, err := c.build(body, "$defs/"+name)
			if err != nil {
				return nil, err
			}
			*c.defs[name] = *built
			c.fix(c.defs[name], built)
		}
	}
	root, err := c.build(raw, "#")
	if err != nil {
		return nil, err
	}
	for _, pending := range c.refs {
		target, ok := c.defs[pending.refName]
		if !ok {
			return nil, fmt.Errorf("schemacheck: $ref %q names no definition in $defs", "#/$defs/"+pending.refName)
		}
		pending.ref = target
	}
	return &Schema{root: root}, nil
}

// compiler builds nodes and remembers the $refs to resolve once every definition exists.
type compiler struct {
	defs map[string]*node
	refs []*node
}

// fix keeps the pending $ref list pointing at the copy of a definition's node that is kept.
func (c *compiler) fix(kept, built *node) {
	for i, p := range c.refs {
		if p == built {
			c.refs[i] = kept
		}
	}
}

// build compiles one schema object. where names it in an error.
func (c *compiler) build(v any, where string) (*node, error) {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schemacheck: %s: a schema must be an object", where)
	}
	n := &node{}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		val := raw[k]
		at := where + "/" + k
		switch {
		case isAnnotation(k):
		case k == "$defs":
			if where != "#" {
				return nil, fmt.Errorf("schemacheck: %s: $defs is supported at the root only", at)
			}
		case k == "type":
			names, err := stringList(val)
			if err != nil || len(names) == 0 {
				return nil, fmt.Errorf("schemacheck: %s: type must be a type name or a non-empty array of them", at)
			}
			for _, name := range names {
				if !isJSONType(name) {
					return nil, fmt.Errorf("schemacheck: %s: type %q is not a JSON type", at, name)
				}
			}
			n.types = names
		case k == "required":
			names, ok := val.([]any)
			if !ok {
				return nil, fmt.Errorf("schemacheck: %s: required must be an array of names", at)
			}
			list, err := stringList(names)
			if err != nil {
				return nil, fmt.Errorf("schemacheck: %s: required must be an array of names", at)
			}
			n.required = list
		case k == "properties":
			table, ok := val.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("schemacheck: %s: properties must be an object of schemas", at)
			}
			n.properties = make(map[string]*node, len(table))
			for name, body := range table {
				p, err := c.build(body, at+"/"+name)
				if err != nil {
					return nil, err
				}
				n.properties[name] = p
			}
		case k == "additionalProperties":
			switch b := val.(type) {
			case bool:
				n.forbidden = !b
			default:
				p, err := c.build(val, at)
				if err != nil {
					return nil, err
				}
				n.additional = p
			}
		case k == "enum":
			list, ok := val.([]any)
			if !ok || len(list) == 0 {
				return nil, fmt.Errorf("schemacheck: %s: enum must be a non-empty array", at)
			}
			n.enum, n.hasEnum = list, true
		case k == "const":
			n.constant, n.hasConst = val, true
		case k == "minimum" || k == "maximum":
			f, ok := val.(float64)
			if !ok {
				return nil, fmt.Errorf("schemacheck: %s: %s must be a number", at, k)
			}
			if k == "minimum" {
				n.minimum = &f
			} else {
				n.maximum = &f
			}
		case k == "pattern":
			s, ok := val.(string)
			if !ok {
				return nil, fmt.Errorf("schemacheck: %s: pattern must be a string", at)
			}
			re, err := regexp.Compile(s)
			if err != nil {
				return nil, fmt.Errorf("schemacheck: %s: pattern %q is not a regular expression: %w", at, s, err)
			}
			n.pattern = re
		case k == "items":
			p, err := c.build(val, at)
			if err != nil {
				return nil, err
			}
			n.items = p
		case k == "oneOf":
			list, ok := val.([]any)
			if !ok || len(list) == 0 {
				return nil, fmt.Errorf("schemacheck: %s: oneOf must be a non-empty array of schemas", at)
			}
			for i, body := range list {
				p, err := c.build(body, fmt.Sprintf("%s/%d", at, i))
				if err != nil {
					return nil, err
				}
				n.oneOf = append(n.oneOf, p)
			}
		case k == "$ref":
			s, ok := val.(string)
			name, local := strings.CutPrefix(s, "#/$defs/")
			if !ok || !local || name == "" || strings.Contains(name, "/") {
				return nil, fmt.Errorf("schemacheck: %s: $ref %q is not a reference of the form #/$defs/<name>", at, val)
			}
			n.refName = name
			c.refs = append(c.refs, n)
		default:
			return nil, fmt.Errorf("schemacheck: %s: the keyword %q is not implemented by this checker", at, k)
		}
	}
	return n, nil
}

// stringList reads a string or an array of strings.
func stringList(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		return []string{x}, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, errors.New("not a string")
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, errors.New("not a string or an array of strings")
}

// decodeOne decodes exactly one JSON value from data. An empty document, a malformed one and one
// followed by anything else are errors.
func decodeOne(data []byte, into *any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("the document is empty")
		}
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("the document has data after its first value")
	}
	return nil
}

// Validate checks one JSON document against the schema. The error lists every violation it found,
// each with the path of the value it is about ($.a.b[1]) and the keyword it broke.
func (s *Schema) Validate(doc []byte) error {
	var v any
	if err := decodeOne(doc, &v); err != nil {
		return fmt.Errorf("schemacheck: the document is not one JSON value: %w", err)
	}
	var violations []string
	check(s.root, v, "$", 0, &violations)
	if len(violations) == 0 {
		return nil
	}
	shown := violations
	if len(shown) > maxReported {
		shown = append(shown[:maxReported:maxReported], fmt.Sprintf("... and %d more", len(violations)-maxReported))
	}
	return errors.New("schemacheck: " + strings.Join(shown, "\n"))
}

// check appends the violations of v against n.
func check(n *node, v any, path string, depth int, out *[]string) {
	if depth > maxDepth {
		*out = append(*out, fmt.Sprintf("%s: $ref: the references lead back to themselves", path))
		return
	}
	if n.ref != nil {
		check(n.ref, v, path, depth+1, out)
	}
	if len(n.types) > 0 && !hasType(n.types, v) {
		*out = append(*out, fmt.Sprintf("%s: type: got %s, want %s", path, typeName(v), strings.Join(n.types, " or ")))
	}
	if n.hasEnum && !contains(n.enum, v) {
		*out = append(*out, fmt.Sprintf("%s: enum: %s is not one of %s", path, show(v), show(n.enum)))
	}
	if n.hasConst && !reflect.DeepEqual(n.constant, v) {
		*out = append(*out, fmt.Sprintf("%s: const: got %s, want %s", path, show(v), show(n.constant)))
	}
	switch x := v.(type) {
	case float64:
		if n.minimum != nil && x < *n.minimum {
			*out = append(*out, fmt.Sprintf("%s: minimum: %v is below %v", path, x, *n.minimum))
		}
		if n.maximum != nil && x > *n.maximum {
			*out = append(*out, fmt.Sprintf("%s: maximum: %v is above %v", path, x, *n.maximum))
		}
	case string:
		if n.pattern != nil && !n.pattern.MatchString(x) {
			*out = append(*out, fmt.Sprintf("%s: pattern: %q does not match %q", path, x, n.pattern))
		}
	case []any:
		if n.items != nil {
			for i, item := range x {
				check(n.items, item, fmt.Sprintf("%s[%d]", path, i), depth+1, out)
			}
		}
	case map[string]any:
		checkObject(n, x, path, depth, out)
	}
	if len(n.oneOf) > 0 {
		checkOneOf(n, v, path, depth, out)
	}
}

func checkObject(n *node, obj map[string]any, path string, depth int, out *[]string) {
	for _, name := range n.required {
		if _, ok := obj[name]; !ok {
			*out = append(*out, fmt.Sprintf("%s: required: the property %q is missing", path, name))
		}
	}
	names := make([]string, 0, len(obj))
	for name := range obj {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		child := path + "." + name
		if p, ok := n.properties[name]; ok {
			check(p, obj[name], child, depth+1, out)
			continue
		}
		if n.forbidden {
			*out = append(*out, fmt.Sprintf("%s: additionalProperties: the property %q is not allowed", path, name))
		} else if n.additional != nil {
			check(n.additional, obj[name], child, depth+1, out)
		}
	}
}

// checkOneOf requires that exactly one alternative holds. When none does it reports the
// violations of the alternative that came closest.
func checkOneOf(n *node, v any, path string, depth int, out *[]string) {
	matches := 0
	var closest []string
	for i, alt := range n.oneOf {
		var found []string
		check(alt, v, path, depth+1, &found)
		if len(found) == 0 {
			matches++
			continue
		}
		if i == 0 || len(found) < len(closest) {
			closest = found
		}
	}
	switch {
	case matches == 1:
	case matches == 0:
		*out = append(*out, fmt.Sprintf("%s: oneOf: none of the %d alternatives holds; the closest says:", path, len(n.oneOf)))
		*out = append(*out, closest...)
	default:
		*out = append(*out, fmt.Sprintf("%s: oneOf: %d of the %d alternatives hold, exactly one may", path, matches, len(n.oneOf)))
	}
}

func hasType(types []string, v any) bool {
	for _, t := range types {
		switch t {
		case "integer":
			if f, ok := v.(float64); ok && f == math.Trunc(f) && !math.IsInf(f, 0) {
				return true
			}
		case typeName(v):
			return true
		}
	}
	return false
}

// typeName is the JSON type of a decoded value (a number is "number", even when it is integral).
func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func contains(list []any, v any) bool {
	for _, e := range list {
		if reflect.DeepEqual(e, v) {
			return true
		}
	}
	return false
}

// show prints a value as JSON, for a message.
func show(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}
