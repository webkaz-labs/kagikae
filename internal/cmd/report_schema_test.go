package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// The report schema (internal/reportschema/kae-1.json) owns the shape of every
// report it covers; tests validate a report against its $defs entry and compare
// values through a strict decode into the production type.

const reportSchemaID = "https://github.com/webkaz-labs/kagikae/blob/main/internal/reportschema/kae-1.json"

const schemaValidatorModule = "github.com/santhosh-tekuri/jsonschema"

var reportSchemas = struct {
	sync.Mutex
	compiler *jsonschema.Compiler
	byDef    map[string]*jsonschema.Schema
	doc      map[string]any
}{byDef: map[string]*jsonschema.Schema{}}

// reportSchemaDoc is the schema document as plain JSON values.
func reportSchemaDoc(t testing.TB) map[string]any {
	t.Helper()
	reportSchemas.Lock()
	defer reportSchemas.Unlock()
	if reportSchemas.doc == nil {
		var doc map[string]any
		if err := json.Unmarshal(reportschema.Document, &doc); err != nil {
			t.Fatalf("kae-1.json: %v", err)
		}
		reportSchemas.doc = doc
	}
	return reportSchemas.doc
}

// reportSchema compiles the $defs entry def once per process.
func reportSchema(t testing.TB, def string) *jsonschema.Schema {
	t.Helper()
	reportSchemas.Lock()
	defer reportSchemas.Unlock()
	if s, ok := reportSchemas.byDef[def]; ok {
		return s
	}
	if reportSchemas.compiler == nil {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(reportschema.Document))
		if err != nil {
			t.Fatalf("kae-1.json: %v", err)
		}
		c := jsonschema.NewCompiler()
		c.AssertFormat()
		if err := c.AddResource(reportSchemaID, doc); err != nil {
			t.Fatalf("kae-1.json: %v", err)
		}
		reportSchemas.compiler = c
	}
	s, err := reportSchemas.compiler.Compile(reportSchemaID + "#/$defs/" + def)
	if err != nil {
		t.Fatalf("compile #/$defs/%s: %v", def, err)
	}
	reportSchemas.byDef[def] = s
	return s
}

// validateReport fails unless raw is one JSON value that #/$defs/def accepts.
func validateReport(t testing.TB, raw, def string) {
	t.Helper()
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("report is not one JSON value: %v\n%s", err, raw)
	}
	if err := reportSchema(t, def).Validate(value); err != nil {
		t.Fatalf("report does not match #/$defs/%s: %v\n%s", def, err, raw)
	}
}

// validateReportLines validates every non-empty line of an NDJSON stream and
// returns the lines.
func validateReportLines(t testing.TB, raw, def string) []string {
	t.Helper()
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(raw))
	scanner.Buffer(nil, 1<<24)
	for scanner.Scan() {
		if line := scanner.Text(); strings.TrimSpace(line) != "" {
			validateReport(t, line, def)
			lines = append(lines, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// decodeReport validates raw against def, then decodes it strictly into T, so a
// test compares typed values and an unknown key fails.
func decodeReport[T any](t testing.TB, raw, def string) T {
	t.Helper()
	validateReport(t, raw, def)
	var value T
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode %T: %v\n%s", value, err, raw)
	}
	return value
}

// schemaNode resolves a JSON pointer inside the schema document.
func schemaNode(t testing.TB, pointer string) map[string]any {
	t.Helper()
	var node any = reportSchemaDoc(t)
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "#/"), "/") {
		object, ok := node.(map[string]any)
		if !ok {
			t.Fatalf("%s: %q is not inside an object", pointer, part)
		}
		node, ok = object[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]
		if !ok {
			t.Fatalf("%s: no %q", pointer, part)
		}
	}
	object, ok := node.(map[string]any)
	if !ok {
		t.Fatalf("%s is not a schema object", pointer)
	}
	return object
}

