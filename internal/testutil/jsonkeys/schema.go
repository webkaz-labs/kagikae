package jsonkeys

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// An upstream schema documents the keys kae reads of a payload another program
// writes (docs/VALIDATION.md § Report schema checks). It stays open, and each
// $defs entry names exactly the keys of the decode types that read it. The
// validator stays out of this package (depguard), so a caller passes its own.

// Source is a decode type that reads a $defs entry, at Prefix inside it.
type Source struct {
	prefix string
	typ    reflect.Type
}

// Src is a decode type that reads a whole $defs entry.
func Src[T any]() Source { return Source{typ: reflect.TypeFor[T]()} }

// SrcAt is a decode type that reads the object at key path at, given without a
// trailing dot (such as "workspaceRouting"), inside a $defs entry.
func SrcAt[T any](at string) Source { return Source{prefix: at + ".", typ: reflect.TypeFor[T]()} }

// SchemaMismatches lists how an upstream schema document departs from the
// decode types that read it under the json tag: an object closed by
// additionalProperties or unevaluatedProperties false, a $defs entry without
// sources or sources without an entry, and an entry whose key paths differ from
// the union of its sources' key paths. It does not follow $ref, so a referenced
// entry is compared with its own sources.
func SchemaMismatches(document []byte, defs map[string][]Source) ([]string, error) {
	var doc map[string]any
	if err := json.Unmarshal(document, &doc); err != nil {
		return nil, err
	}
	mismatches := closedObjects(doc, "#")
	entries, _ := doc["$defs"].(map[string]any)
	for name, schema := range entries {
		sources, ok := defs[name]
		if !ok {
			mismatches = append(mismatches, fmt.Sprintf("#/$defs/%s has no decode type", name))
			continue
		}
		var read []string
		for _, source := range sources {
			for _, line := range paths(source.typ, "json", true) {
				path, _, _ := strings.Cut(line, " ")
				read = append(read, source.prefix+strings.TrimSuffix(path, "?"))
			}
		}
		slices.Sort(read)
		read = slices.Compact(read)
		if named := schemaKeyPaths(schema); !slices.Equal(named, read) {
			mismatches = append(mismatches, fmt.Sprintf("#/$defs/%s names %v; its decode types read %v", name, named, read))
		}
	}
	for name := range defs {
		if _, ok := entries[name]; !ok {
			mismatches = append(mismatches, fmt.Sprintf("no #/$defs/%s", name))
		}
	}
	slices.Sort(mismatches)
	return mismatches, nil
}

// closedObjects lists the schema locations under node that refuse unknown
// keys, which an upstream schema must not: upstream adds keys.
func closedObjects(node any, at string) []string {
	var closed []string
	switch node := node.(type) {
	case map[string]any:
		for _, keyword := range []string{"additionalProperties", "unevaluatedProperties"} {
			if node[keyword] == false {
				closed = append(closed, fmt.Sprintf("%s sets %s false; an upstream schema stays open", at, keyword))
			}
		}
		for key, child := range node {
			closed = append(closed, closedObjects(child, at+"/"+key)...)
		}
	case []any:
		for i, child := range node {
			closed = append(closed, closedObjects(child, fmt.Sprintf("%s/%d", at, i))...)
		}
	}
	return closed
}

// schemaKeyPaths lists the key paths schema names in Paths' form, through
// properties, items, additionalProperties and the branches of anyOf, oneOf and
// allOf, without following $ref.
func schemaKeyPaths(schema any) []string {
	var keys []string
	var walk func(node any, prefix string)
	walk = func(node any, prefix string) {
		object, _ := node.(map[string]any)
		properties, _ := object["properties"].(map[string]any)
		for key, child := range properties {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			keys = append(keys, path)
			walk(child, path)
		}
		if items, ok := object["items"]; ok {
			walk(items, prefix+"[]")
		}
		if values, ok := object["additionalProperties"].(map[string]any); ok {
			walk(values, prefix+"{}")
		}
		for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
			branches, _ := object[keyword].([]any)
			for _, branch := range branches {
				walk(branch, prefix)
			}
		}
	}
	walk(schema, "")
	slices.Sort(keys)
	return slices.Compact(keys)
}

// loadDefs reads the schema document at path and names its $defs entries.
func loadDefs(t testing.TB, path string) ([]byte, map[string]json.RawMessage) {
	t.Helper()
	document, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return document, doc.Defs
}

// CheckUpstreamTypes fails t for each of SchemaMismatches' findings on the
// upstream schema at path.
func CheckUpstreamTypes(t testing.TB, path string, defs map[string][]Source) {
	t.Helper()
	document, _ := loadDefs(t, path)
	mismatches, err := SchemaMismatches(document, defs)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for _, mismatch := range mismatches {
		t.Errorf("%s: %s", path, mismatch)
	}
}

// Fixture is a test's fake payloads that must match one $defs entry.
type Fixture struct {
	Def    string
	Values []string
}

// CheckUpstreamValues fails t for each value validate refuses against its
// entry.
func CheckUpstreamValues(t testing.TB, fixtures []Fixture, validate func(def, value string) error) {
	t.Helper()
	for _, set := range fixtures {
		for _, value := range set.Values {
			if err := validate(set.Def, value); err != nil {
				t.Errorf("fixture does not match #/$defs/%s: %v\n%s", set.Def, err, value)
			}
		}
	}
}

// CheckUpstreamFixtures is CheckUpstreamValues that also fails for each $defs
// entry of the schema at path that no value covers. elsewhere maps an entry
// whose fixtures live in another package to the test file, relative to the
// caller's directory, that validates it; that file must name the entry.
func CheckUpstreamFixtures(t testing.TB, path string, fixtures []Fixture, elsewhere map[string]string, validate func(def, value string) error) {
	t.Helper()
	_, defs := loadDefs(t, path)
	uses := map[string]int{}
	for _, set := range fixtures {
		uses[set.Def] += len(set.Values)
	}
	for def, file := range elsewhere {
		data, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(data), `"`+def+`"`) {
			t.Errorf("%s does not validate #/$defs/%s: %v", file, def, err)
			continue
		}
		uses[def]++
	}
	for def := range defs {
		if uses[def] == 0 {
			t.Errorf("%s: no fixture validates #/$defs/%s", path, def)
		}
	}
	CheckUpstreamValues(t, fixtures, validate)
}
