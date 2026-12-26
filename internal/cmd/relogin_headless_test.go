package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestHeadlessReloginRequiresMatchingCallback(t *testing.T) {
	auth := "https://claude.ai/oauth/authorize?state=fixture&redirect_uri=" + url.QueryEscape("http://127.0.0.1:45678/callback")
	callback, state := headlessReloginCallback(auth)
	if callback == nil || state != "fixture" {
		t.Fatal("did not parse the official login's callback")
	}

	const matching = "http://127.0.0.1:45678/callback?code=fixture-code&state=fixture"
	const ack = `{"id":1,"result":{}}` + "\x00"
	const failedAck = `{"id":1,"error":{"code":-1}}` + "\x00"
	for _, tc := range []struct {
		name, raw         string
		delivered, failed bool
		completions       int
	}{
		{"valid callback", headlessFetchFixture(t, "owned", "top", matching, "GET") + ack, true, false, 1},
		{"unrelated tab", headlessFetchFixture(t, "other", "top", matching, "GET"), false, false, 0},
		{"subframe", headlessFetchFixture(t, "owned", "nested", matching, "GET"), false, false, 0},
		{"wrong method", headlessFetchFixture(t, "owned", "top", matching, "POST"), false, false, 0},
		{"wrong state", headlessFetchFixture(t, "owned", "top", strings.Replace(matching, "state=fixture", "state=other", 1), "GET"), false, false, 0},
		{"terminal replacement rejected", headlessFetchFixture(t, "owned", "top", matching, "GET") + failedAck, false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands strings.Builder
			frames := bufio.NewScanner(strings.NewReader(tc.raw))
			frames.Split(splitChromeReloginFrame)
			completions := 0
			pipe := reloginChromePipe{
				in: &commands, out: frames, callback: callback, state: state, frameID: "top",
				authorizeCallback: func() bool { return true },
				completeCallback:  func(*url.URL) error { completions++; return nil },
			}
			var err error
			for range strings.Count(tc.raw, "\x00") {
				if _, err = pipe.next("owned"); err != nil {
					break
				}
			}
			if completions != tc.completions || pipe.delivered != tc.delivered || (err != nil) != tc.failed {
				t.Fatalf("completions=%v delivered=%v err=%v", completions, pipe.delivered, err)
			}
			if strings.Contains(commands.String(), "Fetch.continue") ||
				(tc.delivered && !strings.Contains(commands.String(), `"responseCode":204`)) {
				t.Fatal("browser can make a direct callback or record its response")
			}
		})
	}
	for _, invalid := range []string{
		strings.Replace(auth, "127.0.0.1", "example.com", 1),
		auth + "&state=other",
		auth + "&redirect_uri=" + url.QueryEscape("http://127.0.0.1:45678/callback"),
	} {
		if target, _ := headlessReloginCallback(invalid); target != nil {
			t.Fatal("accepted an ambiguous or non-local callback")
		}
	}
}