// deref follows $ref and a nullable anyOf to the schema that describes a value,
// and merges an allOf composite into one object: the properties and required
// keys of every branch.
func deref(t testing.TB, node map[string]any) map[string]any {
	t.Helper()
	for {
		if ref, ok := node["$ref"].(string); ok {
			node = schemaNode(t, ref)
			continue
		}
		if allOf, ok := node["allOf"].([]any); ok {
			props, required := map[string]any{}, []any{}
			for _, branch := range allOf {
				part := deref(t, branch.(map[string]any))
				partProps, _ := part["properties"].(map[string]any)
				for key, value := range partProps {
					props[key] = value
				}
				partRequired, _ := part["required"].([]any)
				required = append(required, partRequired...)
			}
			return map[string]any{"type": "object", "properties": props, "required": required}
		}
		if anyOf, ok := node["anyOf"].([]any); ok {
			var kept []map[string]any
			for _, branch := range anyOf {
				if b := branch.(map[string]any); b["type"] != "null" {
					kept = append(kept, b)
				}
			}
			if len(kept) == 1 {
				node = kept[0]
				continue
			}
		}
		return node
	}
}

// TestReportSchemaIsClosed holds the decision that every struct object in the
// schema is closed and every map constrains its values (docs/CLI.md § kae schema
// Semantics): properties with additionalProperties false; an allOf composite
// with unevaluatedProperties false, whose open parts (properties alone, like an
// embedded Go struct) appear only as its branches; or a map whose values have a
// schema. required names only declared properties.
func TestReportSchemaIsClosed(t *testing.T) {
	defs := reportSchemaDoc(t)["$defs"].(map[string]any)
	// Where each def is referenced: as an allOf branch or anywhere else.
	branchRefs, otherRefs := map[string]bool{}, map[string]bool{}
	var refs func(node any, branch bool)
	refs = func(node any, branch bool) {
		switch value := node.(type) {
		case []any:
			for _, item := range value {
				refs(item, branch)
			}
		case map[string]any:
			if ref, ok := value["$ref"].(string); ok {
				if branch {
					branchRefs[ref] = true
				} else {
					otherRefs[ref] = true
				}
			}
			for key, child := range value {
				refs(child, key == "allOf")
			}
		}
	}
	refs(reportSchemaDoc(t), false)
	var walk func(path string, node any)
	walk = func(path string, node any) {
		switch value := node.(type) {
		case []any:
			for i, item := range value {
				walk(path+"/"+strconv.Itoa(i), item)
			}
		case map[string]any:
			if value["type"] == "object" {
				additional, ok := value["additionalProperties"]
				_, properties := value["properties"]
				_, composite := value["allOf"]
				switch {
				case composite:
					if value["unevaluatedProperties"] != false || ok || properties {
						t.Errorf("%s: an allOf composite must set unevaluatedProperties false and declare its keys only in its branches", path)
					}
				case !ok && properties:
					if _, def := defs[strings.TrimPrefix(path, "#/$defs/")]; !def || otherRefs[path] || !branchRefs[path] {
						t.Errorf("%s: an open object must be a $defs entry used only as an allOf branch", path)
					}
				case !ok:
					t.Errorf("%s: an object without additionalProperties", path)
				case properties && additional != false:
					t.Errorf("%s: an object with properties must set additionalProperties to false", path)
				}
				props, _ := value["properties"].(map[string]any)
				for _, name := range asStrings(value["required"]) {
					if _, ok := props[name]; !ok {
						t.Errorf("%s: required %q is not a property", path, name)
					}
				}
			}
			for _, key := range sortedKeys(value) {
				walk(path+"/"+key, value[key])
			}
		}
	}
	walk("#", reportSchemaDoc(t))
	for _, def := range sortedKeys(reportSchemaDoc(t)["$defs"].(map[string]any)) {
		reportSchema(t, def)
	}
}

func asStrings(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.(string))
	}
	return out
}

