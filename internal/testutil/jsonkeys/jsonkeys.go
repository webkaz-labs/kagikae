// Package jsonkeys lists the keys an encoder writes for a Go type, for tests
// that pin a persistent file's key set as a golden or compare a type with a
// JSON Schema (docs/VALIDATION.md § Report schema checks). Stdlib only; it reads
// struct tags and never encodes a value.
package jsonkeys

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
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

// reportListPackage holds reportschema.List and Map, which encode as an array
// and an object.
const reportListPackage = "github.com/webkaz-labs/kagikae/internal/reportschema"

var (
	timeType          = reflect.TypeFor[time.Time]()
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// Deref follows pointers to the type a value is encoded as.
func Deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// Kind names how a value of t is written, after following pointers: time,
// custom (the type encodes itself, so its keys are not visible here), array,
// map, object, integer, number, string or bool.
func Kind(t reflect.Type) string {
	t = Deref(t)
	switch {
	case t == timeType:
		return "time"
	case t.Kind() == reflect.Slice && t.PkgPath() == reportListPackage:
		// reportschema.List and Map encode themselves only to write nil as
		// [] or {}.
		return "array"
	case t.Kind() == reflect.Map && t.PkgPath() == reportListPackage:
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
		return "array[" + describe(Deref(t).Elem()) + "]"
	case "map":
		return "map{" + describe(Deref(t).Elem()) + "}"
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
		t = Deref(t)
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

// Golden renders the key paths of each file, one section per file.
func Golden(files []File) string {
	var golden strings.Builder
	for i, file := range files {
		if i > 0 {
			golden.WriteString("\n")
		}
		fmt.Fprintf(&golden, "# %s (%s, %s)\n", file.Name, file.Type, file.Tag)
		for _, line := range Paths(file.Type, file.Tag) {
			golden.WriteString(line + "\n")
		}
	}
	return golden.String()
}
