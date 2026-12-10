package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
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
		want     bool
	}{
		{"managed login valid", 25 * 24 * time.Hour, false, true},
		{"managed deadline unknown", 0, false, true},
		{"managed login past its deadline", -time.Hour, false, false},
		{"isolated home reads the saved login", 25 * 24 * time.Hour, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app, capture, home := selectedClaudeDeadlineFixture(t)
			now := app.Now().UTC()
			app.Now = func() time.Time { return now }
			saveExpiringClaudeCapture(t, app, &capture, now.Add(-10*24*time.Hour), now.Add(-24*time.Hour))
			if tc.managed != 0 {
				seedManagedLoginDeadline(t, app, capture, home, now, now.Add(tc.managed))
			} else {
				seedManagedLoginDeadline(t, app, capture, home, now, time.Time{})
			}
			if tc.isolated {
				if _, err := app.mutateState(func(st *state.State) {
					st.Synced = map[string]string{constants.ToolClaude: capture.Name}
				}); err != nil {
					t.Fatal(err)
				}
			}
			checks, _ := app.credentialHealthChecks(ctx, app.backendForTest, constants.ToolClaude)
			var check *l10n.Msg
			for i := range checks {
				if checks[i].Code == constants.CheckCredentialStale {
					m := checks[i].Message
					check = &m
				}
			}
			if check == nil {
				t.Fatalf("no credential_stale check: %+v", checks)
			}
			if !strings.Contains(check.Error(), "kae add --restore claude main") {
				t.Fatalf("stale advice lost the saved-login remedy: %s", check.Error())
			}
			if got := strings.Contains(check.Error(), en); got != tc.want {
				t.Fatalf("managed launch note = %v, want %v: %s", got, tc.want, check.Error())
			}
			l10n.Set(l10n.Japanese)
			defer l10n.Set(l10n.English)
			if got := strings.Contains(l10n.Render(*check), ja); got != tc.want {
				t.Fatalf("Japanese managed launch note = %v, want %v: %s", got, tc.want, l10n.Render(*check))
			}
		})
	}
}