// reportSchemaTypes maps each report the schema covers to the Go type that
// encodes it. TestReportSchemaMatchesGoTypes walks both.
var reportSchemaTypes = []struct {
	def string
	typ reflect.Type
}{
	{"error_report", reflect.TypeFor[errorReport]()},
	{"quota_claude_report", reflect.TypeFor[officialClaudeQuotaReport]()},
	{"quota_codex_report", reflect.TypeFor[officialCodexQuotaReport]()},
	{"quota_history_report", reflect.TypeFor[quotaHistory]()},
	{"quota_history_clear_report", reflect.TypeFor[quotaClearReport]()},
	{"quota_account_history_report", reflect.TypeFor[quotaAccountHistory]()},
	{"quota_list_report", reflect.TypeFor[quotaAccountList]()},
	{"quota_pick_report", reflect.TypeFor[quotaAccountPick]()},
	{"quota_watch_snapshot", reflect.TypeFor[quotaSnapshot]()},
	{"ls_report", reflect.TypeFor[bareLsReport]()},
	{"ls_account_report", reflect.TypeFor[lsReport]()},
	{"ls_tool_report", reflect.TypeFor[toolLsReport]()},
	{"ls_tool_places_report", reflect.TypeFor[toolPlacesReport]()},
	{"ls_group_report", reflect.TypeFor[groupLsReport]()},
	{"ls_pins_report", reflect.TypeFor[pinsReport]()},
	{"ls_place_report", reflect.TypeFor[placeReport]()},
}

// schemaAccepts names the JSON types a schema node admits: its type, or the
// type of its const or enum values, across the branches of an anyOf.
func schemaAccepts(t testing.TB, node map[string]any) map[string]bool {
	t.Helper()
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			break
		}
		node = schemaNode(t, ref)
	}
	accepts := map[string]bool{}
	if anyOf, ok := node["anyOf"].([]any); ok {
		for _, branch := range anyOf {
			for kind := range schemaAccepts(t, branch.(map[string]any)) {
				accepts[kind] = true
			}
		}
		return accepts
	}
	if _, ok := node["allOf"]; ok {
		accepts["object"] = true
		return accepts
	}
	if kind, ok := node["type"].(string); ok {
		accepts[kind] = true
	}
	values := asAny(node["enum"])
	if constant, ok := node["const"]; ok {
		values = append(values, constant)
	}
	for _, value := range values {
		switch value.(type) {
		case string:
			accepts["string"] = true
		case bool:
			accepts["boolean"] = true
		case float64:
			accepts["integer"] = true
		}
	}
	return accepts
}

func asAny(value any) []any {
	items, _ := value.([]any)
	return items
}

// leafSchemaType is the schema type a Go leaf kind (jsonkeys.Kind) encodes as.
var leafSchemaType = map[string]string{
	"time": "string", "integer": "integer", "number": "number", "string": "string", "bool": "boolean",
}

