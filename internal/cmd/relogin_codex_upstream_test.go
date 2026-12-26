package cmd

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex/codextest"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// upstreamCodexProvider answers a real codex as the login and model provider would, and
// records the access token of each model request.
type upstreamCodexProvider struct {
	mu          sync.Mutex
	modelTokens []string
	// renewals are the bodies of the renewal requests, which it all rejects.
	renewals []string
	// held keeps the next model request open until its answer is sent: an HTTP status.
	held chan int
}

func (p *upstreamCodexProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	var held chan int
	switch r.URL.Path {
	case "/oauth/token":
		p.renewals = append(p.renewals, string(body))
	case "/v1/responses":
		p.modelTokens = append(p.modelTokens, r.Header.Get("Authorization"))
		held, p.held = p.held, nil
	}
	p.mu.Unlock()
	switch r.URL.Path {
	case "/oauth/token":
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"refresh_token_invalidated","message":"fixture"}}`)
	case "/backend-api/wham/accounts/check":
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"accounts":[{"id":%q,"structure":"workspace","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}],"account_ordering":[%q]}`,
			officialQuotaFixtureWorkspace, officialQuotaFixtureWorkspace)
	case "/v1/responses":
		if held != nil {
			select {
			case status := <-held:
				if status != http.StatusOK {
					w.WriteHeader(status)
					return
				}
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r1\"}}\n\n"+
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"usage\":{\"input_tokens\":1,\"input_tokens_details\":null,\"output_tokens\":1,\"output_tokens_details\":null,\"total_tokens\":2}}}\n\n")
	default:
		http.NotFound(w, r)
	}
}

// hold keeps the next model request open until a status is sent to the result.
func (p *upstreamCodexProvider) hold() chan<- int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held = make(chan int, 1)
	return p.held
}

// renewed reports whether a renewal request carried the refresh token.
func (p *upstreamCodexProvider) renewed(token string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.renewals, func(body string) bool { return strings.Contains(body, token) })
}

// modelRequests is how many model requests came, and the authorization of the last one.
func (p *upstreamCodexProvider) modelRequests() (int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.modelTokens) == 0 {
		return 0, ""
	}
	return len(p.modelTokens), p.modelTokens[len(p.modelTokens)-1]
}

