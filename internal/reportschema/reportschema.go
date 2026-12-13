// Package reportschema holds the closed JSON Schema of kae's --json reports
// (docs/CLI.md § JSON Reports), the one source of truth for their shape.
// `kae schema --json` prints Document; tests validate reports against it. List
// and Map are the report field types that keep an empty value out of null.
package reportschema

import _ "embed"

// Document is kae-1.json, the schema for schema_version 1.
//
//go:embed kae-1.json
var Document []byte
