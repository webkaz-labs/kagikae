package codex

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex/codextest"
	"github.com/webkaz-labs/kagikae/internal/testutil/jsonkeys"
)

// appServerSchema documents what kae reads of the App Server's replies. It is
// open, test-only and not embedded in kae.
const appServerSchema = "testdata/app-server.schema.json"

var appServerCompiler = sync.OnceValue(jsonschema.NewCompiler)

// validateAppServer checks value against #/$defs/def.
func validateAppServer(def, value string) error {
	schema, err := appServerCompiler().Compile(appServerSchema + "#/$defs/" + def)
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(strings.NewReader(value))
	if err != nil {
		return err
	}
	return schema.Validate(instance)
}

func TestAppServerSchemaMatchesDecodeTypes(t *testing.T) {
	jsonkeys.CheckUpstreamTypes(t, appServerSchema, map[string][]jsonkeys.Source{
		"initialize_result":  {jsonkeys.Src[initializeResult]()},
		"thread_read_result": {jsonkeys.Src[threadReadResult]()},
		"thread_list_result": {jsonkeys.Src[threadListResult](), jsonkeys.Src[conversationListResult]()},
		"account_read_result": {
			jsonkeys.Src[signedInAccount](), jsonkeys.Src[signedOutAccount](),
			jsonkeys.Src[daemonAccount](), jsonkeys.SrcAt[daemonRouting]("workspaceRouting"),
		},
		"rate_limits_read_result":     {jsonkeys.Src[rateLimitsResult]()},
		"rate_limit_window":           {jsonkeys.Src[rateLimitWindow]()},
		"rate_limit_credits":          {jsonkeys.Src[rateLimitCredits]()},
		"config_read_result":          {jsonkeys.Src[configResult]()},
		"account_session_list_result": {jsonkeys.Src[accountSessions]()},
		"auth_status_result":          {jsonkeys.Src[authStatus]()},
		"login_start_result":          {jsonkeys.Src[loginChallenge]()},
		"login_completed_params":      {jsonkeys.Src[loginCompletion]()},
	})
}

// scriptReplies collects, by $defs entry, every reply the fake App Server
// scripts print through replyLine, noticeLine and formatReplyLine;
// TestAppServerFixturesMatchSchema validates each. The helpers run only from
// package variable initializers, so the map is full before any test runs
// whatever -run selects.
var scriptReplies = map[string][]string{}

func scriptReply(def, value string) {
	scriptReplies[def] = append(scriptReplies[def], value)
}

// replyLine is a script line printing the reply {header,"result":value}, where
// header holds the reply's id members.
func replyLine(header, def, value string) string {
	scriptReply(def, value)
	return `printf '%s\n' '{` + header + `,"result":` + value + `}'`
}

// noticeLine is a script line printing the notification method with params.
func noticeLine(method, def, params string) string {
	scriptReply(def, params)
	return `printf '%s\n' '{"method":"` + method + `","params":` + params + `}'`
}

// formatReplyLine is replyLine for a result the script fills in at run time:
// the line is a printf format, to be followed by its shell arguments, and the
// result format filled with sample is what the table validates.
func formatReplyLine(header, def, format string, sample ...any) string {
	scriptReply(def, fmt.Sprintf(format, sample...))
	return `printf '{` + header + `,"result":` + format + `}\n'`
}

// unvalidatedLine is a script line printing message, which no schema entry
// describes: a notification kae skips unread, or a reply on a failure path.
func unvalidatedLine(message string) string {
	return `printf '%s\n' '` + message + `'`
}

// TestAppServerFixturesMatchSchema validates the replies the contract tests'
// fakes give, and fails for a schema entry no fixture covers.
func TestAppServerFixturesMatchSchema(t *testing.T) {
	fixtures := []jsonkeys.Fixture{
		{Def: "initialize_result", Values: []string{fmt.Sprintf(codextest.RunningHelloFormat, "0.177.3")}},
		{Def: "thread_read_result", Values: []string{readUnnamed, readNamed}},
		{Def: "thread_list_result", Values: []string{listedPage}},
		{Def: "auth_status_result", Values: []string{fmt.Sprintf(codextest.RunningAuthStatusFormat, "fixture-access")}},
		{Def: "account_read_result", Values: []string{
			accountReadResult(fixtureAccount), string(adoptionAnswer("fixture-user", fixtureAccount)),
			managedPrincipal, managedSignedOutAccount,
		}},
		{Def: "rate_limits_read_result", Values: []string{
			`{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + `,"secondary":` + officialQuotaFiveHour + `},"rateLimitsByLimitId":{"metadata":{}}}`,
			`{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + `,"rateLimitReachedType":"workspace_owner_credits_depleted","credits":` + officialQuotaCredits + `}}`,
			`{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + `,"rateLimitReachedType":null,"credits":null}}`,
		}},
		{Def: "rate_limit_credits", Values: []string{officialQuotaCredits}},
		{Def: "rate_limit_window", Values: []string{officialQuotaFiveHour, officialQuotaSevenDay}},
		{Def: "account_session_list_result", Values: []string{managedSession("managed", "fixture-user", "fixture-workspace"), managedSignedOutSessions}},
	}
	for _, def := range slices.Sorted(maps.Keys(scriptReplies)) {
		fixtures = append(fixtures, jsonkeys.Fixture{Def: def, Values: scriptReplies[def]})
	}
	jsonkeys.CheckUpstreamFixtures(t, appServerSchema, fixtures, validateAppServer)
}
