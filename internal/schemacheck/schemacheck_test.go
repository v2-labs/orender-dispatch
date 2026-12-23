package schemacheck_test

import (
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/schemacheck"
)

// keywordCase is one document against one small schema. A case with a want is a mutation: the
// checker must reject the document and say why, naming the keyword in the message.
type keywordCase struct {
	name   string
	schema string
	doc    string
	want   string // "" accepts the document; otherwise a word the error must contain
}

func keywordCases() []keywordCase {
	return []keywordCase{
		// type, one name
		{"string accepted", `{"type":"string"}`, `"a"`, ""},
		{"string given a number", `{"type":"string"}`, `1`, "type"},
		{"integer accepted", `{"type":"integer"}`, `3`, ""},
		{"integer written 3.0 is an integer", `{"type":"integer"}`, `3.0`, ""},
		{"integer given a fraction", `{"type":"integer"}`, `3.5`, "type"},
		{"integer given a string", `{"type":"integer"}`, `"3"`, "type"},
		{"number accepts an integer", `{"type":"number"}`, `3`, ""},
		{"number accepts a fraction", `{"type":"number"}`, `0.25`, ""},
		{"number given a boolean", `{"type":"number"}`, `true`, "type"},
		{"boolean accepted", `{"type":"boolean"}`, `false`, ""},
		{"boolean given null", `{"type":"boolean"}`, `null`, "type"},
		{"null accepted", `{"type":"null"}`, `null`, ""},
		{"object accepted", `{"type":"object"}`, `{}`, ""},
		{"object given an array", `{"type":"object"}`, `[]`, "type"},
		{"array accepted", `{"type":"array"}`, `[]`, ""},
		{"array given an object", `{"type":"array"}`, `{}`, "type"},

		// type, an array of names
		{"integer or null accepts an integer", `{"type":["integer","null"]}`, `4`, ""},
		{"integer or null accepts null", `{"type":["integer","null"]}`, `null`, ""},
		{"integer or null rejects a string", `{"type":["integer","null"]}`, `"x"`, "type"},

		// required
		{"required present", `{"type":"object","required":["a","b"]}`, `{"a":1,"b":null}`, ""},
		{"required missing", `{"type":"object","required":["a","b"]}`, `{"a":1}`, "required"},

		// properties and additionalProperties
		{"properties checked", `{"properties":{"a":{"type":"integer"}}}`, `{"a":1}`, ""},
		{"a property of the wrong type", `{"properties":{"a":{"type":"integer"}}}`, `{"a":"1"}`, "type"},
		{"a property that is not declared is open by default", `{"properties":{"a":{}}}`, `{"a":1,"b":2}`, ""},
		{"additionalProperties false accepts the declared", `{"properties":{"a":{}},"additionalProperties":false}`, `{"a":1}`, ""},
		{"additionalProperties false rejects an unknown field", `{"properties":{"a":{}},"additionalProperties":false}`, `{"a":1,"b":2}`, "additionalProperties"},
		{"additionalProperties true accepts any", `{"properties":{"a":{}},"additionalProperties":true}`, `{"a":1,"b":2}`, ""},
		{"additionalProperties as a schema accepts matching values", `{"type":"object","additionalProperties":{"type":"string"}}`, `{"x":"1","y":"2"}`, ""},
		{"additionalProperties as a schema rejects another type", `{"type":"object","additionalProperties":{"type":"string"}}`, `{"x":"1","y":2}`, "type"},
		{"additionalProperties as a schema leaves declared fields to properties", `{"properties":{"a":{"type":"integer"}},"additionalProperties":{"type":"string"}}`, `{"a":1,"b":"x"}`, ""},

		// enum and const
		{"enum member", `{"enum":["a","b",3,null]}`, `"b"`, ""},
		{"enum number member", `{"enum":["a","b",3,null]}`, `3`, ""},
		{"enum null member", `{"enum":["a","b",3,null]}`, `null`, ""},
		{"enum value that is not a member", `{"enum":["a","b",3,null]}`, `"c"`, "enum"},
		{"enum is case sensitive", `{"enum":["a"]}`, `"A"`, "enum"},
		{"enum compares the type too", `{"enum":["3"]}`, `3`, "enum"},
		{"const equal", `{"const":"x"}`, `"x"`, ""},
		{"const different", `{"const":"x"}`, `"y"`, "const"},
		{"const given another type", `{"const":1}`, `"1"`, "const"},

		// minimum and maximum, and only for numbers
		{"at the minimum", `{"minimum":1}`, `1`, ""},
		{"below the minimum", `{"minimum":1}`, `0`, "minimum"},
		{"at the maximum", `{"maximum":1}`, `1`, ""},
		{"above the maximum", `{"maximum":1}`, `1.0001`, "maximum"},
		{"inside a range", `{"type":"number","minimum":0,"maximum":1}`, `0.5`, ""},
		{"below a range", `{"type":"number","minimum":0,"maximum":1}`, `-0.1`, "minimum"},
		{"a minimum says nothing of a string", `{"minimum":5}`, `"abc"`, ""},

		// pattern, which is not anchored unless it says so, and only for strings
		{"a pattern that matches", `{"pattern":"^[0-9]{4}$"}`, `"2026"`, ""},
		{"a pattern that does not match", `{"pattern":"^[0-9]{4}$"}`, `"20x6"`, "pattern"},
		{"a pattern that does not match whole", `{"pattern":"^[0-9]{4}$"}`, `"20261"`, "pattern"},
		{"an unanchored pattern finds its text inside", `{"pattern":"[0-9]"}`, `"ab1c"`, ""},
		{"a pattern says nothing of a number", `{"pattern":"^x$"}`, `7`, ""},

		// items
		{"every item matches", `{"type":"array","items":{"type":"integer"}}`, `[1,2,3]`, ""},
		{"no item at all", `{"type":"array","items":{"type":"integer"}}`, `[]`, ""},
		{"one item does not match", `{"type":"array","items":{"type":"integer"}}`, `[1,"2",3]`, "type"},

		// $ref to $defs
		{"a $ref is followed", `{"$defs":{"n":{"type":"integer","minimum":1}},"properties":{"a":{"$ref":"#/$defs/n"}}}`, `{"a":2}`, ""},
		{"a $ref's rules apply", `{"$defs":{"n":{"type":"integer","minimum":1}},"properties":{"a":{"$ref":"#/$defs/n"}}}`, `{"a":0}`, "minimum"},
		{"a $ref in a definition", `{"$defs":{"n":{"type":"integer"},"m":{"$ref":"#/$defs/n"}},"$ref":"#/$defs/m"}`, `"x"`, "type"},

		// oneOf
		{"oneOf with one match", `{"oneOf":[{"type":"string"},{"type":"integer"}]}`, `1`, ""},
		{"oneOf with no match", `{"oneOf":[{"type":"string"},{"type":"integer"}]}`, `true`, "oneOf"},
		{"oneOf with two matches", `{"oneOf":[{"type":"number"},{"type":"integer"}]}`, `1`, "oneOf"},
		{"oneOf of objects picks the one by a const", `{"oneOf":[{"properties":{"k":{"const":"a"}},"required":["k"]},{"properties":{"k":{"const":"b"}},"required":["k"]}]}`, `{"k":"b"}`, ""},

		// the annotations a schema carries
		{"annotations change nothing", `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"https://example.invalid/x","title":"t","description":"d","type":"string"}`, `"a"`, ""},
	}
}

