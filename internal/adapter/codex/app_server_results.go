package codex

import (
	"encoding/json"
	"encoding/json/jsontext"
)

// The App Server results and notifications kae decodes, one type per reader.
// testdata/app-server.schema.json documents the same keys for upstream's
// shape, and TestAppServerSchemaMatchesDecodeTypes keeps the two in step. Each
// Other collects the members kae does not read, so a reader can refuse a case
// or snake-case alias.

// initializeResult is what the browser apply reads of an initialize result.
type initializeResult struct {
	UserAgent string           `json:"userAgent"`
	Other     quotaJSONMembers `json:",embed"`
}

// signedInAccount is an account/read result naming a ChatGPT login
// (ParseOfficialQuotaPrincipal).
type signedInAccount struct {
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

// signedOutAccount is an account/read result read for an explicit
// logged-out reply (managedLoginRequired, ownedLoginStartsEmpty).
type signedOutAccount struct {
	Account            jsontext.Value   `json:"account"`
	User               jsontext.Value   `json:"userId"`
	RequiresOpenAIAuth jsontext.Value   `json:"requiresOpenaiAuth"`
	WorkspaceRouting   jsontext.Value   `json:"workspaceRouting"`
	Other              quotaJSONMembers `json:",embed"`
}

// daemonAccount is an account/read result as the resident daemon probe reads
// it with encoding/json (ParseDaemonAccount).
type daemonAccount struct {
	Account            json.RawMessage `json:"account"`
	RequiresOpenaiAuth json.RawMessage `json:"requiresOpenaiAuth"`
	WorkspaceRouting   json.RawMessage `json:"workspaceRouting"`
}

// daemonRouting is daemonAccount's workspaceRouting.
type daemonRouting struct {
	ChatGPTAccountID string `json:"chatgptAccountId"`
}

// rateLimitsResult is an account/rateLimits/read result (ParseOfficialQuota).
type rateLimitsResult struct {
	AccountID string         `json:"accountId"`
	Ordinary  jsontext.Value `json:"ordinaryUsageAllowed"`
	Limits    *struct {
		Primary     jsontext.Value   `json:"primary"`
		Secondary   jsontext.Value   `json:"secondary"`
		ReachedType jsontext.Value   `json:"rateLimitReachedType"`
		Credits     jsontext.Value   `json:"credits"`
		Other       quotaJSONMembers `json:",embed"`
	} `json:"rateLimits"`
	Other quotaJSONMembers `json:",embed"`
}

// rateLimitWindow is one of rateLimitsResult's windows
// (decodeOfficialQuotaWindow).
type rateLimitWindow struct {
	UsedPercent jsontext.Value   `json:"usedPercent"`
	Minutes     jsontext.Value   `json:"windowDurationMins"`
	ResetsAt    jsontext.Value   `json:"resetsAt"`
	Other       quotaJSONMembers `json:",embed"`
}

// rateLimitCredits is rateLimitsResult's credits (decodeCreditsAvailable).
// kae does not read balance.
type rateLimitCredits struct {
	HasCredits jsontext.Value   `json:"hasCredits"`
	Unlimited  jsontext.Value   `json:"unlimited"`
	Other      quotaJSONMembers `json:",embed"`
}

// configResult is a config/read result (officialCodexUsesFileStore).
type configResult struct {
	Config struct {
		Store   string           `json:"cli_auth_credentials_store"`
		Backend string           `json:"chatgpt_base_url"`
		Other   quotaJSONMembers `json:",embed"`
	} `json:"config"`
	Other quotaJSONMembers `json:",embed"`
}

// accountSessions is an accountSession/list result (readCachedManagedSession).
type accountSessions struct {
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

// authStatus is a getAuthStatus result (managedAuthStatusConfirms).
type authStatus struct {
	Mode     string           `json:"authMethod"`
	Token    jsontext.Value   `json:"authToken"`
	Required bool             `json:"requiresOpenaiAuth"`
	Other    quotaJSONMembers `json:",embed"`
}

// loginChallenge is an account/login/start result.
type loginChallenge struct {
	Type            string           `json:"type"`
	LoginID         string           `json:"loginId"`
	AuthURL         string           `json:"authUrl"`
	VerificationURL string           `json:"verificationUrl"`
	UserCode        string           `json:"userCode"`
	Other           quotaJSONMembers `json:",embed"`
}

// loginCompletion is an account/login/completed notification's params
// (ownedLoginCompleted).
type loginCompletion struct {
	LoginID string           `json:"loginId"`
	Success bool             `json:"success"`
	Error   jsontext.Value   `json:"error"`
	Other   quotaJSONMembers `json:",embed"`
}
