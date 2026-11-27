package codex

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type browserLoginError struct{}

func (browserLoginError) Error() string { return "Codex browser login could not be verified" }

var errBrowserLogin browserLoginError

// VerifyBrowserLogin verifies a login approved in the browser using an owned
// App Server. The caller provides an empty private home, a confined complete
// environment, a deadline, and a browser opener.
func VerifyBrowserLogin(ctx context.Context, binary, workdir string, env []string, openBrowser func(context.Context, string) error) (OfficialQuotaPrincipal, error) {
	if openBrowser == nil || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	args := []string{
		"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false",
		"-c", `cli_auth_credentials_store="file"`, "-c", "features.secret_auth_storage=false",
	}
	var principal OfficialQuotaPrincipal
	err := withOwnedCodexWire(ctx, binary, workdir, env, args, func(wire *officialQuotaWire) error {
		var err error
		principal, err = exchangeBrowserLogin(ctx, wire, openBrowser)
		return err
	})
	if err != nil || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	return principal, nil
}

// BrowserCredentialMatches checks the private file written by an owned browser
// login process against its verified RPC principal. It performs no provider IO.
func (ad Codex) BrowserCredentialMatches(payload []byte, expected OfficialQuotaPrincipal, now time.Time) bool {
	var document struct {
		APIKey string `json:"OPENAI_API_KEY"`
		Tokens struct {
			RefreshToken string           `json:"refresh_token"`
			Other        quotaJSONMembers `json:",embed"`
		} `json:"tokens"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(payload, &document) != nil || document.APIKey != "" ||
		document.Other.hasAlias("OPENAI_API_KEY", "tokens") || document.Tokens.Other.hasAlias("refresh_token") ||
		document.Tokens.RefreshToken == "" || strings.ContainsFunc(document.Tokens.RefreshToken, invalidUsageHeaderRune) {
		return false
	}
	principal, ok := ad.CapturedQuotaPrincipal(payload)
	return ok && expected.Same(principal) && !ad.HasExpiredQuotaCapture(payload, now)
}

func exchangeBrowserLogin(ctx context.Context, wire *officialQuotaWire, openBrowser func(context.Context, string) error) (OfficialQuotaPrincipal, error) {
	if _, err := wire.call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_browser_login","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	config, err := wire.call(2, `{"method":"initialized"}`, `{"id":2,"method":"config/read","params":{"includeLayers":false}}`)
	if err != nil || !browserLoginUsesOfficialFileStore(config) || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	before, err := wire.call(3, `{"id":3,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil || !browserLoginStartsEmpty(before) || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	if !browserLoginCallbackAvailable(ctx) {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	result, err := wire.call(4, `{"id":4,"method":"account/login/start","params":{"type":"chatgpt"}}`)
	var started struct {
		Type    string           `json:"type"`
		LoginID string           `json:"loginId"`
		AuthURL string           `json:"authUrl"`
		Other   quotaJSONMembers `json:",embed"`
	}
	if err != nil || json.Unmarshal(result, &started) != nil || started.Type != authModeChatGPT ||
		started.LoginID == "" || started.Other.hasAlias("type", "loginId", "login_id", "authUrl", "auth_url") {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	if ctx.Err() != nil || !validBrowserLoginURL(started.AuthURL) || openBrowser(ctx, started.AuthURL) != nil {
		// Cancellation is best effort. The owned runner terminates and reaps
		// the App Server even when the child stops consuming requests.
		encodedID, err := json.Marshal(started.LoginID)
		if err == nil {
			_ = wire.send(`{"id":6,"method":"account/login/cancel","params":{"loginId":` + string(encodedID) + `}}`)
		}
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	if ctx.Err() != nil || !browserLoginCompleted(wire, started.LoginID) || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	after, err := wire.call(5, `{"id":5,"method":"account/read","params":{"refreshToken":false}}`)
	principal, ok := (Codex{}).ParseOfficialQuotaPrincipal(after)
	if err != nil || !ok || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	return principal, nil
}

// Codex may send a cancellation request when its fixed default port is
// occupied. Probe by binding, without sending traffic to the existing listener.
var browserLoginCallbackAvailable = func(ctx context.Context) bool {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", "127.0.0.1:1455")
	return err == nil && listener.Close() == nil
}

func browserLoginUsesOfficialFileStore(result jsontext.Value) bool {
	var response struct {
		Config struct {
			Store   string           `json:"cli_auth_credentials_store"`
			Backend string           `json:"chatgpt_base_url"`
			Other   quotaJSONMembers `json:",embed"`
		} `json:"config"`
		Other quotaJSONMembers `json:",embed"`
	}
	return json.Unmarshal(result, &response) == nil &&
		response.Config.Store == "file" && response.Config.Backend == officialQuotaOrigin+"/backend-api/" &&
		!response.Other.hasAlias("config") && !response.Config.Other.hasAlias("cli_auth_credentials_store", "chatgpt_base_url")
}

func browserLoginStartsEmpty(result jsontext.Value) bool {
	var before struct {
		Account jsontext.Value   `json:"account"`
		User    jsontext.Value   `json:"userId"`
		Routing jsontext.Value   `json:"workspaceRouting"`
		Other   quotaJSONMembers `json:",embed"`
	}
	return json.Unmarshal(result, &before) == nil && before.Account.Kind() == 'n' &&
		(len(before.User) == 0 || before.User.Kind() == 'n') &&
		(len(before.Routing) == 0 || before.Routing.Kind() == 'n') &&
		!before.Other.hasAlias("account", "userId", "user_id", "workspaceRouting", "workspace_routing")
}

func browserLoginCompleted(wire *officialQuotaWire, expectedID string) bool {
	for {
		frame, err := wire.nextFrame()
		if err != nil {
			return false
		}
		fields, method, err := officialCodexFrame(frame)
		if err != nil || method == "" {
			return false
		}
		if method != "account/login/completed" {
			continue
		}
		var completion struct {
			LoginID string           `json:"loginId"`
			Success bool             `json:"success"`
			Error   jsontext.Value   `json:"error"`
			Other   quotaJSONMembers `json:",embed"`
		}
		if json.Unmarshal(fields["params"], &completion) != nil ||
			completion.Other.hasAlias("loginId", "login_id", "success", "error") {
			return false
		}
		if completion.LoginID == expectedID {
			return completion.Success && completion.Error.Kind() == 'n'
		}
	}
}

func validBrowserLoginURL(raw string) bool {
	auth, err := url.Parse(raw)
	if err != nil || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) ||
		auth.Scheme != "https" || (auth.Host != "auth.openai.com" && auth.Host != "chatgpt.com") ||
		auth.User != nil || auth.Fragment != "" || auth.EscapedPath() != "/oauth/authorize" {
		return false
	}
	query, err := url.ParseQuery(auth.RawQuery)
	redirects := query["redirect_uri"]
	if err != nil || len(redirects) != 1 {
		return false
	}
	callback, err := url.Parse(redirects[0])
	if err != nil || callback.Scheme != "http" || callback.User != nil || callback.Fragment != "" ||
		callback.RawQuery != "" || callback.ForceQuery || callback.EscapedPath() != "/auth/callback" {
		return false
	}
	host := callback.Hostname()
	port, err := strconv.ParseUint(callback.Port(), 10, 16)
	return err == nil && port > 0 && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}
