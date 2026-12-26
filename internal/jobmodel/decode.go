package jobmodel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// DecodeError is a template that cannot be read: not JSON, an unknown field, a value of the
// wrong JSON type, or another specification version. Path is the JSON path of the offending
// value, such as steps[2].script.actions.onRun.shell, and empty for the document as a whole.
type DecodeError struct {
	Path    string
	Message string
}

// Error describes the failure with its path.
func (e *DecodeError) Error() string {
	if e.Path == "" {
		return "template: " + e.Message
	}
	return e.Path + ": " + e.Message
}

// Decode reads a template strictly: a field this package does not know is an error that names
// its path. The top-level "$schema" key is accepted and dropped. A parameter's values are
// converted to the type of the parameter when that loses nothing; any other mismatch is left
// for Validate.
func Decode(data []byte) (Job, error) {
	var job Job
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return job, &DecodeError{Message: describeJSONError(err, "a JSON object")}
	}
	if object == nil {
		return job, &DecodeError{Message: "the template must be a JSON object"}
	}
	delete(object, "$schema")
	rest, err := json.Marshal(object)
	if err != nil {
		return job, &DecodeError{Message: err.Error()}
	}
	if err := decodeValue(rest, reflect.ValueOf(&job).Elem(), ""); err != nil {
		return Job{}, err
	}
	if job.SpecificationVersion != SpecificationVersion {
		return Job{}, &DecodeError{
			Path:    "specificationVersion",
			Message: fmt.Sprintf("must be %q, found %q", SpecificationVersion, job.SpecificationVersion),
		}
	}
	normalise(&job)
	return job, nil
}

// normalise converts each parameter's values to the parameter's type where that loses nothing.
func normalise(job *Job) {
	for i := range job.Parameters {
		p := &job.Parameters[i]
		for _, v := range []*Value{p.Default, p.MinValue, p.MaxValue} {
			if v != nil {
				*v = v.asType(p.Type)
			}
		}
		for j := range p.AllowedValues {
			p.AllowedValues[j] = p.AllowedValues[j].asType(p.Type)
		}
	}
}

// decodeValue stores the JSON in raw into v, refusing what the model does not define.
func decodeValue(raw json.RawMessage, v reflect.Value, path string) error {
	t := v.Type()
	isNull := bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	switch {
	case t == reflect.TypeFor[json.RawMessage]():
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return &DecodeError{Path: path, Message: err.Error()}
		}
		v.SetBytes(compact.Bytes())
		return nil
	case t.Kind() == reflect.Pointer:
		if isNull {
			return nil
		}
		v.Set(reflect.New(t.Elem()))
		return decodeValue(raw, v.Elem(), path)
	case reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()):
		if isNull {
			return &DecodeError{Path: path, Message: "must not be null"}
		}
		if err := v.Addr().Interface().(json.Unmarshaler).UnmarshalJSON(raw); err != nil {
			return &DecodeError{Path: path, Message: err.Error()}
		}
		return nil
	case t.Kind() == reflect.Slice:
		if isNull {
			return nil
		}
		return decodeSlice(raw, v, path)
	case t.Kind() == reflect.Map:
		if isNull {
			return nil
		}
		return decodeScalar(raw, v, path)
	case isNull:
		return &DecodeError{Path: path, Message: "must not be null"}
	case t.Kind() == reflect.Struct:
		return decodeStruct(raw, v, path)
	default:
		return decodeScalar(raw, v, path)
	}
}

func decodeStruct(raw json.RawMessage, v reflect.Value, path string) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return &DecodeError{Path: path, Message: describeJSONError(err, "a JSON object")}
	}
	fields := jsonFields(v.Type())
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		index, known := fields[key]
		if !known {
			return &DecodeError{Path: joinPath(path, key), Message: "unknown field"}
		}
		if err := decodeValue(object[key], v.Field(index), joinPath(path, key)); err != nil {
			return err
		}
	}
	return nil
}

func decodeSlice(raw json.RawMessage, v reflect.Value, path string) error {
	var elements []json.RawMessage
	if err := json.Unmarshal(raw, &elements); err != nil {
		return &DecodeError{Path: path, Message: describeJSONError(err, "a JSON array")}
	}
	slice := reflect.MakeSlice(v.Type(), len(elements), len(elements))
	for i, element := range elements {
		if err := decodeValue(element, slice.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
			return err
		}
	}
	v.Set(slice)
	return nil
}

// decodeScalar reads a string, a number, a boolean or a map of strings with encoding/json.
func decodeScalar(raw json.RawMessage, v reflect.Value, path string) error {
	target := reflect.New(v.Type())
	if err := json.Unmarshal(raw, target.Interface()); err != nil {
		return &DecodeError{Path: path, Message: describeJSONError(err, kindName(v.Type()))}
	}
	v.Set(target.Elem())
	return nil
}

// jsonFields maps each JSON key of a struct type to its field index.
func jsonFields(t reflect.Type) map[string]int {
	fields := make(map[string]int, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = t.Field(i).Name
		}
		fields[name] = i
	}
	return fields
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Int, reflect.Int64:
		return "an integer"
	case reflect.Float64:
		return "a number"
	case reflect.Map:
		return "an object of strings"
	}
	return t.String()
}

// describeJSONError turns an encoding/json error into a message that says what was expected.
func describeJSONError(err error, want string) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return fmt.Sprintf("must be %s, found a JSON %s", want, typeErr.Value)
	}
	return err.Error()
}
