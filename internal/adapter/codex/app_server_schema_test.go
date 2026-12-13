package codex

import (
	"fmt"
	"regexp"
	"slices"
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

// The replies each fake App Server script prints, one value per printf line;
// TestAppServerFixturesMatchSchema holds the counts to the scripts.
var (
	quotaScriptReplies = []jsonkeys.Fixture{
		{Def: "initialize_result", Values: []string{quotaInitializeResult}},
		{Def: "account_read_result", Values: []string{quotaTrialAccount, quotaSwitchedAccount, quotaTrialAccount, quotaExtraResult}},
		{Def: "rate_limits_read_result", Values: []string{quotaTrialDenied, quotaTrialLimits}},
	}
	// quotaScriptUnread counts the script's notifications kae skips unread:
	// account/updated.
	quotaScriptUnread  = 1
	loginScriptReplies = []jsonkeys.Fixture{
		{Def: "initialize_result", Values: []string{loginInitializeResult}},
		{Def: "config_read_result", Values: []string{loginConfigKeyring, loginConfigFile}},
		{Def: "account_read_result", Values: []string{loginAccountOccupied, loginAccountEmpty, loginAccountNoWorkspace, loginAccount}},
		{Def: "login_start_result", Values: []string{
			fmt.Sprintf(loginDeviceCodeFormat, "https://auth.openai.com/codex/device", "ABCD-1234"), loginStartForeignURL, loginStart,
		}},
		{Def: "login_completed_params", Values: []string{loginOtherSucceeded, loginFailed, loginFailed, loginOtherFailed, loginSucceeded}},
	}
)

// scriptReplyLine is a script line that prints a JSON reply.
var scriptReplyLine = regexp.MustCompile(`printf (?:'%s\\n' )?'\{`)

func replyCount(fixtures []jsonkeys.Fixture) int {
	count := 0
	for _, set := range fixtures {
		count += len(set.Values)
	}
	return count
}

// TestAppServerFixturesMatchSchema validates the replies the contract tests'
// fakes give, every reply the fake App Server scripts print included, and
// fails for a schema entry no fixture covers. Only internal/cmd's resident
// browser test fakes getAuthStatus, and validates it there.
func TestAppServerFixturesMatchSchema(t *testing.T) {
	for _, script := range []struct {
		name    string
		text    string
		replies int
	}{
		{"officialQuotaFixture", officialQuotaFixture, replyCount(quotaScriptReplies) + quotaScriptUnread},
		{"browserLoginFixture", browserLoginFixture, replyCount(loginScriptReplies)},
	} {
		if lines := len(scriptReplyLine.FindAllStringIndex(script.text, -1)); lines != script.replies {
			t.Errorf("%s prints %d replies; its table lists %d", script.name, lines, script.replies)
		}
	}
	fixtures := append(slices.Clone(quotaScriptReplies), loginScriptReplies...)
	fixtures = append(fixtures,
		jsonkeys.Fixture{Def: "account_read_result", Values: []string{
			accountReadResult(fixtureAccount), string(adoptionAnswer("fixture-user", fixtureAccount)),
			managedPrincipal, managedSignedOutAccount,
		}},
		jsonkeys.Fixture{Def: "rate_limits_read_result", Values: []string{
			`{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + `,"secondary":` + officialQuotaFiveHour + `},"rateLimitsByLimitId":{"metadata":{}}}`,
		}},
		jsonkeys.Fixture{Def: "rate_limit_window", Values: []string{officialQuotaFiveHour, officialQuotaSevenDay}},
		jsonkeys.Fixture{Def: "account_session_list_result", Values: []string{managedSession("managed", "fixture-user", "fixture-workspace"), managedSignedOutSessions}},
	)
	jsonkeys.CheckUpstreamFixtures(t, appServerSchema, fixtures, map[string]string{
		"auth_status_result": "../../cmd/relogin_codex_resident_browser_test.go",
	}, validateAppServer)
}