func headlessFetchFixture(t *testing.T, session, frame, target, method string) string {
	t.Helper()
	params := map[string]any{
		"frameId": frame, "requestId": "intercepted", "resourceType": "Document",
		"request": map[string]string{"url": target, "method": method},
	}
	data, err := json.Marshal(map[string]any{"method": "Fetch.requestPaused", "sessionId": session, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\x00"
}

func TestHeadlessReloginCompletesOnlyBoundLoopback(t *testing.T) {
	for _, tc := range []struct {
		name, location                              string
		callbackStatus, successStatus, successCalls int32
		codex, wantSuccess                          bool
		denyConnection                              int
	}{
		{"claude 200", "", 200, 0, 0, false, true, 0},
		{"claude HTTP failure", "", 500, 0, 0, false, false, 0},
		{"codex 200 is not a redirect", "", 200, 0, 0, true, false, 0},
		{"codex waits for success page", "/success?id_token=fixture", 302, 200, 1, true, true, 0},
		{"codex rejects terminal failure", "/success", 302, 500, 1, true, false, 0},
		{"codex rejects another host", "http://example.invalid/success", 302, 0, 0, true, false, 0},
		{"codex rejects another path", "/elsewhere", 302, 0, 0, true, false, 0},
		{"reject wrong callback receiver", "/success", 302, 200, 0, true, false, 1},
		{"reject wrong success receiver", "/success", 302, 200, 0, true, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var successCalls, callbackCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/callback" && r.URL.Query().Get("state") == "fixture" {
					callbackCalls.Add(1)
					if tc.location != "" {
						w.Header().Set("Location", tc.location)
					}
					w.WriteHeader(int(tc.callbackStatus))
				} else if r.URL.Path == "/success" {
					successCalls.Add(1)
					w.WriteHeader(int(tc.successStatus))
				} else {
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			target, err := url.Parse(server.URL + "/callback?code=synthetic&state=fixture")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var connections atomic.Int32
			err = completeHeadlessRelogin(ctx, target, tc.codex, func(context.Context, net.Conn) bool {
				return int(connections.Add(1)) != tc.denyConnection
			})
			if tc.denyConnection == 1 && callbackCalls.Load() != 0 {
				t.Fatal("unverified receiver got the callback request")
			}
			if (err == nil) != tc.wantSuccess || (!tc.wantSuccess && !errors.Is(err, os.ErrInvalid)) || successCalls.Load() != tc.successCalls {
				t.Fatalf("success calls=%d err=%v", successCalls.Load(), err)
			}
		})
	}
}

func TestHeadlessHTTPBlockerRequiresProxyForm(t *testing.T) {
	callback := &url.URL{Scheme: "http", Host: "127.0.0.1:1455", Path: "/callback"}
	blocker, err := startHeadlessHTTPBlocker(callback)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.server.Close()

	proxy := &url.URL{Scheme: "http", Host: blocker.address}
	for _, tc := range []struct {
		name         string
		proxy        func(*http.Request) (*url.URL, error)
		wantEvidence bool
	}{
		{"direct connection", nil, false},
		{"proxied connection", http.ProxyURL(proxy), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: &http.Transport{Proxy: tc.proxy, DisableKeepAlives: true}, Timeout: time.Second}
			resp, err := client.Get(blocker.probeURL)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("browser probe received unexpected status %d", resp.StatusCode)
			}
			if (len(blocker.seen) == 1) != tc.wantEvidence {
				t.Fatal("browser proxy evidence did not match the connection route")
			}
		})
	}
}

type headlessFixtureReader struct {
	*strings.Reader
	end error
}

func (r headlessFixtureReader) SetReadDeadline(time.Time) error { return nil }

func (r headlessFixtureReader) Read(data []byte) (int, error) {
	n, err := r.Reader.Read(data)
	if err == io.EOF {
		err = r.end
	}
	return n, err
}

func TestCodexHeadlessHandoffStartsFreshOfficialLogin(t *testing.T) {
	for _, tc := range []struct {
		name           string
		end            error
		fresh          bool
		startupTimeout bool
		mismatch       bool
		groupLeaked    bool
	}{
		{"timeout before callback", os.ErrDeadlineExceeded, true, false, false, false},
		{"timeout before authorization navigation", os.ErrDeadlineExceeded, true, true, false, false},
		{"different Chrome profile", os.ErrDeadlineExceeded, false, false, true, false},
		{"lost protocol stream", io.EOF, false, false, false, false},
		{"provider group still running", os.ErrDeadlineExceeded, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, map[string]string{"KAE_RELOGIN_HEADLESS": "1"})
			configureBrowserVerificationFixture(t, app)
			app.Config.Browser = nil
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			dir := app.Paths.AccountDir(constants.ToolCodex, "main")
			capture, found, err := account.Load(dir)
			if err != nil || !found {
				t.Fatal("did not load the account capture")
			}
			capture.Identity = "you@example.com"
			if err := account.Save(dir, capture); err != nil {
				t.Fatal(err)
			}
			if !app.provisionDedicatedChromeSelection(t.Context(), constants.ToolCodex, "main") {
				t.Fatal("did not prepare the dedicated profile")
			}
			saved := app.codexBrowserCapture(t.Context(), "main")
			principal, ok := (codex.Codex{}).CapturedQuotaPrincipal(saved)
			if !ok {
				t.Fatal("the fixture capture lacks an owner")
			}
			const first = "https://auth.openai.com/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback"
			const second = "https://auth.openai.com/oauth/authorize?state=second&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback"
			chromeStarts := stubHeadlessReloginPipe(t, first, tc.end, tc.startupTimeout, tc.mismatch, false)
			oldOpen := runner.QueryBounded
			t.Cleanup(func() { runner.QueryBounded = oldOpen })
			windowOpens := 0
			focusRequests := 0
			stubChromeForeground(t, func(context.Context, string, string, func(context.Context) bool) bool {
				if windowOpens != 1 {
					t.Fatal("headless attempt requested foreground before the fresh visible approval opened")
				}
				focusRequests++
				return false
			})
			runner.QueryBounded = func(_ context.Context, _ string, binary string, args ...string) (string, int) {
				windowOpens++
				if binary != "/usr/bin/open" || !slices.Contains(args, second) || slices.Contains(args, first) {
					t.Fatal("Chrome received the original authorization instead of a new one")
				}
				return "", 0
			}
			var roots []string
			err = app.verifyCodexBrowserRelogin(t.Context(), "main", func(ctx context.Context, _, workdir string, _ []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				roots = append(roots, workdir)
				if len(roots) == 1 {
					browserErr := open(ctx, first)
					if tc.groupLeaked {
						t.Cleanup(func() { _ = os.RemoveAll(workdir) })
						return codex.OfficialQuotaPrincipal{}, runner.ErrOwnedGroupStillRunning
					}
					return codex.OfficialQuotaPrincipal{}, browserErr
				}
				if len(roots) != 2 || roots[0] == workdir {
					t.Fatal("did not create a second isolated login")
				}
				if _, err := os.Lstat(roots[0]); !os.IsNotExist(err) {
					t.Fatal("original isolated login was not discarded before retry")
				}
				return principal, open(ctx, second)
			})
			if *chromeStarts != 1 {
				t.Fatalf("headless starts = %d", *chromeStarts)
			}
			if focusRequests != windowOpens {
				t.Fatalf("foreground requests = %d, visible opens = %d", focusRequests, windowOpens)
			}
			if tc.groupLeaked {
				var refusal *cmdError
				if !errors.As(err, &refusal) || refusal.reason != constants.ReloginReasonBrowserCleanupFailed ||
					len(roots) != 1 || windowOpens != 0 {
					t.Fatalf("uncertain process shutdown started a new browser session: %v", err)
				}
				if _, err := os.Stat(roots[0]); err != nil {
					t.Fatalf("isolation directory was not retained: %v", err)
				}
			}
			if tc.fresh {
				if err != nil || len(roots) != 2 || windowOpens != 1 {
					t.Fatalf("expected one fresh handoff, got attempts=%d windows=%d err=%v", len(roots), windowOpens, err)
				}
			} else if err == nil || len(roots) != 1 || windowOpens != 0 {
				t.Fatalf("unexpected retry after losing observation: attempts=%d windows=%d err=%v", len(roots), windowOpens, err)
			}
		})
	}
}

