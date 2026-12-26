package progress

import (
	"bytes"
	_ "embed" // the schema file is embedded
)

// schema is the published JSON Schema of the progress events. It is a build-time constant: the
// module's second package-level variable (plan A-5), never written at run time and read only
// through Schema.
//
//go:embed schema/progress-events.schema.json
var schema []byte

// Schema returns the JSON Schema (2020-12) of the progress events, the file that
// `orender-dispatch schema progress-events` prints. The embedded copy is canonical
// (contracts/progress-events.md). The caller owns the returned slice.
func Schema() []byte { return bytes.Clone(schema) }
