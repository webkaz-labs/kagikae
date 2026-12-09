package codex

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"math"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// OfficialQuotaEnv binds the approved canonical login home and omits inherited
// API keys, proxy overrides and other request configuration.
func (Codex) OfficialQuotaEnv(env adapter.Env, home string) ([]string, bool) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(env.Home) {
		return nil, false
	}
	return []string{"HOME=" + env.Home, "CODEX_HOME=" + home, "PATH=" + env.Getenv("PATH")}, true
}

// OfficialQuotaCaptureMatches compares a trusted capture's coherent user and
// workspace claims with the identity supplied by the caller.
func (ad Codex) OfficialQuotaCaptureMatches(payload []byte, user, workspace adapter.ResidentAccount) (coherent, matches bool) {
	captured, ok := ad.CapturedQuotaPrincipal(payload)
	return ok, captured.Same(OfficialQuotaPrincipal{User: user, Workspace: workspace})
}

// CapturedQuotaPrincipal extracts the coherent user and workspace claims of a
// trusted saved Codex credential.
func (Codex) CapturedQuotaPrincipal(payload []byte) (OfficialQuotaPrincipal, bool) {
	login, ok := parseQuotaLogin(payload)
	if !ok {
		return OfficialQuotaPrincipal{}, false
	}
	user, userOK := adapter.NewResidentAccount(login.owner.ChatGPTUserID)
	workspace, workspaceOK := adapter.NewResidentAccount(login.owner.AccountID)
	return OfficialQuotaPrincipal{User: user, Workspace: workspace}, userOK && workspaceOK
}

// OfficialQuotaPrincipal reads the account/read identity that brackets an
// explicit quota read. These opaque keys never enter a report.
type OfficialQuotaPrincipal struct {
	User, Workspace adapter.ResidentAccount
}

func (p OfficialQuotaPrincipal) Same(other OfficialQuotaPrincipal) bool {
	return p.User.Same(other.User) && p.Workspace.Same(other.Workspace)
}