func TestBackgroundReloginPreservesNavigationRefusal(t *testing.T) {
	const url = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	starts := stubHeadlessReloginPipe(t, url, nil, false, false, true)
	app := testApp(t, nil)
	root := t.TempDir()
	denied := errReviewedChromeProfileChanged()
	delivered, err := runReloginBrowser(t.Context(), app.Env, root, url, false, nil, func() error {
		return denied
	})
	if delivered || !errors.Is(err, denied) || *starts != 1 {
		t.Fatalf("navigation refusal = %v, delivered = %v, starts = %d", err, delivered, *starts)
	}
}

func stubHeadlessReloginTimeout(t *testing.T, url string, end error, background bool) *int {
	t.Helper()
	return stubHeadlessReloginPipe(t, url, end, false, false, background)
}

// navigation replaces the frames that follow Page.navigate.
func stubHeadlessReloginPipe(t *testing.T, url string, end error, startupTimeout, mismatch, background bool, navigation ...string) *int {
	t.Helper()
	old := runner.RunOwnedProtocolPipeGroup
	t.Cleanup(func() { runner.RunOwnedProtocolPipeGroup = old })
	chromeStarts := new(int)
	runner.RunOwnedProtocolPipeGroup = func(_ context.Context, binary, root string, _ []string, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
		(*chromeStarts)++
		if binary != chromeExecutable || slices.Contains(args, url) || !slices.Contains(args, "--remote-debugging-pipe") {
			t.Fatal("headless launch did not use a private pipe")
		}
		if slices.Contains(args, "--no-startup-window") != background || slices.Contains(args, "--headless") == background {
			t.Fatal("unexpected Chrome start mode")
		}
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		profilePath := filepath.Join(root, "Default")
		if mismatch {
			profilePath = filepath.Join(root, "Other")
		}
		profile, err := json.Marshal(profilePath)
		if err != nil {
			t.Fatal(err)
		}
		frames := []string{
			`{"id":1,"result":{"targetId":"version"}}`,
			`{"id":2,"result":{"sessionId":"version"}}`,
			`{"id":3,"result":{"result":{"value":` + string(profile) + `}}}`,
			`{"id":4,"result":{"targetId":"auth"}}`,
			`{"id":5,"result":{"sessionId":"auth"}}`,
			`{"id":6,"result":{"frameId":"top"}}`,
			`{"id":7,"result":{"frameTree":{"frame":{"id":"top"}}}}`,
			`{"id":8,"result":{}}`,
			`{"id":9,"result":{}}`,
			`{"id":10,"result":{}}`,
			`{"id":11,"result":{}}`,
		}
		if len(navigation) == 0 {
			frames = append(frames, `{"id":12,"result":{"frameId":"top"}}`)
		}
		frames = append(frames, navigation...)
		if startupTimeout {
			frames = frames[:2]
		}
		var proxyAddr string
		for _, arg := range args {
			if strings.HasPrefix(arg, "--proxy-server=http=") {
				proxyAddr = strings.TrimPrefix(arg, "--proxy-server=http=")
			}
		}
		if proxyAddr == "" || !slices.Contains(args, "--proxy-bypass-list=<-loopback>") {
			t.Fatal("headless launch did not configure the HTTP blocker")
		}
		pipe := headlessFixtureWriter{proxyAddr: proxyAddr}
		err = exchange(&pipe, headlessFixtureReader{strings.NewReader(strings.Join(frames, "\x00") + "\x00"), end})
		if strings.Contains(pipe.String(), `"background":true`) != background {
			t.Fatal("Chrome target activation policy did not match the start mode")
		}
		if startupTimeout || mismatch {
			if strings.Contains(pipe.String(), "Page.navigate") || strings.Contains(pipe.String(), url) {
				t.Fatal("authorization started before verifying the Chrome profile")
			}
		} else if exitOf(err) == constants.ExitUnsafeRefused || errors.Is(err, errReloginWatchPending) {
			if strings.Contains(pipe.String(), url) || !strings.Contains(pipe.String(), "Fetch.enable") {
				t.Fatal("authorization refusal was not checked before navigation")
			}
		} else if !strings.Contains(pipe.String(), "state=first") || !strings.Contains(pipe.String(), "Fetch.enable") {
			t.Fatal("expected private navigation and loopback interception")
		}
		return err
	}
	return chromeStarts
}

