package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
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

// deref follows $ref and a nullable anyOf to the schema that describes a value.
func deref(t testing.TB, node map[string]any) map[string]any {
	t.Helper()
	for {
		if ref, ok := node["$ref"].(string); ok {
			node = schemaNode(t, ref)
			continue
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

// TestReportSchemaIsClosed holds the decision that every object in the schema is
// closed: properties with additionalProperties false, or a map whose values have
// a schema. required names only declared properties.
func TestReportSchemaIsClosed(t *testing.T) {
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
				switch {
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

// TestReportSchemaMatchesGoTypes compares, object by object, each covered
// report's Go type with its schema: the same keys, and required exactly where
// the encoder always writes the key (measured by encoding a zero value). It
// sees keys no test happens to emit; validation sees types and values.
func TestReportSchemaMatchesGoTypes(t *testing.T) {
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
		node = deref(t, node)
		switch encodedKind(typ) {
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
			for _, field := range encodedFields(typ, "json") {
				goKeys = append(goKeys, field.key)
				if sub, ok := props[field.key].(map[string]any); ok {
					check(path+"."+field.key, field.typ, sub)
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
			if alwaysKeys := sortedKeys(always); !slices.Equal(alwaysKeys, required) {
				t.Errorf("%s (%s): always written %v, schema required %v", path, typ, alwaysKeys, required)
			}
		}
	}
	for _, report := range reportSchemaTypes {
		check(report.def, report.typ, schemaNode(t, "#/$defs/"+report.def))
	}
}

// TestReportSchemaEnumsMatchConstants holds each schema enum equal to the
// internal/constants tokens a report writes there: constants own the tokens, the
// schema owns where they appear.
func TestReportSchemaEnumsMatchConstants(t *testing.T) {
	placeGroups := append([]string{constants.PlaceGroupPin, constants.PlaceGroupRepo, constants.PlaceGroupKae}, constants.Tools...)
	enums := []struct {
		pointer string
		want    []string
	}{
		{"#/$defs/error_report/properties/error_code", []string{
			constants.CodeOK, constants.CodeError, constants.CodeInvalidConfig, constants.CodeAuthMissing, constants.CodeLockBusy,
			constants.CodeUnsupported, constants.CodeCLIMissing, constants.CodeNotFound, constants.CodePermission,
			constants.CodeSecretStore, constants.CodeUnsafeRefused, constants.CodeAuthUnchanged, constants.CodeUsage, constants.CodeCancelled,
		}},
		{"#/$defs/tool", constants.Tools},
		{"#/$defs/quota_tool", []string{constants.ToolClaude, constants.ToolCodex}},
		{"#/$defs/credential", []string{constants.CredentialOK, constants.CredentialExpiring, constants.CredentialStale}},
		{"#/$defs/quota_account_credential", []string{constants.CredentialOK, constants.CredentialExpiring, constants.CredentialStale, constants.QuotaUnknown}},
		{"#/$defs/relogin_warning_store", []string{constants.ReloginWarningStoreSaved, constants.ReloginWarningStoreManaged}},
		{"#/$defs/time_basis", []string{constants.UsageTimeBasisUnknown, constants.UsageTimeBasisClientResponse}},
		{"#/$defs/usage_delivery", []string{constants.UsageDeliveryLocalFile, constants.UsageDeliveryCacheReplay, constants.UsageDeliveryRemoteResponse}},
		{"#/$defs/usage/properties/source", []string{constants.UsageSourceLocal, constants.UsageSourceCache, constants.UsageSourceAppServer}},
		{"#/$defs/global_selection/properties/mode", []string{constants.GlobalSelectionShared, constants.GlobalSelectionIsolated, constants.GlobalSelectionUnknown}},
		{"#/$defs/login_observation/properties/state", []string{constants.ClaudeLoginDated, constants.ClaudeLoginDateNotReported, constants.ClaudeLoginNotObserved, constants.ClaudeLoginUnverified}},
		{"#/$defs/login_observation/properties/reason", []string{
			constants.ClaudeLoginReasonSelectionUnverified, constants.ClaudeLoginReasonObservationUnusable,
			constants.ClaudeLoginReasonMetadataUnavailable, constants.ClaudeLoginReasonBindingUnverified,
		}},
		{"#/$defs/forecast/properties/state", []string{
			constants.ForecastNumeric, constants.ForecastReached, constants.ForecastInsufficientHistory, constants.ForecastFlat,
			constants.ForecastStale, constants.ForecastMissingReset, constants.ForecastResetContinuityUnknown,
			constants.ForecastResetFirst, constants.ForecastUnstable, constants.ForecastClockReversed,
		}},
		{"#/$defs/quota_account_status", []string{constants.QuotaAvailable, constants.QuotaBlocked, constants.QuotaStale, constants.QuotaUnavailable, constants.QuotaUnknown}},
		{"#/$defs/quota_account_source", []string{constants.QuotaUnknown, constants.UsageOriginRemote, constants.QuotaSourceClaudeStatusline, constants.QuotaSourceCodexRollout}},
		{"#/$defs/quota_pick_report/properties/status", []string{constants.QuotaPickSelected, constants.QuotaPickNoEligibleAccount}},
		{"#/$defs/quota_pick_report/properties/recheck_timing", []string{constants.QuotaPickRecheckKnown, constants.QuotaPickRecheckIncomplete}},
		{"#/$defs/launch_tool_pick/properties/recheck_timing", []string{constants.QuotaPickRecheckKnown, constants.QuotaPickRecheckIncomplete}},
		{"#/$defs/quota_watch_snapshot/properties/event", []string{constants.QuotaEventSnapshot}},
		{"#/$defs/quota_watch_snapshot/properties/phase", []string{constants.QuotaPhaseBaseline, constants.QuotaPhaseComplete}},
		{"#/$defs/quota_watch_snapshot/properties/selection_state", []string{constants.QuotaSelectionKnown, constants.QuotaSelectionUnknown}},
		{"#/$defs/quota_watch_account/properties/state", []string{
			constants.QuotaPending, constants.QuotaSampled, constants.QuotaCacheReplay, constants.QuotaCooldown, constants.QuotaUnavailable,
			constants.QuotaRequestFailed, constants.QuotaCredentialChanged, constants.ForecastClockReversed,
		}},
		{"#/$defs/quota_watch_account/properties/request_authentication", []string{constants.QuotaRequestAuthRejected}},
		{"#/$defs/quota_watch_account/properties/managed_login", []string{constants.QuotaManagedLoginSignedIn, constants.QuotaManagedLoginRequired}},
		{"#/$defs/quota_watch_account/properties/live_file_status", []string{constants.QuotaLiveFileSampled, constants.QuotaLiveFileNotSelected, constants.QuotaLiveFileUnverified}},
		{"#/$defs/plaintext_move/properties/outcome", []string{
			constants.ClaudePlaintextMoveMoved, constants.ClaudePlaintextMoveKeptNewer, constants.ClaudePlaintextMoveChanged,
			constants.ClaudePlaintextMoveRenewing, constants.ClaudePlaintextMoveFailed, constants.ClaudePlaintextMoveLeftoverKept,
		}},
		{"#/$defs/place_row/properties/group", placeGroups},
		{"#/$defs/place_row/properties/kind", []string{
			constants.PlaceKindUser, constants.PlaceKindProject, constants.PlaceKindBelow, constants.PlaceKindHome, constants.PlaceKindSession,
			constants.PlaceKindBoundDirectory, constants.PlaceKindRepositoryRoot, constants.PlaceKindKaeConfig, constants.PlaceKindKaeData, constants.PlaceKindKaeState,
		}},
		{"#/$defs/place_row/properties/source", []string{constants.PlaceSourcePin, constants.PlaceSourceGlobal, constants.PlaceSourceExplicit}},
		{"#/$defs/place_row/properties/mode", []string{constants.ModeShared, constants.ModeIsolated, constants.ModeTree, constants.ModeSync, constants.ModeAuth}},
		{"#/$defs/place_row/properties/applies/items", []string{
			constants.PlaceAppliesSettings, constants.PlaceAppliesLocalSettings, constants.PlaceAppliesSkillsAgents, constants.PlaceAppliesInstructions,
		}},
		{"#/$defs/bound_directory/properties/mode", []string{constants.ModeShared, constants.ModeIsolated, constants.ModeTree}},
		{"#/$defs/ls_group_report/properties/group", []string{constants.PlaceGroupRepo, constants.PlaceGroupKae}},
	}
	listed := map[string]bool{}
	for _, enum := range enums {
		listed[enum.pointer] = true
		got := asStrings(schemaNode(t, enum.pointer)["enum"])
		want := slices.Clone(enum.want)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: schema enum %v, constants %v", enum.pointer, got, want)
		}
	}
	// Every enum in the schema has a row here, so a new one is bound to constants.
	var walk func(path string, node any)
	walk = func(path string, node any) {
		object, ok := node.(map[string]any)
		if !ok {
			return
		}
		if _, ok := object["enum"]; ok && !listed[path] {
			t.Errorf("%s: an enum with no constants row in this test", path)
		}
		for _, key := range sortedKeys(object) {
			walk(path+"/"+key, object[key])
		}
	}
	walk("#", reportSchemaDoc(t))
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
		t.Run("CLI.md:"+strconv.Itoa(i+1)+" "+def, func(t *testing.T) { validateReport(t, example, def) })
		found++
	}
	if found == 0 {
		t.Fatal("no annotated example in docs/CLI.md; the marker or the file moved")
	}
}

// TestSchemaValidatorStaysInTests holds the dependency decision: only _test.go
// files import the schema validator, so it never enters the kae binary.
func TestSchemaValidatorStaysInTests(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	importers := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			if !strings.HasPrefix(importPath, schemaValidatorModule) {
				continue
			}
			importers++
			if !strings.HasSuffix(path, "_test.go") {
				t.Errorf("%s imports %s; only _test.go files may", path, importPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if importers == 0 {
		t.Fatal("no file imports the schema validator; this check no longer looks where the import is")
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
