package cmd

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	approvalPageRequest    = `{"method":"Network.requestWillBeSent","sessionId":"auth","params":{"frameId":"top","type":"Document","requestId":"nav","request":{"url":"https://claude.ai/oauth/authorize","method":"GET"}}}`
	approvalPageRedirected = `{"method":"Network.requestWillBeSent","sessionId":"auth","params":{"frameId":"top","type":"Document","requestId":"nav","request":{"url":"https://example.com/login","method":"GET"},"redirectResponse":{"status":302}}}`
)

func approvalPageFailure(netError string) string {
	return `{"id":12,"result":{"frameId":"top","errorText":"` + netError + `"}}`
}

// Only an error Chrome reports before it had a connection, for the one request of the
// approval page, says that the provider received nothing.
func TestScheduledReloginTellsAnUnsentRequest(t *testing.T) {
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	unsent := func(netError string) []string { return []string{approvalPageRequest, approvalPageFailure(netError)} }
	for _, tc := range []struct {
		name       string
		navigation []string
		retry      bool
	}{
		{"offline", unsent("net::ERR_INTERNET_DISCONNECTED"), true},
		{"name not resolved", unsent("net::ERR_NAME_NOT_RESOLVED"), true},
		{"unreachable", unsent("net::ERR_ADDRESS_UNREACHABLE"), true},
		{"refused", unsent("net::ERR_CONNECTION_REFUSED"), true},
		{"timed out", unsent("net::ERR_TIMED_OUT"), false},
		{"connection timed out", unsent("net::ERR_CONNECTION_TIMED_OUT"), false},
		{"reset", unsent("net::ERR_CONNECTION_RESET"), false},
		{"closed", unsent("net::ERR_CONNECTION_CLOSED"), false},
		{"empty response", unsent("net::ERR_EMPTY_RESPONSE"), false},
		{"network changed", unsent("net::ERR_NETWORK_CHANGED"), false},
		{"offline after a redirect", []string{approvalPageRequest, approvalPageRedirected, approvalPageFailure("net::ERR_INTERNET_DISCONNECTED")}, false},
		{"offline without a seen request", []string{approvalPageFailure("net::ERR_INTERNET_DISCONNECTED")}, false},
		{"protocol error", []string{approvalPageRequest, `{"id":12,"error":{"code":-32000}}`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _, _, _, _ := scheduledClaudeBrowserFixture(t, new(keychain.LoginItemRevision))
			stubHeadlessReloginPipe(t, approval, nil, false, false, true, tc.navigation...)
			held := false
			err := app.openScheduledReloginChrome(t.Context(), app.reloginChromeProfile(constants.ToolClaude, "main"), approval, &scheduledBrowserRelogin{
				authorize: func(context.Context) bool { return true },
				reserve:   func(context.Context) error { held = true; return nil },
				release:   func(context.Context) bool { held = false; return true },
			})
			want := errScheduledBrowserApproval
			if tc.retry {
				want = errReloginWatchPending
			}
			if !errors.Is(err, want) || held == tc.retry {
				t.Fatalf("error = %v, handoff kept = %t", err, held)
			}
		})
	}
}

// A Claude pass without a network leaves no handoff: the next one after the retry wait
// opens the approval page again.
func TestScheduledClaudeReloginGoesOnAfterAnOfflinePass(t *testing.T) {
	revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)}
	app, capture, _, _, _ := scheduledClaudeBrowserFixture(t, &revision)
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	now := app.Now()
	app.Now = func() time.Time { return now }
	attempts := 0
	stage := func(ctx context.Context, _ string, _ adapter.Env, _ string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		attempts++
		return claude.BrowserLoginIdentity{}, nil, open(ctx, approval)
	}
	pass := func() string {
		schedule := &claudeBrowserSchedule{
			configuredData: app.Paths.DataDir, capture: capture, allowed: func(context.Context) bool { return true },
			observe: func(context.Context, string, adapter.Env, string, func(context.Context) error) (claude.LoginDeadline, error) {
				return claude.LoginDeadline{Reported: true, Latest: now.Add(3 * 24 * time.Hour)}, nil
			},
		}
		return claudeScheduledBrowserStatus(app.reloginManagedClaudeWithSchedule(t.Context(), capture.Name, stage, false, schedule))
	}
	stubHeadlessReloginPipe(t, approval, nil, false, false, true, approvalPageRequest, approvalPageFailure("net::ERR_INTERNET_DISCONNECTED"))
	for _, step := range []struct {
		after    time.Duration
		attempts int
	}{{0, 1}, {time.Minute, 1}, {reloginWatchRetryWait, 2}} {
		now = now.Add(step.after)
		if got := pass(); got != constants.ReloginWatchRetryLater || attempts != step.attempts {
			t.Fatalf("after %v: status = %q, attempts = %d, want %d", step.after, got, attempts, step.attempts)
		}
		if pending := app.pendingBrowserAccounts(t.Context(), constants.ToolClaude, ""); len(pending) != 0 {
			t.Fatalf("an unsent request left a handoff: %v", pending)
		}
	}
	// The network is back, and the page needs a person.
	stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
	for range 2 {
		now = now.Add(reloginWatchRetryWait)
		if got := pass(); got != constants.ReloginWatchReloginNeeded || attempts != 3 {
			t.Fatalf("status = %q, attempts = %d", got, attempts)
		}
	}
}

func TestReleaseWatchBrowserKeepsOtherHandoffs(t *testing.T) {
	app := testApp(t, nil)
	mine, other := reloginReviewDigest("mine"), reloginReviewDigest("other")
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		for name, target := range map[string]string{"main": mine, "side": other} {
			if status := app.reserveWatchBrowser(t.Context(), tool, name, target); status != "" {
				t.Fatalf("reserve %s/%s: %q", tool, name, status)
			}
		}
	}
	// Another attempt replaced side's handoff; its record stays.
	if !app.releaseWatchBrowser(t.Context(), constants.ToolClaude, "side", mine) || !app.releaseWatchBrowser(t.Context(), constants.ToolClaude, "main", mine) {
		t.Fatal("release failed")
	}
	retries, err := app.readWatchRetries(t.Context(), reloginWatchBrowserFile)
	if err != nil || len(retries.ClaudeBrowserTarget) != 1 || retries.ClaudeBrowserTarget["side"] != other ||
		len(retries.BrowserTarget) != 2 || retries.BrowserTarget["main"] != mine {
		t.Fatalf("handoffs = %+v, %v", retries, err)
	}
	// A record that stays busy keeps the handoff.
	held, err := lock.Acquire(app.Paths.StateDir, reloginWatchRetryLock)
	if err != nil {
		t.Fatal(err)
	}
	waits := 0
	app.sleepForTest = func(time.Duration) { waits++ }
	if app.releaseWatchBrowser(t.Context(), constants.ToolCodex, "main", mine) || waits == 0 {
		t.Fatalf("a busy record released the handoff after %d waits", waits)
	}
	app.sleepForTest = func(time.Duration) { held.Release() }
	if !app.releaseWatchBrowser(t.Context(), constants.ToolCodex, "main", mine) {
		t.Fatal("the release did not wait for the record")
	}
}
