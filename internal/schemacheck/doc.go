// Package schemacheck validates JSON against the subset of JSON Schema (draft 2020-12) that this
// tool's published schema uses. Only tests use it: the standard library has no JSON Schema
// validator and a module would break Principle I (research R9, plan P-8).
//
// The keywords it implements, and no others, are:
//
//	type (one name or an array of names: object, array, string, integer, number, boolean, null)
//	required, properties, additionalProperties (false, true or a schema)
//	enum, const, minimum, maximum, pattern (not anchored unless it says so), items
//	$ref (only "#/$defs/<name>"), $defs (at the root only), oneOf
//
// and the annotations $schema, $id, $comment, title and description, which change nothing. A
// schema that uses any other keyword is refused by Compile, so a rule the checker cannot check
// can never be silently ignored. A keyword applies only to the instance types it is about, as in
// the specification: minimum says nothing of a string.
package schemacheck
