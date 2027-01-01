package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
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
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// The report schema (internal/reportschema/kae-1.json) owns the shape of every
// JSON report; tests validate a report against its $defs entry and compare
// values through a strict decode into the production type.

const reportSchemaID = "https://github.com/webkaz-labs/kagikae/blob/main/internal/reportschema/kae-1.json"

var reportSchemas = struct {
	sync.Mutex
	compiler *jsonschema.Compiler
	byDef    map[string]*jsonschema.Schema
}{byDef: map[string]*jsonschema.Schema{}}

// reportSchemaDefs names the document's $defs entries, sorted. The compiled
// schema does not list them, so this reads the raw document.
func reportSchemaDefs(t testing.TB) []string {
	t.Helper()
	var doc struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(reportschema.Document, &doc); err != nil {
		t.Fatalf("kae-1.json: %v", err)
	}
	return sortedKeys(doc.Defs)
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

// validateValue validates a report a test built without printing it, such as
// a builder's result, against #/$defs/def.
func validateValue(t testing.TB, report any, def string) {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("encode %T: %v", report, err)
	}
	validateReport(t, string(raw), def)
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
	err := jsonv2.Unmarshal([]byte(raw), &value, jsonv2.RejectUnknownMembers(true),
		jsonv2.WithUnmarshalers(jsonv2.UnmarshalFunc(func(text []byte, m *message) error {
			var printed string
			err := jsonv2.Unmarshal(text, &printed)
			*m = msgf("%s", printed)
			return err
		})))
	if err != nil {
		t.Fatalf("decode %T: %v\n%s", value, err, raw)
	}
	return value
}

// resolve follows $ref to the schema that holds the keywords.
func resolve(s *jsonschema.Schema) *jsonschema.Schema {
	for s.Ref != nil {
		s = s.Ref
	}
	return s
}

// schemaTypes names the JSON types s admits: its type, or the type of its const
// or enum values, across the branches of an anyOf; an allOf composite is an
// object.
func schemaTypes(s *jsonschema.Schema) map[string]bool {
	s = resolve(s)
	accepts := map[string]bool{}
	for _, branch := range s.AnyOf {
		for kind := range schemaTypes(branch) {
			accepts[kind] = true
		}
	}
	if len(s.AllOf) > 0 {
		accepts["object"] = true
	}
	if s.Types != nil {
		for _, kind := range s.Types.ToStrings() {
			accepts[kind] = true
		}
	}
	var values []any
	if s.Enum != nil {
		values = s.Enum.Values
	}
	if s.Const != nil {
		values = append(values, *s.Const)
	}
	for _, value := range values {
		switch value.(type) {
		case string:
			accepts["string"] = true
		case bool:
			accepts["boolean"] = true
		default:
			accepts["integer"] = true
		}
	}
	return accepts
}

// valueSchema is the schema that describes a non-null value: s resolved, past a
// nullable anyOf.
func valueSchema(s *jsonschema.Schema) *jsonschema.Schema {
	s = resolve(s)
	if len(s.AnyOf) == 2 {
		for i, branch := range s.AnyOf {
			if types := schemaTypes(branch); len(types) == 1 && types["null"] {
				return valueSchema(s.AnyOf[1-i])
			}
		}
	}
	return s
}

// objectKeys merges the properties and required keys of s and its allOf
// branches, as unevaluatedProperties sees them.
func objectKeys(s *jsonschema.Schema) (map[string]*jsonschema.Schema, []string) {
	s = resolve(s)
	props, required := maps.Clone(s.Properties), slices.Clone(s.Required)
	if props == nil {
		props = map[string]*jsonschema.Schema{}
	}
	for _, branch := range s.AllOf {
		branchProps, branchRequired := objectKeys(branch)
		maps.Copy(props, branchProps)
		required = append(required, branchRequired...)
	}
	return props, required
}

// schemaPath is s's location inside the document.
func schemaPath(s *jsonschema.Schema) string {
	return strings.TrimPrefix(s.Location, reportSchemaID)
}