type headlessFixtureWriter struct {
	strings.Builder
	proxyAddr string
}

func (w *headlessFixtureWriter) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte("/kae-proxy-check/")) {
		var frame struct{ Params struct{ URL string } }
		if err := json.Unmarshal(bytes.TrimSuffix(data, []byte{0}), &frame); err != nil {
			return 0, err
		}
		proxy := &url.URL{Scheme: "http", Host: w.proxyAddr}
		client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: time.Second}
		resp, err := client.Get(frame.Params.URL)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
	}
	return w.Builder.Write(data)
}

func (*headlessFixtureWriter) Close() error { return nil }

func TestHeadlessReloginOnlyReleasesValidatedCallback(t *testing.T) {
	callback, err := url.Parse("http://127.0.0.1:45678/callback")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, query, frame, method string
		revoked                    bool
	}{
		{"approved", "state=fixture&code=fixture-code", "top", "Fetch.fulfillRequest", false},
		{"denied", "state=fixture&error=access_denied", "top", "Fetch.failRequest", false},
		{"wrong state", "state=other&code=fixture-code", "top", "Fetch.failRequest", false},
		{"duplicate code", "state=fixture&code=fixture-code&code=other", "top", "Fetch.failRequest", false},
		{"duplicate state", "state=fixture&state=other&code=fixture-code", "top", "Fetch.failRequest", false},
		{"conflicting outcomes", "state=fixture&code=fixture-code&error=access_denied", "top", "Fetch.failRequest", false},
		{"nested frame", "state=fixture&code=fixture-code", "nested", "Fetch.failRequest", false},
		{"revoked consent", "state=fixture&code=fixture-code", "top", "Fetch.failRequest", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in strings.Builder
			p := reloginChromePipe{in: &in, callback: callback, state: "fixture", frameID: "top", authorizeCallback: func() bool { return !tc.revoked }, completeCallback: func(*url.URL) error { return nil }}
			raw := headlessFetchFixture(t, "owned", tc.frame, callback.String()+"?"+tc.query, "GET")
			p.out = bufio.NewScanner(strings.NewReader(raw))
			p.out.Split(splitChromeReloginFrame)
			if _, err := p.next("owned"); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Method string
				Params struct{ RequestID string }
			}
			if err := json.Unmarshal([]byte(strings.TrimSuffix(in.String(), "\x00")), &result); err != nil ||
				result.Method != tc.method || result.Params.RequestID != "intercepted" || !p.callbackPaused {
				t.Fatalf("unexpected callback disposition: %s, paused=%v, err=%v", result.Method, p.callbackPaused, err)
			}
		})
	}
}
