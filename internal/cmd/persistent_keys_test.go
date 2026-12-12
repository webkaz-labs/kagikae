package cmd

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const persistentKeysFile = "testdata/persistent-keys.golden"

// encodedField is one struct field as an encoder writes it: its key, its type and
// whether its tag carries omitempty or omitzero.
type encodedField struct {
	key      string
	typ      reflect.Type
	optional bool
}

// encodedFields lists the keys the encoder named by tag ("json" or "toml") writes
// for a struct, with anonymous untagged structs flattened into their parent.
func encodedFields(t reflect.Type, tag string) []encodedField {
	var fields []encodedField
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
				fields = append(fields, encodedFields(embedded, tag)...)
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
		fields = append(fields, encodedField{key: name, typ: field.Type, optional: optional})
	}
	return fields
}

var (
	timeType          = reflect.TypeFor[time.Time]()
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// encodedKind names how a value of t is written; "custom" marks a type that
// encodes itself, whose keys the walk cannot see.
func encodedKind(t reflect.Type) string {
	switch {
	case t == timeType:
		return "time"
	case t.Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(jsonMarshalerType),
		t.Implements(textMarshalerType):
		return "custom"
	}
	switch t.Kind() {
	case reflect.Pointer:
		return encodedKind(t.Elem())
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

// keyPaths lists every key path the encoder can write for t, one line per key:
// `a.b[].c{}.d kind`, with `?` after a key whose tag carries omitempty or omitzero.
func keyPaths(t reflect.Type, tag string) []string {
	var lines []string
	var walk func(t reflect.Type, prefix string, open map[reflect.Type]bool)
	walk = func(t reflect.Type, prefix string, open map[reflect.Type]bool) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch encodedKind(t) {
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
			for _, field := range encodedFields(t, tag) {
				path := field.key
				if prefix != "" {
					path = prefix + "." + field.key
				}
				marker := ""
				if field.optional {
					marker = "?"
				}
				lines = append(lines, fmt.Sprintf("%s%s %s", path, marker, encodedKind(field.typ)))
				walk(field.typ, path, open)
			}
			delete(open, t)
		}
	}
	walk(t, "", map[reflect.Type]bool{})
	return lines
}

// TestPersistentKeySets pins every key kae writes to a persistent file, so a
// renamed, removed or retyped key shows in review as a golden change
// (docs/DATA-MODEL.md). These files have no JSON Schema; reports do.
func TestPersistentKeySets(t *testing.T) {
	files := []struct {
		name string
		typ  reflect.Type
		tag  string
	}{
		{"state.json", reflect.TypeFor[state.State](), "json"},
		{"usage-cache.json", reflect.TypeFor[usageCache](), "json"},
		{"managed-codex-usage.json", reflect.TypeFor[managedCodexUsageFile](), "json"},
		{"quota history", reflect.TypeFor[quotaHistory](), "json"},
		{"installation receipt", reflect.TypeFor[installation.Receipt](), "json"},
		{"backup metadata", reflect.TypeFor[backup.Meta](), "json"},
		{"preservation record", reflect.TypeFor[preservation.Record](), "json"},
		{"config.toml", reflect.TypeFor[config.Config](), "toml"},
		{"account.toml", reflect.TypeFor[account.Account](), "toml"},
		{"env profile", reflect.TypeFor[envprofile.Profile](), "toml"},
	}
	var golden strings.Builder
	for i, file := range files {
		if i > 0 {
			golden.WriteString("\n")
		}
		fmt.Fprintf(&golden, "# %s (%s, %s)\n", file.name, file.typ, file.tag)
		for _, line := range keyPaths(file.typ, file.tag) {
			golden.WriteString(line + "\n")
		}
	}
	checkContractFixture(t, persistentKeysFile, "KAE_UPDATE_PERSISTENT_KEYS", []byte(golden.String()))
}