// unwalkedKeyword reports a subschema keyword the closed check's walk does not
// follow, so a node behind it would escape the check.
func unwalkedKeyword(s *jsonschema.Schema) bool {
	return s.PatternProperties != nil || s.PropertyNames != nil || s.If != nil || s.Then != nil || s.Else != nil ||
		s.Dependencies != nil || s.DependentSchemas != nil || s.DynamicRef != nil || s.RecursiveRef != nil ||
		s.PrefixItems != nil || s.Contains != nil || s.ContentSchema != nil ||
		s.Items != nil || s.AdditionalItems != nil || s.UnevaluatedItems != nil
}

// isOnlyRef reports a $ref with no sibling keyword: an allOf branch that adds
// one would constrain the part only where that branch uses it.
func isOnlyRef(s *jsonschema.Schema) bool {
	return s.Types == nil && len(s.Properties) == 0 && len(s.Required) == 0 && len(s.AllOf) == 0 && len(s.AnyOf) == 0 &&
		s.Enum == nil && s.Const == nil && s.AdditionalProperties == nil && s.UnevaluatedProperties == nil
}

// TestReportSchemaIsClosed holds the decision that every struct object in the
// schema is closed and every map constrains its values (docs/CLI.md § kae schema
// Semantics): properties with additionalProperties false; an allOf composite
// with unevaluatedProperties false whose branches are open parts (a $defs
// entry with properties alone, used only as an allOf branch) or add required
// keys alone; or a map whose values have a schema. required names only
// declared properties, a node with properties or allOf is an object, and an
// anyOf is one schema or null. A node has at most one type, so null is an
// anyOf branch.
func TestReportSchemaIsClosed(t *testing.T) {
	var all []*jsonschema.Schema
	seen := map[*jsonschema.Schema]bool{}
	branchRefs, otherRefs := map[*jsonschema.Schema]bool{}, map[*jsonschema.Schema]bool{}
	var collect func(s *jsonschema.Schema, branch bool)
	collect = func(s *jsonschema.Schema, branch bool) {
		if s.Ref != nil {
			if branch {
				branchRefs[s.Ref] = true
			} else {
				otherRefs[s.Ref] = true
			}
		}
		if seen[s] {
			return
		}
		seen[s] = true
		all = append(all, s)
		children := slices.Concat(s.AnyOf, s.OneOf, slices.Collect(maps.Values(s.Properties)))
		for _, child := range append(children, s.Ref, s.Items2020, s.Not, s.UnevaluatedProperties) {
			if child != nil {
				collect(child, false)
			}
		}
		if values, ok := s.AdditionalProperties.(*jsonschema.Schema); ok {
			collect(values, false)
		}
		for _, child := range s.AllOf {
			collect(child, true)
		}
	}
	for _, def := range reportSchemaDefs(t) {
		collect(reportSchema(t, def), false)
	}
	openPart := func(s *jsonschema.Schema) bool {
		return s.AdditionalProperties == nil && len(s.Properties) > 0 && len(s.AllOf) == 0
	}
	for _, s := range all {
		path, isObject := schemaPath(s), s.Types != nil && slices.Contains(s.Types.ToStrings(), "object")
		if s.Types != nil && len(s.Types.ToStrings()) > 1 {
			// The token-field walk reads a nullable value only as an anyOf.
			t.Errorf("%s: more than one type; write a nullable value as an anyOf with null", path)
		}
		if unwalkedKeyword(s) {
			t.Errorf("%s: a subschema keyword the closed check does not walk", path)
		}
		if (len(s.Properties) > 0 || len(s.AllOf) > 0) && !isObject {
			t.Errorf("%s: properties or allOf without type object", path)
		}
		if len(s.AnyOf) > 0 && (len(s.AnyOf) != 2 || !schemaTypes(s)["null"] || len(schemaTypes(s)) != 2) {
			t.Errorf("%s: an anyOf must be one type and null", path)
		}
		if !isObject {
			continue
		}
		props, _ := objectKeys(s)
		for _, branch := range append(slices.Clone(s.AllOf), s) {
			for _, name := range branch.Required {
				if _, ok := props[name]; !ok {
					t.Errorf("%s: required %q is not a property", path, name)
				}
			}
		}
		additional, hasAdditional := s.AdditionalProperties, s.AdditionalProperties != nil
		switch {
		case len(s.AllOf) > 0:
			closed := s.UnevaluatedProperties != nil && s.UnevaluatedProperties.Bool != nil && !*s.UnevaluatedProperties.Bool
			if !closed || hasAdditional || len(s.Properties) > 0 {
				t.Errorf("%s: an allOf composite must set unevaluatedProperties false and declare its keys only in its branches", path)
			}
			for _, branch := range s.AllOf {
				switch {
				case branch.Ref != nil && (!openPart(branch.Ref) || !isOnlyRef(branch)):
					t.Errorf("%s: allOf branch %s is not an open part alone", path, schemaPath(branch.Ref))
				case branch.Ref == nil && (len(branch.Required) == 0 || branch.Types != nil || len(branch.Properties) > 0):
					t.Errorf("%s: an inline allOf branch may only add required keys", path)
				}
			}
		case openPart(s):
			if !strings.HasPrefix(path, "#/$defs/") || strings.Count(path, "/") != 2 || otherRefs[s] || !branchRefs[s] {
				t.Errorf("%s: an open object must be a $defs entry used only as an allOf branch", path)
			}
		case !hasAdditional:
			t.Errorf("%s: an object without additionalProperties", path)
		case len(s.Properties) > 0 && additional != false:
			t.Errorf("%s: an object with properties must set additionalProperties to false", path)
		}
	}
}

