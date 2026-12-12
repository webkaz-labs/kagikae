package cmd

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

const (
	adoptFreshToken = "sk-ant-oat01-MAIN-FRESH-LOGIN-eeee"
	adoptOldToken   = "sk-ant-oat01-MAIN-EXPIRED-ffff"
	adoptAdopted    = "adopted the live claude login into snapshot claude/main"
)

// adoptSetup captures main and side, makes side active, and gives main's snapshot the
// credential snapshotPayload. It returns the path of the live credential file.
func adoptSetup(t *testing.T, app *App, snapshotPayload string) string {
	t.Helper()
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 3*time.Hour))
	writeSnapshotPayload(t, app, constants.ToolClaude, "main", snapshotPayload)
	captureClaudeAt(t, app, "side", sideToken, expiryIn(app, 2*time.Hour))
	code, out := captureStdout(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
	})
	mustExit(t, constants.ExitOK, code, out)
	return filepath.Join(app.Env.Home, ".claude", ".credentials.json")
}

// deadClaudePayload is a claude snapshot credential whose access token and refresh
// token have both expired: the snapshot shape of the observed incident. A snapshot
// holds the /claudeAiOauth object, not the whole file.
func deadClaudePayload(app *App, token string) string {
	expired := expiryIn(app, -72*time.Hour)
	return fmt.Sprintf(`{"accessToken":%q,"refreshToken":"rt-old","expiresAt":%d,`+
		`"refreshTokenExpiresAt":%d,"subscriptionType":"max"}`,
		token, expired.UnixMilli(), expired.Add(-time.Hour).UnixMilli())
}

// snapshotOAuth is claudeOAuthPayload's /claudeAiOauth object, the part a snapshot holds.
func snapshotOAuth(token string, expiresAt time.Time) string {
	return strings.TrimSuffix(strings.TrimPrefix(claudeOAuthPayload(token, expiresAt), `{"claudeAiOauth":`), "}")
}

// The observed incident: a fresh login of main lands in the live store while side is
// kae's active account, and main's snapshot has expired. `kae use claude main` used to
// decline the switch-away recapture under side (correctly) and then apply main's
// expired snapshot over the fresh login, logging every Claude session out. The live
// login is main's own and later than its snapshot, so the switch files it into main
// and leaves it live.
func TestUseAdoptsTheTargetsOwnLaterLiveLogin(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	credsPath := adoptSetup(t, app, deadClaudePayload(app, adoptOldToken))

	// claude /login as main, outside kae: identity and credential both main's.
	seedClaude(t, app, "unused", "main-uuid")
	writeFile(t, credsPath, claudeOAuthPayload(adoptFreshToken, expiryIn(app, 8*time.Hour)))

	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if live := readFile(t, credsPath); !strings.Contains(live, adoptFreshToken) {
		t.Fatalf("the fresh live login of the target was overwritten: %s", live)
	}
	be := testBackend(t, app)
	if snap := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(snap, adoptFreshToken) {
		t.Errorf("the target's snapshot must hold the adopted login: %s", snap)
	}
	if snap := snapshotPayload(t, app, be, constants.ToolClaude, "side"); !strings.Contains(snap, sideToken) {
		t.Errorf("the previously active account's snapshot must be untouched: %s", snap)
	}
	if !strings.Contains(stderr, adoptAdopted) {
		t.Errorf("the switch must say it adopted the live login: %q", stderr)
	}
	for _, unwanted := range []string{"preserved only in backup", "outside kae", "re-login"} {
		if strings.Contains(stderr, unwanted) {
			t.Errorf("an adopted login must not also be reported as %q: %q", unwanted, stderr)
		}
	}
	for _, pii := range []string{"main-uuid", "@example.com", adoptFreshToken} {
		if strings.Contains(stderr, pii) {
			t.Errorf("identity/credential value %q must not reach stderr: %q", pii, stderr)
		}
	}
}

// Every case that is not "the target's own, provably later login" keeps the switch's
// earlier behavior: the target's snapshot is applied and left as it was, and the live
// copy survives only in the switch's backup.
func TestUseDoesNotAdoptALiveLoginItCannotAttributeOrOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		snapshot func(*App) string
		live     func(*testing.T, *App, string)
		applied  string
		// declined: the switch-away recapture declines the live copy into the backup.
		// With no live identity it does not: an absent identity says nothing to that
		// guard, so it files the copy under the active account as it did before.
		declined bool
	}{
		{
			// A rollback-shaped copy: main's own login, but older than the snapshot.
			name:     "older than the target's snapshot",
			snapshot: func(app *App) string { return snapshotOAuth(mainToken, expiryIn(app, 3*time.Hour)) },
			live: func(t *testing.T, app *App, creds string) {
				seedClaude(t, app, "unused", "main-uuid")
				writeFile(t, creds, claudeOAuthPayload(adoptFreshToken, expiryIn(app, 1*time.Hour)))
			},
			applied:  mainToken,
			declined: true,
		},
		{
			name:     "identity names a third account",
			snapshot: func(app *App) string { return deadClaudePayload(app, adoptOldToken) },
			live: func(t *testing.T, app *App, creds string) {
				seedClaude(t, app, "unused", "alt-uuid")
				writeFile(t, creds, claudeOAuthPayload(adoptFreshToken, expiryIn(app, 8*time.Hour)))
			},
			applied:  adoptOldToken,
			declined: true,
		},
		{
			// Absence is not agreement.
			name:     "no live identity record",
			snapshot: func(app *App) string { return deadClaudePayload(app, adoptOldToken) },
			live: func(t *testing.T, app *App, creds string) {
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{}`)
				writeFile(t, creds, claudeOAuthPayload(adoptFreshToken, expiryIn(app, 8*time.Hour)))
			},
			applied: adoptOldToken,
		},
		{
			// An undated snapshot (an upstream expiresAt type change) cannot be ordered,
			// and it is the one copy nothing backs up.
			name: "target snapshot kae cannot order",
			snapshot: func(*App) string {
				return `{"accessToken":"` + adoptOldToken + `","refreshToken":"r","expiresAt":"soon"}`
			},
			live: func(t *testing.T, app *App, creds string) {
				seedClaude(t, app, "unused", "main-uuid")
				writeFile(t, creds, claudeOAuthPayload(adoptFreshToken, expiryIn(app, 8*time.Hour)))
			},
			applied:  adoptOldToken,
			declined: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			credsPath := adoptSetup(t, app, tc.snapshot(app))
			tc.live(t, app, credsPath)

			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if strings.Contains(stderr, adoptAdopted) {
				t.Errorf("nothing may be adopted here: %q", stderr)
			}
			if live := readFile(t, credsPath); !strings.Contains(live, tc.applied) {
				t.Errorf("the switch must apply the target's snapshot as before: %s", live)
			}
			be := testBackend(t, app)
			if snap := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(snap, tc.applied) ||
				strings.Contains(snap, adoptFreshToken) {
				t.Errorf("the target's snapshot must be left as it was: %s", snap)
			}
			if tc.declined && !strings.Contains(stderr, "preserved only in backup ") {
				t.Errorf("the live copy must be reported as kept in the switch's backup: %q", stderr)
			}
		})
	}
}
