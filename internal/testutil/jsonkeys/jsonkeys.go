// Package jsonkeys lists the keys an encoder writes for a Go type, for tests
// that pin a persistent file's key set as a golden or compare a type with a
// JSON Schema (docs/VALIDATION.md § Report schema checks). It reads struct tags
// and never encodes a value.
package jsonkeys

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// Field is one struct field as an encoder writes it.
type Field struct {
	Key  string
	Type reflect.Type
	// Optional is true when the tag carries omitempty or omitzero.
	Optional bool
	// Owner and Name are the struct and the Go field that declare the key; an
	// embedded struct's key names the embedded struct.
	Owner reflect.Type
	Name  string
}

// Fields lists the keys the encoder named by tag ("json" or "toml") writes for a
// struct, with anonymous untagged structs flattened into their parent.
func Fields(t reflect.Type, tag string) []Field {
	var fields []Field
	for i := range t.NumField() {
		field := t.Field(i)
		value := field.Tag.Get(tag)
		if value == "-" {
			continue
		}
		name, options, _ := strings.Cut(value, ",")
		// A map with encoding/json/v2's embed option holds the unknown members;
		// it names no key of its own.
		if slices.Contains(strings.Split(options, ","), "embed") && deref(field.Type).Kind() == reflect.Map {
			continue
		}
		if field.Anonymous && name == "" {
			embedded := field.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				fields = append(fields, Fields(embedded, tag)...)
				continue
			}
		}
		if !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		optional := strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero")
		fields = append(fields, Field{Key: name, Type: field.Type, Optional: optional, Owner: t, Name: field.Name})
	}
	return fields
}

var (
	// reportschema.List and Map encode themselves only to write nil as [] or
	// {}; any instance shares their package path and generic name.
	reportList        = reflect.TypeFor[reportschema.List[struct{}]]()
	reportMap         = reflect.TypeFor[reportschema.Map[string, struct{}]]()
	timeType          = reflect.TypeFor[time.Time]()
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// sameGeneric reports whether t instantiates the generic type of instance.
func sameGeneric(t, instance reflect.Type) bool {
	generic := func(t reflect.Type) string { name, _, _ := strings.Cut(t.Name(), "["); return name }
	return t.Kind() == instance.Kind() && t.PkgPath() == instance.PkgPath() && generic(t) == generic(instance)
}

// deref follows pointers to the type a value is encoded as.
func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// Kind names how a value of t is written, after following pointers: time,
// custom (the type encodes itself, so its keys are not visible here), array,
// map, object, integer, number, string or bool.
func Kind(t reflect.Type) string {
	t = deref(t)
	switch {
	case t == timeType:
		return "time"
	case sameGeneric(t, reportList):
		return "array"
	case sameGeneric(t, reportMap):
		return "map"
	case t.Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(jsonMarshalerType),
		t.Implements(textMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType):
		return "custom"
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Map:
		return "map"
	case reflect.Struct:
		return "object"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	}
	return t.Kind().String()
}

// describe is Kind with a container's element kind: map{string},
// array[array[integer]]. An object element is described by its own paths.
func describe(t reflect.Type) string {
	switch kind := Kind(t); kind {
	case "array":
		return "array[" + describe(deref(t).Elem()) + "]"
	case "map":
		return "map{" + describe(deref(t).Elem()) + "}"
	default:
		return kind
	}
}

// Paths lists every key path the encoder named by tag can write for t, one line
// per key: `a.b[].c{}.d kind`, with `?` after a key whose tag carries omitempty
// or omitzero and a container's element kinds in the kind.
func Paths(t reflect.Type, tag string) []string {
	var lines []string
	var walk func(t reflect.Type, prefix string, open map[reflect.Type]bool)
	walk = func(t reflect.Type, prefix string, open map[reflect.Type]bool) {
		t = deref(t)
		switch Kind(t) {
		case "array":
			walk(t.Elem(), prefix+"[]", open)
		case "map":
			walk(t.Elem(), prefix+"{}", open)
		case "object":
			if open[t] {
				lines = append(lines, fmt.Sprintf("%s recursive %s", prefix, t))
				return
			}
			open[t] = true
			for _, field := range Fields(t, tag) {
				path := field.Key
				if prefix != "" {
					path = prefix + "." + field.Key
				}
				marker := ""
				if field.Optional {
					marker = "?"
				}
				lines = append(lines, fmt.Sprintf("%s%s %s", path, marker, describe(field.Type)))
				walk(field.Type, path, open)
			}
			delete(open, t)
		}
	}
	walk(t, "", map[reflect.Type]bool{})
	return lines
}

// File is one persistent file and the Go type its contents encode.
type File struct {
	Name string
	Type reflect.Type
	Tag  string
}

// UpdateEnv set to 1 rewrites a key-set golden from the types.
const UpdateEnv = "KAE_UPDATE_PERSISTENT_KEYS"

// Golden renders the key paths of each file, one section per file.
func Golden(files []File) []byte {
	var golden bytes.Buffer
	for i, file := range files {
		if i > 0 {
			golden.WriteString("\n")
		}
		fmt.Fprintf(&golden, "# %s (%s, %s)\n", file.Name, file.Type, file.Tag)
		for _, line := range Paths(file.Type, file.Tag) {
			golden.WriteString(line + "\n")
		}
	}
	return golden.Bytes()
}

// Source is a decode type that reads the keys at Prefix (empty, or a key path
// ending in ".") of a JSON Schema entry.
type Source struct {
	Prefix string
	Type   reflect.Type
}

// SchemaMismatches compares each $defs entry of a JSON Schema document with
// the decode types that read it, for a schema documenting what kae reads of an
// upstream payload: the entry's key paths must equal the union of its sources'
// key paths under tag. It does not follow $ref, so a referenced entry is
// compared with its own sources, and every entry must have sources.
func SchemaMismatches(document []byte, tag string, defs map[string][]Source) ([]string, error) {
	var doc struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		return nil, err
	}
	var mismatches []string
	for name, schema := range doc.Defs {
		sources, ok := defs[name]
		if !ok {
			mismatches = append(mismatches, fmt.Sprintf("#/$defs/%s has no decode type", name))
			continue
		}
		var read []string
		for _, source := range sources {
			for _, line := range Paths(source.Type, tag) {
				path, _, _ := strings.Cut(line, " ")
				read = append(read, source.Prefix+strings.TrimSuffix(path, "?"))
			}
		}
		slices.Sort(read)
		read = slices.Compact(read)
		if named := schemaKeyPaths(schema); !slices.Equal(named, read) {
			mismatches = append(mismatches, fmt.Sprintf("#/$defs/%s names %v; its decode types read %v", name, named, read))
		}
	}
	for name := range defs {
		if _, ok := doc.Defs[name]; !ok {
			mismatches = append(mismatches, fmt.Sprintf("no #/$defs/%s", name))
		}
	}
	slices.Sort(mismatches)
	return mismatches, nil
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