// reportSchemaTypes maps each report in the schema to the Go type that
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
	{"quota_saved_account_report", reflect.TypeFor[quotaSavedAccountReport]()},
	{"quota_pick_report", reflect.TypeFor[quotaAccountPick]()},
	{"quota_watch_snapshot", reflect.TypeFor[quotaSnapshot]()},
	{"ls_report", reflect.TypeFor[bareLsReport]()},
	{"ls_account_report", reflect.TypeFor[lsReport]()},
	{"ls_tool_report", reflect.TypeFor[toolLsReport]()},
	{"ls_tool_places_report", reflect.TypeFor[toolPlacesReport]()},
	{"ls_group_report", reflect.TypeFor[groupLsReport]()},
	{"ls_pins_report", reflect.TypeFor[pinsReport]()},
	{"ls_place_report", reflect.TypeFor[placeReport]()},
	{"status_report", reflect.TypeFor[statusReport]()},
	{"accounts_report", reflect.TypeFor[accountsReport]()},
	{"doctor_report", reflect.TypeFor[doctorReport]()},
	{"switch_report", reflect.TypeFor[switchReport]()},
	{"apply_report", reflect.TypeFor[bareUseReport]()},
	{"global_isolate_report", reflect.TypeFor[globalIsolateReport]()},
	{"capture_report", reflect.TypeFor[captureReport]()},
	{"pin_plugins_report", reflect.TypeFor[pinPluginsReport]()},
	{"pin_preview_report", reflect.TypeFor[rebindPreview]()},
	{"pin_apply_report", reflect.TypeFor[rebindApplyReport]()},
	{"pin_create_preview_report", reflect.TypeFor[pinCreatePreview]()},
	{"pin_create_apply_report", reflect.TypeFor[pinCreateApplyReport]()},
	{"backup_list_report", reflect.TypeFor[backupListReport]()},
	{"rollback_report", reflect.TypeFor[rollbackReport]()},
	{"env_list_report", reflect.TypeFor[envListReport]()},
	{"relogin_automatic_report", reflect.TypeFor[automaticReloginReport]()},
	{"relogin_automatic_claude_report", reflect.TypeFor[claudeAutomaticReport]()},
	{"relogin_claude_managed_report", reflect.TypeFor[managedClaudeSelectionReport]()},
	{"relogin_claude_global_report", reflect.TypeFor[globalClaudeReloginReport]()},
	{"relogin_codex_report", reflect.TypeFor[managedCodexReloginReport]()},
	{"relogin_due_report", reflect.TypeFor[reloginDueReport]()},
	{"relogin_preview_report", reflect.TypeFor[reloginPreview]()},
	{"relogin_verification_report", reflect.TypeFor[reloginVerificationReport]()},
	{"relogin_watch_report", reflect.TypeFor[reloginWatchReport]()},
	{"chrome_profiles_report", reflect.TypeFor[chromeProfilesReport]()},
	{"sessions_codex_report", reflect.TypeFor[sessionsReport]()},
	{"sessions_herdr_report", reflect.TypeFor[herdrSessionsReport]()},
	{"sessions_claude_report", reflect.TypeFor[claudeSessionsReport]()},
	{"statusline_diagnose_report", reflect.TypeFor[claudeLaunchReport]()},
	{"app_list_report", reflect.TypeFor[appListReport]()},
	{"app_open_report", reflect.TypeFor[appOpenReport]()},
	{"app_rm_report", reflect.TypeFor[appRmReport]()},
	{"preservation_list_report", reflect.TypeFor[preservationListReport]()},
	{"preservation_report", reflect.TypeFor[preservationReport]()},
	{"companion_list_report", reflect.TypeFor[companionListReport]()},
	{"companion_show_report", reflect.TypeFor[companionShowReport]()},
	{"resume_report", reflect.TypeFor[resumeReport]()},
	{"run_resume_preview_report", reflect.TypeFor[runResumePreview]()},
	{"run_connection_status_report", reflect.TypeFor[codexConnectionReport]()},
	{"run_relink_report", reflect.TypeFor[claudeRelinkReport]()},
	{"version_report", reflect.TypeFor[versionReport]()},
	{"approve_report", reflect.TypeFor[approveReport]()},
	{"account_rm_report", reflect.TypeFor[accountRmReport]()},
	{"account_rename_report", reflect.TypeFor[accountRenameReport]()},
	{"account_set_identity_report", reflect.TypeFor[accountSetIdentityReport]()},
	{"profile_report", reflect.TypeFor[profileReport]()},
	{"profile_list_report", reflect.TypeFor[profileListReport]()},
	{"init_report", reflect.TypeFor[initReport]()},
	{"install_report", reflect.TypeFor[installation.Receipt]()},
	{"uninstall_report", reflect.TypeFor[uninstallReport]()},
	{"unpin_report", reflect.TypeFor[unpinReport]()},
}