func (Codex) ParseOfficialQuotaPrincipal(result []byte) (OfficialQuotaPrincipal, bool) {
	var doc struct {
		Account *struct {
			Type  string           `json:"type"`
			Other quotaJSONMembers `json:",embed"`
		} `json:"account"`
		User    string `json:"userId"`
		Routing *struct {
			Workspace string           `json:"chatgptAccountId"`
			Origin    string           `json:"backendOrigin"`
			Other     quotaJSONMembers `json:",embed"`
		} `json:"workspaceRouting"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(result, &doc) != nil || doc.Account == nil || doc.Routing == nil ||
		doc.Account.Type != authModeChatGPT || doc.Routing.Origin != officialQuotaOrigin ||
		doc.Other.hasAlias("account", "userId", "user_id", "workspaceRouting", "workspace_routing") ||
		doc.Account.Other.hasAlias("type") ||
		doc.Routing.Other.hasAlias("chatgptAccountId", "chatgpt_account_id", "backendOrigin", "backend_origin") {
		return OfficialQuotaPrincipal{}, false
	}
	user, userOK := adapter.NewResidentAccount(doc.User)
	workspace, workspaceOK := adapter.NewResidentAccount(doc.Routing.Workspace)
	return OfficialQuotaPrincipal{User: user, Workspace: workspace}, userOK && workspaceOK
}

// OrdinaryUsage is the App Server's ordinaryUsageAllowed from a verified
// read. Codex 0.175.0 filters it to the active account; Unknown covers an
// absent field, null, another JSON type and older servers. Neither value says
// which windows apply to the account.
type OrdinaryUsage uint8

const (
	OrdinaryUsageUnknown OrdinaryUsage = iota
	OrdinaryUsageAllowed
	OrdinaryUsageDenied
)

// OfficialQuota is one verified account/rateLimits/read result.
type OfficialQuota struct {
	Windows       []usagelimit.Window
	OrdinaryUsage OrdinaryUsage
}

// ParseOfficialQuota converts the single-bucket rateLimits in the official
// account/rateLimits/read result. The caller must establish user attribution
// and freshness separately because the result carries only a workspace key.
func (Codex) ParseOfficialQuota(result []byte, expectedWorkspace adapter.ResidentAccount) (OfficialQuota, bool) {
	var doc struct {
		AccountID string         `json:"accountId"`
		Ordinary  jsontext.Value `json:"ordinaryUsageAllowed"`
		Limits    *struct {
			Primary   jsontext.Value   `json:"primary"`
			Secondary jsontext.Value   `json:"secondary"`
			Other     quotaJSONMembers `json:",embed"`
		} `json:"rateLimits"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(result, &doc) != nil || doc.Limits == nil ||
		doc.Other.hasAlias("accountId", "account_id", "rateLimits", "rate_limits", "ordinaryUsageAllowed", "ordinary_usage_allowed") ||
		doc.Limits.Other.hasAlias("primary", "secondary") {
		return OfficialQuota{}, false
	}
	workspace, _ := adapter.NewResidentAccount(doc.AccountID)
	if !workspace.Same(expectedWorkspace) {
		return OfficialQuota{}, false
	}
	primary, primaryUnambiguous := decodeOfficialQuotaWindow(doc.Limits.Primary)
	secondary, secondaryUnambiguous := decodeOfficialQuotaWindow(doc.Limits.Secondary)
	if !primaryUnambiguous || !secondaryUnambiguous {
		return OfficialQuota{}, false
	}
	windows, ok := windowsFromPair(primary, secondary, time.Time{})
	if !ok {
		return OfficialQuota{}, false
	}
	quota := OfficialQuota{Windows: usagelimit.Normalize(windows)}
	switch doc.Ordinary.Kind() {
	case jsontext.KindFalse:
		quota.OrdinaryUsage = OrdinaryUsageDenied
	case jsontext.KindTrue:
		quota.OrdinaryUsage = OrdinaryUsageAllowed
	}
	return quota, len(quota.Windows) != 0 || quota.OrdinaryUsage != OrdinaryUsageUnknown
}

const (
	maxOfficialQuotaMinutes = math.MaxInt64 / int64(time.Minute)
	maxOfficialQuotaReset   = 253_402_300_799 // 9999-12-31T23:59:59Z
)

// Invalid measurements leave the other window eligible. Ambiguous field names
// invalidate the response.
func decodeOfficialQuotaWindow(value jsontext.Value) (window *rateWindow, unambiguous bool) {
	var doc struct {
		UsedPercent jsontext.Value   `json:"usedPercent"`
		Minutes     jsontext.Value   `json:"windowDurationMins"`
		ResetsAt    jsontext.Value   `json:"resetsAt"`
		Other       quotaJSONMembers `json:",embed"`
	}
	if value.Kind() != '{' || json.Unmarshal(value, &doc) != nil {
		return nil, true
	}
	if doc.Other.hasAlias("usedPercent", "used_percent", "windowDurationMins", "window_duration_mins", "resetsAt", "resets_at") {
		return nil, false
	}
	var used *int32
	var minutes int64
	if json.Unmarshal(doc.UsedPercent, &used) != nil || used == nil ||
		json.Unmarshal(doc.Minutes, &minutes) != nil || minutes <= 0 || minutes > maxOfficialQuotaMinutes {
		return nil, true
	}
	var reset int64
	if len(doc.ResetsAt) != 0 && doc.ResetsAt.Kind() != 'n' {
		if json.Unmarshal(doc.ResetsAt, &reset) != nil || reset <= 0 || reset > maxOfficialQuotaReset {
			return nil, true
		}
	}
	return &rateWindow{
		UsedPercent:   []byte(doc.UsedPercent),
		WindowMinutes: int(minutes),
		ResetsAt:      float64(reset),
	}, true
}

// managedLoginRequired recognizes an explicit logged-out reply from an
// account/read request to a verified managed server.
func (Codex) managedLoginRequired(result []byte) bool {
	var doc struct {
		Account            jsontext.Value   `json:"account"`
		User               jsontext.Value   `json:"userId"`
		RequiresOpenAIAuth jsontext.Value   `json:"requiresOpenaiAuth"`
		WorkspaceRouting   jsontext.Value   `json:"workspaceRouting"`
		Other              quotaJSONMembers `json:",embed"`
	}
	return json.Unmarshal(result, &doc) == nil && string(doc.Account) == "null" &&
		(len(doc.User) == 0 || doc.User.Kind() == 'n') &&
		noAccount([]byte(doc.WorkspaceRouting), []byte(doc.RequiresOpenAIAuth)) &&
		!doc.Other.hasAlias("account", "userId", "user_id", "requiresOpenaiAuth", "requires_openai_auth", "workspaceRouting", "workspace_routing")
}
