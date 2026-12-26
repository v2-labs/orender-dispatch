package progress

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// schemaID is the identifier the published schema carries (contracts/progress-events.md). It is an
// identifier, never fetched.
const schemaID = "https://github.com/v2-labs/orender-dispatch/schemas/progress-events/1.0.0"

func TestTheEmbeddedSchemaIsJSONWithItsIdentifier(t *testing.T) {
	data := Schema()
	if len(data) == 0 {
		t.Fatal("Schema() is empty: nothing is embedded")
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("the embedded schema is not JSON: %v", err)
	}
	if got := doc["$id"]; got != schemaID {
		t.Errorf("$id = %v, want %s", got, schemaID)
	}
	if got := doc["$schema"]; got != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("$schema = %v, want the 2020-12 dialect", got)
	}
}

func TestSchemaReturnsACopyThatTheCallerMayChange(t *testing.T) {
	first := Schema()
	if len(first) == 0 {
		t.Fatal("Schema() is empty")
	}
	first[0] = 'X'
	if again := Schema(); len(again) == 0 || again[0] == 'X' {
		t.Error("a caller changed the embedded schema through the slice Schema() returned")
	}
}

func TestTheEmbeddedSchemaIsTheCanonicalFile(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("schema", "progress-events.schema.json"))
	if err != nil || len(file) == 0 {
		t.Fatalf("schema/progress-events.schema.json is missing or empty: %v", err)
	}
	if !bytes.Equal(Schema(), file) {
		t.Error("Schema() differs from schema/progress-events.schema.json")
	}
}

// TestTheEmbeddedSchemaEqualsTheDesignTimeCopy is a guard for spec 001 only: it keeps the contract's
// copy from drifting while the spec is implemented. A later spec that changes the schema changes
// the embedded copy and, with the maintainer's approval of the test edit, this contract copy and
// this guard.
func TestTheEmbeddedSchemaEqualsTheDesignTimeCopy(t *testing.T) {
	path := filepath.Join("..", "..", "specs", "001-job-model-local-runner", "contracts", "progress-events.schema.json")
	contract, err := os.ReadFile(path)
	if err != nil || len(contract) == 0 {
		t.Fatalf("the design-time copy %s is missing or empty: %v", path, err)
	}
	if !bytes.Equal(Schema(), contract) {
		t.Errorf("the embedded schema (%d bytes) differs from the design-time copy (%d bytes)", len(Schema()), len(contract))
	}
}
