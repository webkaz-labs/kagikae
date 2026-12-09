package codex

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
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
	var denied error
	preflight := func(ctx context.Context) bool {
		if !browserLoginCallbackAvailable(ctx) {
			return false
		}
		denied = adapter.CheckBrowserLoginAuthorization(ctx)
		return denied == nil
	}
	principal, err := verifyOwnedLogin(ctx, binary, workdir, env, authModeChatGPT, preflight, func(ctx context.Context, challenge loginChallenge) error {
		if !validBrowserLoginURL(challenge.AuthURL) {
			return errBrowserLogin
		}
		return openBrowser(ctx, challenge.AuthURL)
	})
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return OfficialQuotaPrincipal{}, err
	}
	if denied != nil {
		return OfficialQuotaPrincipal{}, denied
	}
	if err != nil {
		return OfficialQuotaPrincipal{}, errBrowserLogin
	}
	return principal, nil
}

const (
	deviceCodeLoginType       = "chatgptDeviceCode"
	deviceCodeVerificationURL = "https://auth.openai.com/codex/device"
)

var deviceCodePattern = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4,5}$`)

type deviceCodeLoginError struct{}

func (deviceCodeLoginError) Error() string { return "Codex device-code login could not be verified" }

var errDeviceCodeLogin deviceCodeLoginError

// VerifyDeviceCodeLogin presents a device challenge from an owned App Server
// and verifies its completion. The caller supplies a private empty home,
// a confined environment, a deadline, and a terminal-only presenter.
func VerifyDeviceCodeLogin(ctx context.Context, binary, workdir string, env []string, present func(context.Context, string, string) error) (OfficialQuotaPrincipal, error) {
	if present == nil || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errDeviceCodeLogin
	}
	principal, err := verifyOwnedLogin(ctx, binary, workdir, env, deviceCodeLoginType, nil, func(ctx context.Context, challenge loginChallenge) error {
		if challenge.VerificationURL != deviceCodeVerificationURL || !deviceCodePattern.MatchString(challenge.UserCode) {
			return errDeviceCodeLogin
		}
		return present(ctx, challenge.VerificationURL, challenge.UserCode)
	})
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return OfficialQuotaPrincipal{}, err
	}
	if err != nil {
		return OfficialQuotaPrincipal{}, errDeviceCodeLogin
	}
	return principal, nil
}

type loginChallenge struct {
	Type            string           `json:"type"`
	LoginID         string           `json:"loginId"`
	AuthURL         string           `json:"authUrl"`
	VerificationURL string           `json:"verificationUrl"`
	UserCode        string           `json:"userCode"`
	Other           quotaJSONMembers `json:",embed"`
}

func verifyOwnedLogin(ctx context.Context, binary, workdir string, env []string, loginType string, preflight func(context.Context) bool, present func(context.Context, loginChallenge) error) (OfficialQuotaPrincipal, error) {
	args := []string{
		"app-server", "--listen", "stdio://", "-c", officialQuotaBackend, "-c", "analytics.enabled=false",
		"-c", `cli_auth_credentials_store="file"`, "-c", "features.secret_auth_storage=false",
	}
	var principal OfficialQuotaPrincipal
	err := runner.RunOwnedStdioGroup(ctx, binary, workdir, env, args, ownedCodexWireExchange(func(wire *officialQuotaWire) error {
		var err error
		principal, err = exchangeOwnedLogin(runner.WithOwnedLoginGroup(ctx, wire.processGroup), wire, loginType, preflight, present)
		return err
	}))
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return OfficialQuotaPrincipal{}, err
	}
	if err != nil || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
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

func exchangeOwnedLogin(ctx context.Context, wire *officialQuotaWire, loginType string, preflight func(context.Context) bool, present func(context.Context, loginChallenge) error) (OfficialQuotaPrincipal, error) {
	if _, err := wire.call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_browser_login","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`); err != nil {
		return OfficialQuotaPrincipal{}, err
	}
	config, err := wire.call(2, `{"method":"initialized"}`, `{"id":2,"method":"config/read","params":{"includeLayers":false}}`)
	if err != nil || !officialCodexUsesFileStore(config) || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
	}
	before, err := wire.call(3, `{"id":3,"method":"account/read","params":{"refreshToken":false}}`)
	if err != nil || !ownedLoginStartsEmpty(before) || ctx.Err() != nil || (preflight != nil && !preflight(ctx)) {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
	}
	result, err := wire.call(4, `{"id":4,"method":"account/login/start","params":{"type":"`+loginType+`"}}`)
	var started loginChallenge
	if err != nil || json.Unmarshal(result, &started) != nil || started.Type != loginType ||
		len(started.LoginID) == 0 || len(started.LoginID) > 128 ||
		started.Other.hasAlias("type", "loginId", "login_id", "authUrl", "auth_url", "verificationUrl", "verification_url", "userCode", "user_code") {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
	}
	if ctx.Err() != nil || present(ctx, started) != nil {
		// The owned runner terminates and reaps the process on failure.
		encodedID, err := json.Marshal(started.LoginID)
		if err == nil {
			_ = wire.send(`{"id":6,"method":"account/login/cancel","params":{"loginId":` + string(encodedID) + `}}`)
		}
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
	}
	completed := ctx.Err() == nil && ownedLoginCompleted(wire, started.LoginID)
	adapter.NotifyBrowserLoginWaitFinished(ctx)
	if !completed || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
	}
	after, err := wire.call(5, `{"id":5,"method":"account/read","params":{"refreshToken":false}}`)
	principal, ok := (Codex{}).ParseOfficialQuotaPrincipal(after)
	if err != nil || !ok || ctx.Err() != nil {
		return OfficialQuotaPrincipal{}, errOfficialCodexQuota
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

func officialCodexUsesFileStore(result jsontext.Value) bool {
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

func ownedLoginStartsEmpty(result jsontext.Value) bool {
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

func ownedLoginCompleted(wire *officialQuotaWire, expectedID string) bool {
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