// TestReportsValidateInEmptyState runs the commands that print a report with
// no accounts, bindings or history: the state where a producer leaves lists
// empty and optional values unset. A report that needs a reading, a stream, a
// captured account, a binding or a tool's process is validated by its
// command's own tests (docs/VALIDATION.md § Report schema checks).
func TestReportsValidateInEmptyState(t *testing.T) {
	for _, tc := range []struct {
		def  string
		args []string
		exit int
		// initialized runs kae init first, for a command that needs a config.
		initialized bool
	}{
		{"ls_report", []string{"ls", "--json"}, constants.ExitOK, false},
		{"ls_account_report", []string{"ls", "account", "--json"}, constants.ExitOK, false},
		{"ls_tool_report", []string{"ls", "claude", "--json"}, constants.ExitOK, false},
		{"ls_tool_places_report", []string{"ls", "claude", "--places-only", "--json"}, constants.ExitOK, false},
		{"ls_group_report", []string{"ls", "repo", "--json"}, constants.ExitOK, false},
		{"ls_pins_report", []string{"ls", "pin", "--json"}, constants.ExitOK, false},
		{"pin_plugins_report", []string{"pin-plugins", "status", "--json"}, constants.ExitOK, false},
		{"ls_place_report", []string{"ls", "claude", "--current", "--json"}, constants.ExitOK, false},
		{"quota_history_report", []string{"quota", "history", "--json"}, constants.ExitOK, false},
		{"quota_history_clear_report", []string{"quota", "clear", "--yes", "--json"}, constants.ExitOK, false},
		{"quota_list_report", []string{"quota", "list", "--tool", "claude", "--json"}, constants.ExitOK, false},
		{"quota_pick_report", []string{"quota", "pick", "--tool", "claude", "--json"}, constants.ExitOK, false},
		{"error_report", []string{"quota", "history", "--account", "claude/main", "--json"}, constants.ExitNotFound, false},
		{"init_report", []string{"init", "--json"}, constants.ExitOK, false},
		{"version_report", []string{"version", "--json"}, constants.ExitOK, false},
		{"backup_list_report", []string{"backup", "list", "--json"}, constants.ExitOK, false},
		{"preservation_list_report", []string{"preservation", "list", "--json"}, constants.ExitOK, false},
		{"env_list_report", []string{"env", "list", "--json"}, constants.ExitOK, true},
		{"companion_list_report", []string{"companion", "list", "--json"}, constants.ExitOK, true},
		{"companion_show_report", []string{"companion", "show", "--json"}, constants.ExitOK, false},
		{"profile_report", []string{"profile", "default", "--json"}, constants.ExitOK, true},
		{"profile_list_report", []string{"profile", "list", "--json"}, constants.ExitOK, false},
		{"relogin_due_report", []string{"relogin", "--due", "--dry-run", "--json"}, constants.ExitOK, true},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			chdirTemp(t)
			isolateProcessEnv(t, testApp(t, nil))
			if tc.initialized {
				code, out := captureStdout(t, func() int { return root([]string{"init", "--json"}, testNewApp) })
				mustExit(t, constants.ExitOK, code, out)
			}
			code, out := captureStdout(t, func() int { return root(tc.args, testNewApp) })
			mustExit(t, tc.exit, code, out)
			validateReport(t, out, tc.def)
		})
	}
}