// Run this for a codex release before kae replaces the login of a running one
// (docs/ADAPTERS.md § Verified Upstream Versions). The codex runs in a temporary
// home with fictional logins, and a loopback proxy answers its requests to every host.
func TestUpstreamRunningCodexBrowserApply(t *testing.T) {
	binary := codextest.UpstreamBinary(t)
	for _, tc := range []struct {
		name string
		// named: the approval comes from the named re-login, whose renewal the provider
		// rejects first.
		named bool
		// expired: the login of the server expired and the provider rejected its renewal.
		expired bool
		// foreign: the server holds the login of another user than the file.
		foreign bool
		// ends: the server ends before it can confirm the new login.
		ends bool
		// during: a model request is open while the login is replaced, and gets this
		// HTTP status afterward.
		during int
		// reload: the test itself replaces the file and asks the server to load it, as
		// the apply does, to see what the server holds before and after.
		reload bool
		exit   int
	}{
		{name: "replaced login loads on request", reload: true},
		{name: "saved approval", exit: constants.ExitOK},
		{name: "saved approval for an expired login", expired: true, exit: constants.ExitOK},
		{name: "re-login after a rejected renewal", named: true, exit: constants.ExitOK},
		{name: "request open during the replacement", during: http.StatusOK, exit: constants.ExitOK},
		{name: "request open during the replacement and then rejected", during: http.StatusUnauthorized, exit: constants.ExitOK},
		{name: "server ends before it confirms", ends: true, exit: constants.ExitAuthMissing},
		{name: "server holds another login", foreign: true, exit: constants.ExitAuthMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			app := testApp(t, nil)
			app.Now = time.Now
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			backend := testBackend(t, app)
			now := app.Now()
			expiry := now.Add(time.Hour)
			if tc.expired {
				expiry = now.Add(-time.Minute)
			}
			capture := runningCodexLoginFixture(now.Add(-2*time.Hour), expiry, "saved", "fixture-saved-token")
			if err := backend.Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			before := runningCodexLoginFixture(now.Add(-time.Hour), expiry, stockBrowserFixtureOwner, "fixture-live-token")
			staged := runningCodexLoginFixture(now, now.Add(2*time.Hour), "10000000-0000-4000-8000-000000000002", "fixture-replacement-token")
			_, newAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(2*time.Hour))
			_, oldAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, expiry)
			home := app.codexSharedRunHome("main")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			held := before
			if tc.foreign {
				held = runningCodexLoginFixture(now.Add(-time.Hour), expiry, "10000000-0000-4000-8000-000000000003", "fixture-other-token")
			}
			writeFile(t, target, string(held))
			holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			provider := &upstreamCodexProvider{}
			url, env := codextest.StartProvider(t, provider)
			server := codextest.StartUpstream(ctx, t, binary, home,
				append(env, "CODEX_REFRESH_TOKEN_URL_OVERRIDE="+url+"/oauth/token"),
				"-c", `cli_auth_credentials_store="file"`, "-c", "analytics.enabled=false", "-c", "check_for_update_on_startup=false",
				"-c", `approval_policy="never"`, "-c", `sandbox_mode="read-only"`, "-c", `model="mock-model"`, "-c", `model_provider="mock"`,
				"-c", `model_providers.mock={name="mock",base_url="`+url+`/v1",wire_api="responses",requires_openai_auth=true,request_max_retries=0,stream_max_retries=0,supports_websockets=false}`)

			err := server.Connect(ctx, "kagikae-terminal", func(call codextest.UpstreamCall) error {
				result, err := call("thread/start", fmt.Sprintf(`{"cwd":%q}`, server.Dir))
				var started struct {
					Thread struct {
						ID string `json:"id"`
					} `json:"thread"`
				}
				if err != nil || json.Unmarshal(result, &started) != nil || started.Thread.ID == "" {
					return fmt.Errorf("no thread: %v", err)
				}
				// turn asks the model once in the open conversation and returns the
				// authorization that the request carried.
				turn := func() (string, error) {
					asked, _ := provider.modelRequests()
					if _, err := call("turn/start", fmt.Sprintf(`{"threadId":%q,"input":[{"type":"text","text":"x"}]}`, started.Thread.ID)); err != nil {
						return "", err
					}
					for {
						if count, authorization := provider.modelRequests(); count > asked {
							return authorization, nil
						}
						select {
						case <-ctx.Done():
							return "", ctx.Err()
						case <-time.After(20 * time.Millisecond):
						}
					}
				}
				// finished waits until the conversation has count turns and the last one ended,
				// and refuses any end but completion.
				finished := func(count int) error {
					for {
						result, err := call("thread/read", fmt.Sprintf(`{"threadId":%q,"includeTurns":true}`, started.Thread.ID))
						var read struct {
							Thread struct {
								Turns []struct {
									Status string `json:"status"`
								} `json:"turns"`
							} `json:"thread"`
						}
						if err != nil || json.Unmarshal(result, &read) != nil {
							return fmt.Errorf("unread turns: %v", err)
						}
						if turns := read.Thread.Turns; len(turns) == count && turns[count-1].Status == "completed" {
							return nil
						} else if len(turns) > count || len(turns) == count && turns[count-1].Status != "inProgress" {
							return fmt.Errorf("turns %+v", turns)
						}
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-time.After(20 * time.Millisecond):
						}
					}
				}
				if !tc.expired && !tc.foreign {
					if authorization, err := turn(); err != nil || authorization != "Bearer "+oldAccess {
						return fmt.Errorf("the conversation started with %q: %v", authorization, err)
					}
					if err := finished(1); err != nil {
						return err
					}
				}
				if tc.foreign {
					writeFile(t, target, string(before))
				}
				expected, _ := (codex.Codex{}).CapturedQuotaPrincipal(capture)
				replacement, _ := (codex.Codex{}).ManagedBrowserReplacement(before, staged, expected, app.Now())
				if replacement == nil {
					return errors.New("the approval cannot replace the login")
				}
				if tc.reload {
					writeFile(t, target, string(replacement))
					for _, step := range []struct{ refresh, token string }{{"false", oldAccess}, {"true", newAccess}, {"false", newAccess}} {
						result, err := call("getAuthStatus", `{"includeToken":true,"refreshToken":`+step.refresh+`}`)
						var status struct {
							Token string `json:"authToken"`
						}
						if err != nil || json.Unmarshal(result, &status) != nil || status.Token != step.token {
							return fmt.Errorf("getAuthStatus with refreshToken %s gave %q: %v", step.refresh, status.Token, err)
						}
					}
					if provider.renewed("fixture-live-token") || provider.renewed("fixture-replacement-token") || readFile(t, target) != string(replacement) {
						return errors.New("the reload renewed the login")
					}
					return nil
				}
				if tc.ends {
					app.backendForTest = preservationWriteObserver{Backend: backend, observe: server.Stop}
				}
				route := pointOfficialQuotaFixtureAtSocket(t, home, server.Socket, server.PID, constants.RunConnectionTerminalLocal)
				observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionTerminalLocal, runner.CodexAppServerGeneration(route, server.PID))
				var answer chan<- int
				if tc.during != 0 {
					answer = provider.hold()
					if authorization, err := turn(); err != nil || authorization != "Bearer "+oldAccess {
						return fmt.Errorf("the open request carried %q: %v", authorization, err)
					}
				}
				report, err := applyApprovalToUpstreamCodex(ctx, t, app, tc.named, capture, staged)
				if exitOf(err) != tc.exit {
					return fmt.Errorf("apply: %+v, %v", report, err)
				}
				after := readFile(t, target)
				if tc.foreign {
					if after != string(before) || report.PreservationID != "" {
						return errors.New("the refusal changed the managed login")
					}
					return nil
				}
				_, saved, err := app.preservationStore(backend).Load(ctx, report.PreservationID)
				if err != nil || string(saved) != string(before) {
					return fmt.Errorf("the previous login was not preserved: %v", err)
				}
				if after != string(replacement) {
					return errors.New("the new login is not in the managed store")
				}
				if tc.ends {
					return nil
				}
				if report.Status != constants.ReloginStatusApplied || report.Method != constants.ReloginMethodAppServerReauth {
					return fmt.Errorf("the running server did not confirm the new login: %+v", report)
				}
				if answer != nil {
					answer <- tc.during
					if err := finished(2); err != nil {
						return fmt.Errorf("the request open during the replacement: %w", err)
					}
					if _, authorization := provider.modelRequests(); tc.during != http.StatusOK && authorization != "Bearer "+newAccess {
						return fmt.Errorf("the rejected request was repeated with %q", authorization)
					}
				}
				if authorization, err := turn(); err != nil || authorization != "Bearer "+newAccess {
					return fmt.Errorf("the open conversation went on with %q: %v", authorization, err)
				}
				if provider.renewed("fixture-live-token") != (tc.expired || tc.named) || provider.renewed("fixture-replacement-token") || readFile(t, target) != after {
					return errors.New("unexpected renewal requests")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// applyApprovalToUpstreamCodex applies staged through the named re-login, whose browser
// step gives staged, or as an approval saved earlier.
func applyApprovalToUpstreamCodex(ctx context.Context, t *testing.T, app *App, named bool, capture, staged []byte) (managedCodexReloginReport, error) {
	t.Helper()
	if named {
		return app.reloginManagedCodex(ctx, "main", func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
			user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
			workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
			return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace},
				os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), staged, 0o600)
		})
	}
	store, pending := preparedCodexFixture(t, app, capture, staged)
	savePreparedCodexFixture(t, store, pending)
	return app.preparedCodexRelogin(ctx, "main", constants.ReloginApply, codex.VerifyBrowserLogin)
}
