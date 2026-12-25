package cmd

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// The real-machine acceptance of 2026-12-11: a stale saved Claude login beside a
// valid selected managed login. The saved login's advice adds that the
// account's managed launches still work, in English and Japanese.
func TestDoctorStaleSavedLoginNamesManagedLaunches(t *testing.T) {
	const (
		en = "managed launches through kae run claude main still work: they use the account's managed login"
		ja = "kae run claude main の管理起動は、このアカウントの管理ログインを使うため引き続き使えます"
	)
	for _, tc := range []struct {
		name     string
		managed  time.Duration // offset of the managed deadline; zero: no observation
		isolated bool
		slowRead bool // the saved login's read outlasts the probe limit
		rejected bool // kae recorded that the provider rejected the managed login
		want     bool
	}{
		{"managed login valid", 25 * 24 * time.Hour, false, false, false, true},
		{"managed deadline unknown", 0, false, false, false, true},
		{"managed login past its deadline", -time.Hour, false, false, false, false},
		{"managed login rejected before its deadline", 25 * 24 * time.Hour, false, false, true, false},
		{"isolated home reads the saved login", 25 * 24 * time.Hour, true, false, false, false},
		{"slow saved read, managed login past its deadline", -time.Hour, false, true, false, false},
		{"slow saved read, managed login valid", 25 * 24 * time.Hour, false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			now := app.Now().UTC()
			app.Now = func() time.Time { return now }
			saveExpiringClaudeCapture(t, app, &capture, now.Add(-10*24*time.Hour), now.Add(-24*time.Hour))
			var deadline time.Time
			if tc.managed != 0 {
				deadline = now.Add(tc.managed)
			}
			seedManagedLoginDeadline(t, app, capture, home, fixtureLoginRevision(now), now, deadline)
			if tc.rejected {
				pinned, err := app.withCanonicalClaudeData(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				recordClaudeLoginRejection(t, app, capture.Name, pinned.claudeDeadlineOwner(t.Context(), capture, home), fixtureLoginRevision(now))
			}
			if tc.isolated {
				if _, err := app.mutateState(func(st *state.State) {
					st.Synced = map[string]string{constants.ToolClaude: capture.Name}
				}); err != nil {
					t.Fatal(err)
				}
			}
			be := app.backendForTest
			if tc.slowRead {
				be = slowGetBackend{Backend: be, delay: 2 * app.residentProbeLimit()}
			}
			var checks []adapter.Check
			// The bubble's clock moves only in slowGetBackend's sleep, so a loaded
			// machine cannot use up the limit of the managed read.
			synctest.Test(t, func(t *testing.T) {
				checks, _ = app.credentialHealthChecks(t.Context(), be, constants.ToolClaude)
			})
			check, ok := findCheckMessage(checks, constants.CheckCredentialStale)
			if !ok {
				t.Fatalf("no credential_stale check: %+v", checks)
			}
			if !strings.Contains(check.Error(), "kae relogin claude main") || strings.Contains(check.Error(), "--restore") {
				t.Fatalf("stale advice lost the saved-login remedy: %s", check.Error())
			}
			if got := strings.Contains(check.Error(), en); got != tc.want {
				t.Fatalf("managed launch note = %v, want %v: %s", got, tc.want, check.Error())
			}
			l10n.Set(l10n.Japanese)
			defer l10n.Set(l10n.English)
			if got := strings.Contains(l10n.Render(check), ja); got != tc.want {
				t.Fatalf("Japanese managed launch note = %v, want %v: %s", got, tc.want, l10n.Render(check))
			}
			// The re-login clause ends the first sentence, so its stop stays.
			if got := strings.Contains(l10n.Render(check), "main。kae run"); got != tc.want {
				t.Fatalf("Japanese full stop before the managed launch note = %v, want %v: %s", got, tc.want, l10n.Render(check))
			}
		})
	}
}

// slowGetBackend delays every read, as a Keychain prompt or a slow subprocess does.
type slowGetBackend struct {
	secret.Backend
	delay time.Duration
}

func (b slowGetBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	time.Sleep(b.delay)
	return b.Backend.Get(ctx, key)
}