func TestEachKeywordAcceptsAndRejects(t *testing.T) {
	cases := keywordCases()
	if len(cases) == 0 {
		t.Fatal("no case: the table is empty")
	}
	accepted, rejected := 0, 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := schemacheck.Compile([]byte(tc.schema))
			if err != nil {
				t.Fatalf("Compile(%s): %v", tc.schema, err)
			}
			err = s.Validate([]byte(tc.doc))
			if tc.want == "" {
				if err != nil {
					t.Errorf("%s was rejected: %v", tc.doc, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("%s was accepted by %s, want a rejection naming %q", tc.doc, tc.schema, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the rejection %q does not name %q", err, tc.want)
			}
		})
		if tc.want == "" {
			accepted++
		} else {
			rejected++
		}
	}
	if accepted == 0 || rejected == 0 {
		t.Errorf("the table has %d accepting and %d rejecting cases, want both", accepted, rejected)
	}
}

func TestAnErrorNamesThePathOfTheValue(t *testing.T) {
	s, err := schemacheck.Compile([]byte(`{"properties":{"a":{"properties":{"b":{"type":"array","items":{"type":"integer"}}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Validate([]byte(`{"a":{"b":[1,"x"]}}`))
	if err == nil {
		t.Fatal("a wrong item was accepted")
	}
	if !strings.Contains(err.Error(), "$.a.b[1]") {
		t.Errorf("the error %q does not give the path $.a.b[1]", err)
	}
}

func TestEmptyAndBrokenInputIsRejected(t *testing.T) {
	s, err := schemacheck.Compile([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// Even a schema that accepts everything does not accept nothing.
	for name, doc := range map[string]string{
		"nothing":       ``,
		"only spaces":   " \n\t ",
		"not JSON":      `{"a":`,
		"a bare word":   `yes`,
		"two values":    `{} {}`,
		"trailing text": `{} x`,
	} {
		if err := s.Validate([]byte(doc)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := s.Validate([]byte(`{}`)); err != nil {
		t.Errorf("a plain {} against {} was rejected: %v", err)
	}
	if err := s.Validate([]byte("\n{} \n")); err != nil {
		t.Errorf("white space around a value was rejected: %v", err)
	}
}

func TestTheTableHoldsAMutationCaseForEveryKeyword(t *testing.T) {
	// The mutation cases are what keep the checker honest: each rejecting case of the table must
	// reach an error, so a checker that returns nil for everything fails them. This only counts
	// them, so that the table cannot shrink to nothing.
	var rejecting int
	for _, tc := range keywordCases() {
		if tc.want != "" {
			rejecting++
		}
	}
	if rejecting < 25 {
		t.Errorf("only %d rejecting cases; the keywords need a mutation each", rejecting)
	}
}

func TestCompileRefusesWhatItCannotCheck(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		want   string
	}{
		{"nothing", ``, "schema"},
		{"not JSON", `{"type":`, "schema"},
		{"not an object", `[]`, "schema"},
		{"a keyword it does not implement", `{"allOf":[{"type":"string"}]}`, "allOf"},
		{"another keyword it does not implement", `{"format":"date-time"}`, "format"},
		{"a type that does not exist", `{"type":"text"}`, "type"},
		{"a pattern that is not a regular expression", `{"pattern":"("}`, "pattern"},
		{"a $ref to nowhere", `{"$ref":"#/$defs/missing"}`, "$ref"},
		{"a $ref outside the document", `{"$ref":"https://example.invalid/x.json"}`, "$ref"},
		{"required that is not a list of names", `{"required":"a"}`, "required"},
		{"oneOf that is not a list", `{"oneOf":{"type":"string"}}`, "oneOf"},
		{"a mistyped keyword value in a nested schema", `{"properties":{"a":{"minimum":"x"}}}`, "minimum"},
	}
	if len(tests) == 0 {
		t.Fatal("no case")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := schemacheck.Compile([]byte(tc.schema))
			if err == nil {
				t.Fatalf("Compile(%s) accepted it", tc.schema)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the error %q does not name %q", err, tc.want)
			}
		})
	}
}

// publishedEvent is a valid event of the published schema, used as the base of the mutations
// below.
const publishedEvent = `{"schema":"orender-dispatch.progress","version":"1.0.0","seq":4,"time":"2026-12-17T10:00:03.000Z","run_id":"9f","kind":"task","step":"Render","task_id":"Render/frame=1","frames":[1],"state":"retried","attempt":1,"backoff_ms":2000,"result":{"reason":"exit_255","exit_code":255,"signal":null,"launcher_exit_code":22,"files":[],"started":"2026-12-17T10:00:00.010Z","ended":"2026-12-17T10:00:03.000Z","duration_ms":2990}}`

func TestThePublishedSchemaAcceptsAnEventAndRejectsEachMutation(t *testing.T) {
	s, err := schemacheck.Compile(progress.Schema())
	if err != nil {
		t.Fatalf("Compile(the published schema): %v", err)
	}
	if err := s.Validate([]byte(publishedEvent)); err != nil {
		t.Fatalf("the valid event was rejected: %v", err)
	}
	mutations := []struct {
		name string
		from string
		to   string
	}{
		{"a missing required field", `"seq":4,`, ``},
		{"a missing required field of the result", `"duration_ms":2990`, `"duration_msx":2990`},
		{"a wrong type", `"seq":4`, `"seq":"4"`},
		{"an unknown field", `"seq":4,`, `"seq":4,"extra":1,`},
		{"an unknown field of the result", `"files":[]`, `"files":[],"extra":1`},
		{"a wrong enum value", `"reason":"exit_255"`, `"reason":"exit_256"`},
		{"a wrong constant", `"version":"1.0.0"`, `"version":"2.0.0"`},
		{"a number below its minimum", `"seq":4`, `"seq":0`},
		{"a negative duration", `"backoff_ms":2000`, `"backoff_ms":-1`},
		{"a pattern that does not match", `"time":"2026-12-17T10:00:03.000Z"`, `"time":"2026-12-17 10:00:03"`},
		{"seconds without milliseconds", `"time":"2026-12-17T10:00:03.000Z"`, `"time":"2026-12-17T10:00:03Z"`},
		{"an item of the wrong type", `"frames":[1]`, `"frames":["1"]`},
		{"no branch of oneOf: another kind", `"kind":"task"`, `"kind":"other"`},
		{"no branch of oneOf: a retried task without its backoff", `"backoff_ms":2000,`, ``},
		{"two branches would need a task that is both: the state of another branch", `"state":"retried"`, `"state":"started"`},
	}
	read := 0
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			if !strings.Contains(publishedEvent, m.from) {
				t.Fatalf("the base event does not contain %q: the mutation changes nothing", m.from)
			}
			mutated := strings.Replace(publishedEvent, m.from, m.to, 1)
			if err := s.Validate([]byte(mutated)); err == nil {
				t.Errorf("the mutated event was accepted:\n%s", mutated)
			}
		})
		read++
	}
	if read == 0 {
		t.Fatal("no mutation ran")
	}
}
