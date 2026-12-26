package jobmodel

import (
	"bytes"
	"encoding/json"
)

// Encode writes a template as indented JSON. Fields a job does not have are left out, and the
// result decodes to an equal Job.
func Encode(job Job) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(job); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
