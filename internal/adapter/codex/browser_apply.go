package codex

import (
	"context"
	"crypto/subtle"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"regexp"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

type managedBrowserApplyUnsupported struct{}

func (managedBrowserApplyUnsupported) Error() string {
	return "running Codex does not support verified browser reauthentication"
}

var ErrManagedCodexBrowserApplyUnsupported managedBrowserApplyUnsupported

var managedBrowserBuild = regexp.MustCompile(`^(?:kagikae-terminal|codex_cli_rs)/[0-9]+\.[0-9]+\.[0-9]+$`)

type managedBrowserApplyUnconfirmed struct{}

func (managedBrowserApplyUnconfirmed) Error() string {
	return "running Codex browser reauthentication was not confirmed"
}

// ManagedBrowserReplacement keeps the existing owner on a distinct, verified
// browser credential. The caller must bind both inputs to its private store.
func (ad Codex) ManagedBrowserReplacement(before, staged []byte, expected OfficialQuotaPrincipal, now time.Time) ([]byte, bool) {
	current, validCurrent := parseQuotaLogin(before)
	next, validNext := parseQuotaLogin(staged)
	principal, _ := ad.CapturedQuotaPrincipal(before)
	if !validCurrent || !validNext || !expected.Same(principal) || current.bearer == next.bearer ||
		!ad.BrowserCredentialMatches(staged, expected, now) ||
		ad.CompareManagedLoginGrants(before, staged) != ManagedLoginGrantIndependent {
		return nil, false
	}
	const ownerPath = "/tokens/login_owner_id"
	owner, found, err := patch.GetPointer(before, ownerPath)
	if err != nil || !found {
		return nil, false
	}
	replacement, err := patch.SetPointer(staged, ownerPath, owner)
	if err != nil || !ad.ManagedLoginRefreshed(before, replacement, expected, now) {
		return nil, false
	}
	return replacement, true
}

// ApplyRunningManagedCodexBrowserLogin uses a caller-verified private socket.
// The commit callback must compare the expected credential and use the native
// write lock. The credential-bearing response is compared here in memory only.
func ApplyRunningManagedCodexBrowserLogin(ctx context.Context, dial wsrpc.Dialer, socket string, before, replacement []byte, commit func() error) error {
	prior, priorOK := parseQuotaLogin(before)
	next, nextOK := parseQuotaLogin(replacement)
	owner := readManagedLoginRevision(before).grant
	if dial == nil || commit == nil || ctx.Err() != nil || !priorOK || !nextOK ||
		prior.bearer == next.bearer || prior.owner != next.owner || !owner.Same(readManagedLoginRevision(replacement).grant) {
		return managedBrowserApplyUnconfirmed{}
	}
	unsupported := false
	var commitErr error
	_, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		result, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"codex-backend","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`)
		if err != nil {
			return err
		}
		var hello struct {
			UserAgent string           `json:"userAgent"`
			Other     quotaJSONMembers `json:",embed"`
		}
		if json.Unmarshal(result, &hello) != nil || hello.Other.hasAlias("userAgent", "user_agent") {
			return managedBrowserApplyUnconfirmed{}
		}
		product, _, _ := strings.Cut(hello.UserAgent, " ")
		if !managedBrowserBuild.MatchString(product) {
			return managedBrowserApplyUnconfirmed{}
		}
		_, version, _ := strings.Cut(product, "/")
		if version != "0.172.0" && version != "0.173.0" {
			unsupported = true
			return ErrManagedCodexBrowserApplyUnsupported
		}
		active, err := call(2, `{"method":"initialized"}`, `{"id":2,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`)
		matched, signedOut := managedBrowserOwner(active, owner, prior.owner)
		if err == nil && signedOut {
			unsupported = true
			return ErrManagedCodexBrowserApplyUnsupported
		}
		if err != nil || !matched || ctx.Err() != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		commitErr = commit()
		if commitErr != nil {
			return commitErr
		}
		result, err = call(3, `{"id":3,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":false}}`)
		if err != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		if !managedAuthStatusConfirms(result, next.bearer) {
			if !managedAuthStatusConfirms(result, prior.bearer) && !managedAuthStatusConfirms(result, "") {
				return managedBrowserApplyUnconfirmed{}
			}
			result, err = call(4, `{"id":4,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":true}}`)
			if err != nil || !managedAuthStatusConfirms(result, next.bearer) {
				return managedBrowserApplyUnconfirmed{}
			}
		}
		active, err = call(5, `{"id":5,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`)
		matched, _ = managedBrowserOwner(active, owner, prior.owner)
		if err != nil || !matched || ctx.Err() != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		return nil
	})
	if commitErr != nil {
		return commitErr
	}
	if unsupported && ctx.Err() == nil {
		return ErrManagedCodexBrowserApplyUnsupported
	}
	if err != nil {
		return managedBrowserApplyUnconfirmed{}
	}
	return nil
}

func managedBrowserOwner(result jsontext.Value, owner adapter.ResidentAccount, principal chatGPTIdentity) (matched, signedOut bool) {
	var report struct {
		Active   jsontext.Value `json:"activeSessionId"`
		Sessions []struct {
			ID        string           `json:"sessionId"`
			Active    bool             `json:"isActive"`
			User      string           `json:"userId"`
			Workspace string           `json:"selectedWorkspaceAccountId"`
			Other     quotaJSONMembers `json:",embed"`
		} `json:"sessions"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(result, &report) != nil || report.Sessions == nil ||
		report.Other.hasAlias("activeSessionId", "active_session_id", "sessions") {
		return false, false
	}
	if report.Active.Kind() == 'n' && len(report.Sessions) == 0 {
		return false, true
	}
	var id string
	if json.Unmarshal(report.Active, &id) != nil || len(report.Sessions) != 1 {
		return false, false
	}
	session := report.Sessions[0]
	grant, _ := adapter.NewResidentAccount(id)
	return owner.Same(grant) && session.ID == id && session.Active &&
		session.User == principal.ChatGPTUserID && session.Workspace == principal.AccountID &&
		!session.Other.hasAlias("sessionId", "session_id", "isActive", "is_active", "userId", "user_id",
			"selectedWorkspaceAccountId", "selected_workspace_account_id"), false
}

func managedAuthStatusConfirms(result jsontext.Value, expectedBearer string) bool {
	var status struct {
		Mode     string           `json:"authMethod"`
		Token    jsontext.Value   `json:"authToken"`
		Required bool             `json:"requiresOpenaiAuth"`
		Other    quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(result, &status) != nil || status.Mode != authModeChatGPT || !status.Required ||
		status.Other.hasAlias("authMethod", "auth_method", "authToken", "auth_token", "requiresOpenaiAuth", "requires_openai_auth") {
		return false
	}
	if expectedBearer == "" {
		return status.Token.Kind() == 'n'
	}
	var bearer string
	return status.Token.Kind() == '"' && json.Unmarshal(status.Token, &bearer) == nil &&
		subtle.ConstantTimeCompare([]byte(bearer), []byte(expectedBearer)) == 1
}