// TestReportSchemaMatchesGoTypes compares, object by object, each covered
// report's Go type with its schema: the same keys; required exactly where the
// encoder always writes the key (measured by encoding a zero value); the JSON
// type of every leaf (a time is a date-time string); and null admitted wherever
// the encoder writes a nil slice, map or pointer as null. It sees keys no test
// happens to emit; validation sees values.
func TestReportSchemaMatchesGoTypes(t *testing.T) {
	// Every command's report (a def described by its kae command line) has a
	// row, so none goes unchecked.
	covered := map[string]bool{}
	for _, report := range reportSchemaTypes {
		covered[report.def] = true
	}
	for name, def := range reportSchemaDoc(t)["$defs"].(map[string]any) {
		if description, _ := def.(map[string]any)["description"].(string); strings.HasPrefix(description, "kae ") && !covered[name] {
			t.Errorf("#/$defs/%s describes %q but has no reportSchemaTypes row", name, description)
		}
	}
	checkedNonNil := map[string]bool{}
	type visit struct {
		typ  reflect.Type
		node string
	}
	seen := map[visit]bool{}
	var check func(path string, typ reflect.Type, node map[string]any)
	check = func(path string, typ reflect.Type, node map[string]any) {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		raw := node
		node = deref(t, node)
		switch kind := jsonkeys.Kind(typ); kind {
		case "time", "integer", "number", "string", "bool":
			accepts := schemaAccepts(t, raw)
			want := leafSchemaType[kind]
			if want == "integer" && accepts["number"] && !accepts["integer"] {
				t.Errorf("%s: Go %s is an integer; the schema admits any number", path, typ)
			}
			others := len(accepts) - 1 // types besides want, null aside
			if accepts["null"] {
				others--
			}
			if !accepts[want] || others > 0 {
				t.Errorf("%s: Go %s encodes as %s; the schema admits %v", path, typ, want, sortedKeys(accepts))
			}
			if kind == "time" && node["format"] != "date-time" {
				t.Errorf("%s: Go %s is a time; the schema has no date-time format", path, typ)
			}
		case "array":
			items, ok := node["items"].(map[string]any)
			if node["type"] != "array" || !ok {
				t.Errorf("%s: Go %s is an array; the schema is not", path, typ)
				return
			}
			check(path+"[]", typ.Elem(), items)
		case "map":
			values, ok := node["additionalProperties"].(map[string]any)
			if node["type"] != "object" || !ok {
				t.Errorf("%s: Go %s is a map; the schema is not", path, typ)
				return
			}
			check(path+"{}", typ.Elem(), values)
		case "object":
			key := visit{typ, path}
			if seen[key] {
				return
			}
			seen[key] = true
			props, _ := node["properties"].(map[string]any)
			var goKeys []string
			for _, field := range jsonkeys.Fields(typ, "json") {
				goKeys = append(goKeys, field.Key)
				if sub, ok := props[field.Key].(map[string]any); ok {
					check(path+"."+field.Key, field.Type, sub)
				}
			}
			slices.Sort(goKeys)
			if schemaKeys := sortedKeys(props); !slices.Equal(goKeys, schemaKeys) {
				t.Errorf("%s (%s): Go keys %v, schema keys %v", path, typ, goKeys, schemaKeys)
			}
			zero, err := json.Marshal(reflect.Zero(typ).Interface())
			if err != nil {
				t.Fatal(err)
			}
			var always map[string]json.RawMessage
			if err := json.Unmarshal(zero, &always); err != nil {
				t.Fatal(err)
			}
			required := asStrings(node["required"])
			slices.Sort(required)
			required = slices.Compact(required)
			if alwaysKeys := sortedKeys(always); !slices.Equal(alwaysKeys, required) {
				t.Errorf("%s (%s): always written %v, schema required %v", path, typ, alwaysKeys, required)
			}
			// A key the encoder always writes, null when its slice, map or
			// pointer is nil, needs a schema that admits null unless the
			// producer scan proves no producer leaves it nil.
			for _, field := range jsonkeys.Fields(typ, "json") {
				sub, _ := props[field.Key].(map[string]any)
				if string(always[field.Key]) != "null" || sub == nil || schemaAccepts(t, sub)["null"] {
					continue
				}
				owner := field.Owner.PkgPath()[strings.LastIndex(field.Owner.PkgPath(), "/")+1:] + "." + field.Owner.Name() + "." + field.Name
				ok, why := producers(t).fieldNonNil(owner)
				switch {
				case ok && unprovenNonNil[owner]:
					t.Errorf("%s: the scan now proves it non-nil; remove it from unprovenNonNil", owner)
				case !ok && !unprovenNonNil[owner]:
					t.Errorf("%s.%s (%s): the schema refuses null, but %s can be nil: %s", path, field.Key, typ, owner, why)
				}
				checkedNonNil[owner] = true
			}
		}
	}
	for _, report := range reportSchemaTypes {
		check(report.def, report.typ, schemaNode(t, "#/$defs/"+report.def))
	}
	for owner := range unprovenNonNil {
		if !checkedNonNil[owner] {
			t.Errorf("%s: unprovenNonNil names a field no covered report writes as non-null", owner)
		}
	}
}

