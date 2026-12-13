package codex

import (
	"fmt"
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
		"initialize_result": {jsonkeys.Src[initializeResult]()},
		"account_read_result": {
			jsonkeys.Src[signedInAccount](), jsonkeys.Src[signedOutAccount](),
			jsonkeys.Src[daemonAccount](), jsonkeys.SrcAt[daemonRouting]("workspaceRouting"),
		},
		"rate_limits_read_result":     {jsonkeys.Src[rateLimitsResult]()},
		"rate_limit_window":           {jsonkeys.Src[rateLimitWindow]()},
		"config_read_result":          {jsonkeys.Src[configResult]()},
		"account_session_list_result": {jsonkeys.Src[accountSessions]()},
		"auth_status_result":          {jsonkeys.Src[authStatus]()},
		"login_start_result":          {jsonkeys.Src[loginChallenge]()},
		"login_completed_params":      {jsonkeys.Src[loginCompletion]()},
	})
}

// Only internal/cmd's resident browser tests fake the running server's
// initialize userAgent and getAuthStatus replies
// (relogin_codex_resident_browser_test.go); these are copies of those replies.
const (
	applyInitializeResult = `{"userAgent":"kagikae-terminal/0.172.0 (fixture)"}`
	applyAuthStatus       = `{"authMethod":"chatgpt","authToken":"fixture-access","requiresOpenaiAuth":true}`
)

// TestAppServerFixturesMatchSchema validates the replies the contract tests'
// fakes give, including every reply the fake App Server scripts print, and
// fails for a schema entry no fixture covers.
func TestAppServerFixturesMatchSchema(t *testing.T) {
	jsonkeys.CheckUpstreamFixtures(t, appServerSchema, []jsonkeys.Fixtures{
		{Def: "initialize_result", Values: []string{quotaInitializeResult, loginInitializeResult, applyInitializeResult}},
		{Def: "auth_status_result", Values: []string{applyAuthStatus}},
		{Def: "account_read_result", Values: []string{
			accountReadResult(fixtureAccount), string(adoptionAnswer("fixture-user", fixtureAccount)),
			managedPrincipal, managedSignedOutAccount,
			quotaTrialAccount, quotaSwitchedAccount, quotaExtraResult,
			loginAccountOccupied, loginAccountEmpty, loginAccountNoWorkspace, loginAccount,
		}},
		{Def: "rate_limits_read_result", Values: []string{
			quotaTrialLimits, quotaTrialDenied,
			`{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + `,"secondary":` + officialQuotaFiveHour + `},"rateLimitsByLimitId":{"metadata":{}}}`,
		}},
		{Def: "rate_limit_window", Values: []string{officialQuotaFiveHour, officialQuotaSevenDay}},
		{Def: "config_read_result", Values: []string{loginConfigKeyring, loginConfigFile}},
		{Def: "account_session_list_result", Values: []string{managedSession("managed", "fixture-user", "fixture-workspace"), managedSignedOutSessions}},
		{Def: "login_start_result", Values: []string{
			fmt.Sprintf(loginDeviceCodeStart, "https://auth.openai.com/codex/device", "ABCD-1234"), loginStartForeignURL, loginStart,
		}},
		{Def: "login_completed_params", Values: []string{loginOtherSucceeded, loginFailed, loginOtherFailed, loginSucceeded}},
	}, validateAppServer)
}
