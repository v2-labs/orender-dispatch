package jobmodel

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// ValueKind says which member of a Value is set.
type ValueKind int

// The kinds of Value.
const (
	KindInt ValueKind = iota + 1
	KindFloat
	KindString
)

// Value is a tagged union of an integer, a float and a string: a parameter default, an allowed
// value or a bound. The zero Value has no kind and cannot be written.
type Value struct {
	Kind   ValueKind
	Int    int64
	Float  float64
	String string
}

// IntValue returns an integer Value.
func IntValue(n int64) Value { return Value{Kind: KindInt, Int: n} }

// FloatValue returns a float Value.
func FloatValue(f float64) Value { return Value{Kind: KindFloat, Float: f} }

// StringValue returns a string Value.
func StringValue(s string) Value { return Value{Kind: KindString, String: s} }

// UnmarshalJSON reads a JSON number or string. A number with no fraction or exponent is an
// integer, any other number a float.
func (v *Value) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return errors.New("must be a number or a string")
	}
	switch c := data[0]; {
	case c == '"':
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*v = StringValue(s)
	case c == '-' || (c >= '0' && c <= '9'):
		if n, err := strconv.ParseInt(string(data), 10, 64); err == nil {
			*v = IntValue(n)
			return nil
		}
		f, err := strconv.ParseFloat(string(data), 64)
		if err != nil {
			return errors.New("must be a number or a string")
		}
		*v = FloatValue(f)
	default:
		return errors.New("must be a number or a string")
	}
	return nil
}

// MarshalJSON writes the Value as the JSON number or string it was read from.
func (v Value) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case KindInt:
		return []byte(strconv.FormatInt(v.Int, 10)), nil
	case KindFloat:
		return json.Marshal(v.Float)
	case KindString:
		return json.Marshal(v.String)
	}
	return nil, errors.New("jobmodel: a Value with no kind cannot be written")
}

// asType converts v to the kind a parameter of type t holds, when it can be done without loss:
// an integer string to an integer for INT, an integer or a numeric string to a float for FLOAT.
// Anything else is returned as it is, for Validate to report.
func (v Value) asType(t ParameterType) Value {
	switch t {
	case ParameterInt:
		if v.Kind == KindString {
			if n, err := strconv.ParseInt(v.String, 10, 64); err == nil {
				return IntValue(n)
			}
		}
	case ParameterFloat:
		switch v.Kind {
		case KindInt:
			return FloatValue(float64(v.Int))
		case KindString:
			if f, err := strconv.ParseFloat(v.String, 64); err == nil {
				return FloatValue(f)
			}
		}
	}
	return v
}