// leafSchemaType is the schema type a Go leaf kind (jsonkeys.Kind) encodes as.
var leafSchemaType = map[string]string{
	"time": "string", "integer": "integer", "number": "number", "string": "string", "bool": "boolean",
}

// TestReportSchemaMatchesGoTypes compares, object by object, each report's Go
// type with its schema: the same keys; required exactly where the
// encoder always writes the key (measured by encoding a zero value); the JSON
// type of every leaf (a time is a date-time string); every enum held by a
// constants.Enum type whose Tokens equal it; and null admitted wherever the
// encoder writes a nil slice, map or pointer as null. It sees keys no test
// happens to emit; validation sees values.
func TestReportSchemaMatchesGoTypes(t *testing.T) {
	// Every command's report (a def described by its kae command line) has a
	// row, so none goes unchecked.
	covered := map[string]bool{}
	for _, report := range reportSchemaTypes {
		covered[report.def] = true
	}
	for _, name := range reportSchemaDefs(t) {
		if description := reportSchema(t, name).Description; strings.HasPrefix(description, "kae ") && !covered[name] {
			t.Errorf("#/$defs/%s describes %q but has no reportSchemaTypes row", name, description)
		}
	}
	type visit struct {
		typ  reflect.Type
		node string
	}
	seen := map[visit]bool{}
	var check func(path string, typ reflect.Type, raw *jsonschema.Schema)
	check = func(path string, typ reflect.Type, raw *jsonschema.Schema) {
		pointer := typ.Kind() == reflect.Pointer
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		node := valueSchema(raw)
		// A non-nil pointer to a nil slice or map writes null too, which the
		// object case's zero-value check cannot see.
		if zero, err := json.Marshal(reflect.Zero(typ).Interface()); pointer && err == nil && string(zero) == "null" && !schemaTypes(raw)["null"] {
			t.Errorf("%s: a pointer to a nil Go %s writes null, which the schema refuses", path, typ)
		}
		switch kind := jsonkeys.Kind(typ); kind {
		case "time", "integer", "number", "string", "bool":
			accepts := schemaTypes(raw)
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
			if kind == "time" && (node.Format == nil || node.Format.Name != "date-time") {
				t.Errorf("%s: Go %s is a time; the schema has no date-time format", path, typ)
			}
			// An enum is a named token type whose Tokens are exactly the enum:
			// typed constants and constants.Parse or Must values stay inside
			// it; an untyped constant or literal is review's to catch.
			enum, isEnum := reflect.Zero(typ).Interface().(constants.Enum)
			switch hasEnum := node.Enum != nil; {
			case hasEnum && !isEnum:
				t.Errorf("%s: the schema has an enum; Go %s is not a constants.Enum type", path, typ)
			case isEnum && !hasEnum:
				t.Errorf("%s: Go %s is an enum type; the schema has no enum", path, typ)
			case isEnum:
				var got []string
				for _, value := range node.Enum.Values {
					token, _ := value.(string)
					got = append(got, token)
				}
				want := slices.Clone(enum.Tokens())
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("%s: schema enum %v, %s.Tokens %v", path, got, typ, want)
				}
			}
		case "array":
			if !schemaTypes(node)["array"] || node.Items2020 == nil {
				t.Errorf("%s: Go %s is an array; the schema is not", path, typ)
				return
			}
			check(path+"[]", typ.Elem(), node.Items2020)
		case "map":
			values, ok := node.AdditionalProperties.(*jsonschema.Schema)
			if !schemaTypes(node)["object"] || !ok {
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
			props, required := objectKeys(node)
			var goKeys []string
			for _, field := range jsonkeys.Fields(typ, "json") {
				goKeys = append(goKeys, field.Key)
				if sub, ok := props[field.Key]; ok {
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
			slices.Sort(required)
			required = slices.Compact(required)
			if alwaysKeys := sortedKeys(always); !slices.Equal(alwaysKeys, required) {
				t.Errorf("%s (%s): always written %v, schema required %v", path, typ, alwaysKeys, required)
			}
			// The zero value shows what a nil slice, map or pointer writes:
			// null needs a nullable schema; reportschema.List writes [].
			for key, value := range always {
				if sub, ok := props[key]; ok && string(value) == "null" && !schemaTypes(sub)["null"] {
					t.Errorf("%s.%s (%s): a nil value writes null, which the schema refuses; use reportschema.List or admit null", path, key, typ)
				}
			}
		default:
			t.Errorf("%s: Go %s is a %s value, which the schema comparison cannot see into", path, typ, kind)
		}
	}
	for _, report := range reportSchemaTypes {
		check(report.def, report.typ, reportSchema(t, report.def))
	}
}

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
		var fence []string
		if i+1 < len(lines) {
			fence = jsonFence.FindStringSubmatch(lines[i+1])
		}
		if fence == nil {
			t.Errorf("CLI.md:%d: the schema marker is not followed by a ```json block", i+1)
			continue
		}
		end := slices.IndexFunc(lines[i+2:], func(line string) bool {
			return strings.HasPrefix(strings.TrimSpace(line), fence[1])
		})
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
	checkJSONMarkers(t, lines)
}

// jsonFence is the opening fence of a JSON code block; group 1 is the fence
// run its closing line starts with.
var jsonFence = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*json\\b")

// notAReportMarker precedes a ```json block in CLI.md that shows another
// program's file rather than a kae report.
var notAReportMarker = regexp.MustCompile(`^<!-- schema: none, [^>]+ -->$`)

// checkJSONMarkers requires every ```json block in CLI.md to follow a schema
// marker, so a new example is validated or says why it is not a report.
func checkJSONMarkers(t *testing.T, lines []string) {
	t.Helper()
	for i, line := range lines {
		if !jsonFence.MatchString(line) {
			continue
		}
		previous := ""
		if i > 0 {
			previous = strings.TrimSpace(lines[i-1])
		}
		if !schemaExampleMarker.MatchString(previous) && !notAReportMarker.MatchString(previous) {
			t.Errorf("CLI.md:%d: a ```json block needs a schema marker", i+1)
		}
	}
}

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

// tokenFieldName matches the property names that carry a fixed vocabulary in
// kae's reports: a field so named and typed as a plain or nullable string must be bound to
// an enum, a const or a $ref, or be listed below.
var tokenFieldName = regexp.MustCompile(`^(tool|status|state|scope|reason|source|driver|kind|route|action|outcome|code|mode|observed|contract|stage|occupancy|method)$|_(status|state|reason|kind|mode|source|scope|code|adoption|backend)$`)

// tokenFieldPaths are token fields whose names tokenFieldName misses.
var tokenFieldPaths = []string{
	"doctor_report/properties/platform",          // runtime.GOOS of a build kae ships
	"relogin_preview_report/properties/evidence", // a constants.ReloginEvidence* token
	"uninstall_report/properties/discovery",      // a constants.Uninstall* status
	"uninstall_report/properties/integrations",   // a constants.Uninstall* status
}

// freeTokenNamedFields are fields tokenFieldName matches that hold no fixed
// vocabulary.
var freeTokenNamedFields = map[string]string{
	"doctor_check/properties/tool": "a tool, a companion id or empty: the check's subject",
}

// unboundTokenFields are the token fields still typed as plain or nullable strings
// (docs/ROADMAP.md § JSON report schema). Binding one removes it here.
var unboundTokenFields = []string{
	"account_rename_report/properties/tool",
	"account_rm_report/properties/tool",
	"account_row/properties/driver",
	"account_set_identity_report/properties/tool",
	"adoption_summary/properties/state",
	"backup_item/properties/reason",
	"capture_result/properties/driver",
	"capture_result/properties/tool",
	"chrome_profiles_report/properties/tool",
	"claude_registry_row/properties/status",
	"claude_registry_state/properties/state",
	"codex_connection_row/properties/route",
	"codex_connection_thread/properties/turn_state",
	"codex_session_row/properties/status",
	"codex_startup/properties/stage",
	"doctor_report/properties/platform",
	"doctor_report/properties/secret_backend",
	"env_profile_item/properties/tool",
	"error_report/properties/reason",
	"global_isolate_result/properties/tool",
	"herdr_session/properties/herdr_status",
	"herdr_session_reference/properties/kind",
	"herdr_session_reference/properties/source",
	"install_report/properties/source",
	"install_report/properties/status",
	"list_issue/properties/code",
	"pin_apply_report/properties/tool",
	"pin_preview_report/properties/tool",
	"preservation_item/properties/state",
	"preservation_item/properties/tool",
	"preserved_selection/properties/tool",
	"profile_report/properties/action",
	"quota_pick_finding/properties/reason",
	"quota_watch_account/properties/unavailable_reason",
	"relogin_automatic_claude_report/properties/status",
	"relogin_automatic_report/properties/status",
	"relogin_chrome_profile/properties/directory_status",
	"relogin_claude_global_report/properties/scope",
	"relogin_claude_global_report/properties/status",
	"relogin_claude_global_report/properties/tool",
	"relogin_claude_managed_report/properties/scope",
	"relogin_claude_managed_report/properties/status",
	"relogin_claude_managed_report/properties/tool",
	"relogin_codex_report/properties/method",
	"relogin_codex_report/properties/scope",
	"relogin_codex_report/properties/status",
	"relogin_codex_report/properties/tool",
	"relogin_due_row/properties/occupancy",
	"relogin_due_row/properties/scope",
	"relogin_due_row/properties/scope_state",
	"relogin_due_row/properties/tool",
	"relogin_preview_report/properties/evidence",
	"relogin_preview_report/properties/occupancy",
	"relogin_preview_report/properties/reason",
	"relogin_preview_report/properties/scope",
	"relogin_preview_report/properties/tool",
	"relogin_verification_report/properties/status",
	"relogin_verification_report/properties/tool",
	"relogin_watch_row/properties/managed_renewal_status",
	"relogin_watch_row/properties/scope",
	"relogin_watch_row/properties/status",
	"relogin_watch_row/properties/tool",
	"resident_entry/properties/kind",
	"resident_entry/properties/observed",
	"resident_entry/properties/outcome",
	"restored_item/properties/tool",
	"resume_report/properties/tool",
	"run_resume_preview_report/properties/route",
	"run_resume_preview_report/properties/tool",
	"session_adoption_row/properties/reason",
	"session_adoption_row/properties/state",
	"sessions_claude_report/properties/scope",
	"sessions_claude_report/properties/source",
	"sessions_claude_report/properties/state",
	"sessions_claude_report/properties/tool",
	"sessions_codex_report/properties/scope",
	"sessions_codex_report/properties/source",
	"sessions_codex_report/properties/state",
	"sessions_codex_report/properties/tool",
	"sessions_herdr_report/properties/scope",
	"sessions_herdr_report/properties/source",
	"sessions_herdr_report/properties/state",
	"sessions_herdr_report/properties/tool",
	"statusline_diagnose_report/properties/reason",
	"statusline_diagnose_report/properties/scope",
	"statusline_diagnose_report/properties/status",
	"switch_action/properties/kind",
	"switch_result/properties/driver",
	"switch_result/properties/session_adoption",
	"switch_result/properties/tool",
	"tool_status/properties/driver",
	"tool_status/properties/tool",
	"uninstall_item/properties/action",
	"uninstall_item/properties/kind",
	"uninstall_item/properties/outcome",
	"uninstall_item/properties/reason",
	"uninstall_report/properties/discovery",
	"uninstall_report/properties/integrations",
	"version_report/properties/contract",
	"window_conflict/properties/reason",
}

// TestTokenFieldsAreBound fails a name- or path-listed, plain or nullable
// string field (tokenFieldName, tokenFieldPaths) that is neither bound nor
// listed, and a listed field that is now bound or gone.
// It reads the raw document, where a field's path is its place in the file.
func TestTokenFieldsAreBound(t *testing.T) {
	var document struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(reportschema.Document, &document); err != nil {
		t.Fatal(err)
	}
	plainString := func(node any) bool {
		leaf, ok := node.(map[string]any)
		return ok && leaf["type"] == "string" && leaf["enum"] == nil && leaf["const"] == nil &&
			leaf["format"] == nil && leaf["pattern"] == nil
	}
	// unboundLeaf is a plain string, or an anyOf of a plain string and null.
	unboundLeaf := func(node any) bool {
		if plainString(node) {
			return true
		}
		object, _ := node.(map[string]any)
		branches, _ := object["anyOf"].([]any)
		texts, others := 0, 0
		for _, branch := range branches {
			switch {
			case plainString(branch):
				texts++
			case reflect.DeepEqual(branch, map[string]any{"type": "null"}):
			default:
				others++
			}
		}
		return texts == 1 && others == 0
	}
	var unbound, fields []string
	var walk func(node any, path string)
	walk = func(node any, path string) {
		object, ok := node.(map[string]any)
		if !ok {
			return
		}
		properties, _ := object["properties"].(map[string]any)
		for name, value := range properties {
			field := path + "/properties/" + name
			fields = append(fields, field)
			if (tokenFieldName.MatchString(name) || slices.Contains(tokenFieldPaths, field)) && unboundLeaf(value) {
				unbound = append(unbound, field)
			}
			walk(value, field)
		}
		for _, key := range []string{"items", "additionalProperties"} {
			walk(object[key], path+"/"+key)
		}
		for _, key := range []string{"anyOf", "allOf"} {
			branches, _ := object[key].([]any)
			for i, branch := range branches {
				walk(branch, path+"/"+key+"/"+strconv.Itoa(i))
			}
		}
	}
	for name, def := range document.Defs {
		walk(def, name)
	}
	for _, field := range unbound {
		if _, free := freeTokenNamedFields[field]; !free && !slices.Contains(unboundTokenFields, field) {
			t.Errorf("%s is a token field with no enum: bind it, or list it in unboundTokenFields", field)
		}
	}
	for _, field := range unboundTokenFields {
		if !slices.Contains(unbound, field) {
			t.Errorf("%s is bound or gone: remove it from unboundTokenFields", field)
		}
	}
	for _, field := range tokenFieldPaths {
		if !slices.Contains(fields, field) {
			t.Errorf("%s is gone: remove it from tokenFieldPaths", field)
		}
	}
	for field := range freeTokenNamedFields {
		if !slices.Contains(unbound, field) {
			t.Errorf("%s is bound or gone: remove it from freeTokenNamedFields", field)
		}
	}
}