// unprovenNonNil are the always-written slice, map and pointer fields whose
// schema refuses null that the producer scan cannot prove non-nil: it is
// flow-insensitive, so a nil returned beside an error, or a literal whose field
// a later statement sets, counts as a nil write. Validating each report's empty
// form in its own tests is the evidence for these; docs/ROADMAP.md
// § JSON report schema tracks proving them. A new field the scan cannot prove
// fails until it is reviewed here.
var unprovenNonNil = map[string]bool{
	"cmd.bareLsReport.Accounts": true, "cmd.boundDir.Accounts": true, "cmd.groupLsReport.Places": true,
	"cmd.lsReport.Accounts": true, "cmd.lsReport.GlobalIsolated": true, "cmd.lsReport.GlobalSelection": true,
	"cmd.officialCodexQuotaReport.Windows": true, "cmd.profileStatus.Accounts": true, "cmd.quotaAccount.Forecasts": true,
	"cmd.quotaAccountList.Accounts": true, "cmd.quotaHistory.Samples": true, "cmd.quotaPeriodRecord.Segments": true,
	"cmd.quotaPeriodSegment.Points": true, "cmd.quotaSnapshot.Accounts": true, "cmd.toolLsReport.Accounts": true,
	"cmd.toolLsReport.Places": true, "cmd.toolPlacesReport.Places": true, "cmd.usageJSON.Windows": true,
}

// TestReportSchemaEnumsMatchConstants holds each schema enum equal to the
// internal/constants tokens a report writes there: constants own the tokens, the
// schema owns where they appear.
var schemaExampleMarker = regexp.MustCompile(`^<!-- schema: (#/\$defs/[a-z0-9_]+) -->$`)

// TestCLIJSONExamplesMatchSchema validates each docs/CLI.md ```json example that
// a `<!-- schema: #/$defs/X -->` line annotates. An example that is one
// `"key": value` member validates its value.
func TestCLIJSONExamplesMatchSchema(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	found := 0
	ordinals := map[string]int{} // examples per def, for stable subtest names
	for i := 0; i < len(lines); i++ {
		match := schemaExampleMarker.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if match == nil {
			continue
		}
		if i+1 >= len(lines) || lines[i+1] != "```json" {
			t.Errorf("CLI.md:%d: the schema marker is not followed by a ```json block", i+1)
			continue
		}
		end := slices.Index(lines[i+2:], "```")
		if end < 0 {
			t.Fatalf("CLI.md:%d: unterminated example", i+2)
		}
		example := strings.Join(lines[i+2:i+2+end], "\n")
		if strings.HasPrefix(strings.TrimSpace(example), `"`) {
			var member map[string]json.RawMessage
			if err := json.Unmarshal([]byte("{"+example+"}"), &member); err != nil || len(member) != 1 {
				t.Errorf("CLI.md:%d: a member example must be one \"key\": value: %v", i+3, err)
				continue
			}
			for _, value := range member {
				example = string(value)
			}
		}
		def := strings.TrimPrefix(match[1], "#/$defs/")
		ordinals[def]++
		line := i + 1
		t.Run(def+"#"+strconv.Itoa(ordinals[def]), func(t *testing.T) {
			t.Logf("docs/CLI.md:%d", line)
			validateReport(t, example, def)
		})
		found++
	}
	if found == 0 {
		t.Fatal("no annotated example in docs/CLI.md; the marker or the file moved")
	}
}

// TestSchemaValidatorStaysInTests holds the dependency decision: only _test.go
// files import the schema validator, so it never enters the kae binary.

// TestSchemaCommandPrintsTheSchema covers `kae schema --json`: the embedded
// document, byte for byte, and a usage error without --json.
func TestSchemaCommandPrintsTheSchema(t *testing.T) {
	for _, args := range [][]string{{"--json"}, {"--format", "json"}} {
		code, out := captureStdout(t, func() int { return CmdSchema(args) })
		if code != constants.ExitOK || out != string(reportschema.Document) {
			t.Fatalf("kae schema %v = %d, %d bytes; want the %d-byte document", args, code, len(out), len(reportschema.Document))
		}
	}
	for _, args := range [][]string{nil, {"extra", "--json"}} {
		code, out := captureStdout(t, func() int { return CmdSchema(args) })
		if code != constants.ExitUsage || out != "" {
			t.Fatalf("kae schema %v = %d, %q; want a usage error", args, code, out)
		}
	}
}
