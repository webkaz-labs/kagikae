package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// appServerSchema documents what kae reads of the App Server's replies. It is
// open, test-only and not embedded in kae.
const appServerSchema = "testdata/app-server.schema.json"

var appServerCompiler = sync.OnceValue(jsonschema.NewCompiler)

// validateAppServer fails unless each fixture is the reply #/$defs/def
// documents.
func validateAppServer(t *testing.T, def string, fixtures ...string) {
	t.Helper()
	schema, err := appServerCompiler().Compile(appServerSchema + "#/$defs/" + def)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures {
		value, err := jsonschema.UnmarshalJSON(strings.NewReader(fixture))
		if err == nil {
			err = schema.Validate(value)
		}
		if err != nil {
			t.Errorf("fixture is not a %s: %v\n%s", def, err, fixture)
		}
	}
}

// scriptReplies validates the replies a fake App Server script prints, each
// against the entry named for its request id or notification method; an empty
// entry is a notification kae does not read. A shell variable spliced into a
// reply reads as "fixture".
func scriptReplies(t *testing.T, script string, defs map[string]string) {
	t.Helper()
	script = regexp.MustCompile(`'"\$\w+"'`).ReplaceAllString(script, "fixture")
	for _, match := range regexp.MustCompile(`printf '%s\\n' '(\{.*\})'`).FindAllStringSubmatch(script, -1) {
		var frame struct {
			ID             int
			Method         string
			Result, Params json.RawMessage
		}
		if err := json.Unmarshal([]byte(match[1]), &frame); err != nil {
			t.Fatalf("%v: %s", err, match[1])
		}
		key, body := frame.Method, frame.Params
		if key == "" {
			key, body = strconv.Itoa(frame.ID), frame.Result
		}
		if def, ok := defs[key]; ok && def != "" {
			validateAppServer(t, def, string(body))
		} else if !ok {
			t.Errorf("no schema entry for reply %s", match[1])
		}
	}
}

// TestAppServerSchema holds the decode types and the schema to the same keys,
// keeps the schema open, and validates the fake replies the contract tests use.
func TestAppServerSchema(t *testing.T) {
	document, err := os.ReadFile(appServerSchema)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(document, []byte(`"additionalProperties": false`)) {
		t.Error("the schema must stay open: upstream adds keys")
	}
	source := func(prefix string, typ reflect.Type) jsonkeys.Source {
		return jsonkeys.Source{Prefix: prefix, Type: typ}
	}
	mismatches, err := jsonkeys.SchemaMismatches(document, "json", map[string][]jsonkeys.Source{
		"initialize_result": {source("", reflect.TypeFor[initializeResult]())},
		"account_read_result": {
			source("", reflect.TypeFor[signedInAccount]()), source("", reflect.TypeFor[signedOutAccount]()),
			source("", reflect.TypeFor[daemonAccount]()), source("workspaceRouting.", reflect.TypeFor[daemonRouting]()),
		},
		"rate_limits_read_result":     {source("", reflect.TypeFor[rateLimitsResult]())},
		"rate_limit_window":           {source("", reflect.TypeFor[rateLimitWindow]())},
		"config_read_result":          {source("", reflect.TypeFor[configResult]())},
		"account_session_list_result": {source("", reflect.TypeFor[accountSessions]())},
		"auth_status_result":          {source("", reflect.TypeFor[authStatus]())},
		"login_start_result":          {source("", reflect.TypeFor[loginChallenge]())},
		"login_completed_params":      {source("", reflect.TypeFor[loginCompletion]())},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, mismatch := range mismatches {
		t.Error(mismatch)
	}

	validateAppServer(t, "account_read_result", accountReadResult(fixtureAccount), string(adoptionAnswer("fixture-user", fixtureAccount)))
	validateAppServer(t, "rate_limits_read_result",
		`{`+officialQuotaWorkspace+`,"rateLimits":{"primary":`+officialQuotaSevenDay+`,"secondary":`+officialQuotaFiveHour+`},"rateLimitsByLimitId":{"metadata":{}}}`)
	validateAppServer(t, "rate_limit_window", officialQuotaFiveHour, officialQuotaSevenDay)
	scriptReplies(t, officialQuotaFixture, map[string]string{
		"1": "initialize_result", "2": "account_read_result", "3": "rate_limits_read_result", "4": "account_read_result",
		"account/updated": "",
	})
	scriptReplies(t, browserLoginFixture, map[string]string{
		"1": "initialize_result", "2": "config_read_result", "3": "account_read_result", "4": "login_start_result",
		"5": "account_read_result", "account/login/completed": "login_completed_params",
	})
}
