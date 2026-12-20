package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

const (
	targetFreshToken = "sk-ant-oat01-MAIN-FRESH-LOGIN-eeee"
	targetOldToken   = "sk-ant-oat01-MAIN-OLD-ffff"
	targetRefreshed  = "refreshed claude/main snapshot from the live store, which holds a later login of that account"
)

// attributedClaudeOAuth is a claude /claudeAiOauth object that carries the account and
// organization ids the official sign-in stores beside the grant, as a snapshot holds it.
func attributedClaudeOAuth(token, uuid string, expiresAt, refreshExpiresAt time.Time) string {
	return attributedClaudeOAuthIn(token, uuid, "org-1", expiresAt, refreshExpiresAt)
}

// attributedClaudeOAuthIn is attributedClaudeOAuth in organization org. A zero
// deadline is left out, so a copy without one is one kae cannot order.
func attributedClaudeOAuthIn(token, uuid, org string, expiresAt, refreshExpiresAt time.Time) string {
	obj := map[string]any{
		"accessToken": token, "refreshToken": "rt-" + token,
		"scopes": []string{"user:inference", "user:profile"}, "subscriptionType": "max",
	}
	if !expiresAt.IsZero() {
		obj["expiresAt"] = expiresAt.UnixMilli()
	}
	if !refreshExpiresAt.IsZero() {
		obj["refreshTokenExpiresAt"] = refreshExpiresAt.UnixMilli()
	}
	if uuid != "" {
		obj["accountUuid"], obj["organizationUuid"] = uuid, org
	}
	data, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// liveClaude is a whole live credential document around attributedClaudeOAuth.
func liveClaude(token, uuid string, expiresAt, refreshExpiresAt time.Time) string {
	return `{"claudeAiOauth":` + attributedClaudeOAuth(token, uuid, expiresAt, refreshExpiresAt) + `}`
}

// targetRecaptureEnv is one switch fixture: setLive writes the live credential and
// the identity record naming uuid (none for ""), readLive reads the credential back.
type targetRecaptureEnv struct {
	app      *App
	setLive  func(cred, uuid string)
	readLive func() string
}

// withTargetRecaptureEnv runs fn against a file-driver home, or against macOS's
// Keychain driver through keychainSim when keychain is set.
func withTargetRecaptureEnv(t *testing.T, keychain bool, fn func(env targetRecaptureEnv)) {
	t.Helper()
	identity := func(app *App, uuid string) {
		record := `{}`
		if uuid != "" {
			record = `{"oauthAccount":` + claudeOAuthAccount(uuid, uuid+"@example.com") + `}`
		}
		writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), record)
	}
	if !keychain {
		app := testApp(t, nil)
		creds := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
		fn(targetRecaptureEnv{
			app:      app,
			setLive:  func(cred, uuid string) { writeFile(t, creds, cred); identity(app, uuid) },
			readLive: func() string { return readFile(t, creds) },
		})
		return
	}
	sim := &keychainSim{present: true, account: "me"}
	app := testApp(t, map[string]string{"USER": "me"})
	app.Env.GOOS = "darwin"
	useProc(app, sim)
	// The home Claude has run in, which the user settings a switch writes live in.
	if err := os.MkdirAll(filepath.Join(app.Env.Home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	fn(targetRecaptureEnv{
		app:      app,
		setLive:  func(cred, uuid string) { sim.payload = cred; identity(app, uuid) },
		readLive: func() string { return sim.payload },
	})
}

// The switch target's own, later live login: `kae use claude main` while side is
// active refreshes main's snapshot from it. Rows below the first three are every case
// that must keep the earlier behavior: main's snapshot is left as it was. The switch
// points the user settings at main's managed login and writes no login, so the live
// copy stays as it was in every row (docs/CLI.md § kae use Semantics).
//
// The first row is the observed incident: a fresh login of main made outside kae
// while side was active, and main's snapshot expired with its refresh token.
func TestUseRecapturesOnlyTheTargetsOwnLaterLiveLogin(t *testing.T) {
	type fixture struct{ now time.Time }
	in := func(f fixture, d time.Duration) time.Time { return f.now.Add(d) }
	dead := func(f fixture, uuid string) string {
		return liveClaude(targetOldToken, uuid, in(f, -72*time.Hour), in(f, -73*time.Hour))
	}
	fresh := func(f fixture, uuid string) string {
		return liveClaude(targetFreshToken, uuid, in(f, 8*time.Hour), in(f, 27*24*time.Hour))
	}
	for _, tc := range []struct {
		name     string
		keychain bool
		// snapshot is the live credential main is captured from; override, when set,
		// then replaces the snapshot payload (a shape a capture would not take).
		snapshot func(fixture) string
		override func(fixture) string
		sideUUID string // the identity side is captured with; "side-uuid" when empty
		live     func(fixture, targetRecaptureEnv)
		// plaintext puts Claude's own plaintext fallback in the real home.
		plaintext  bool
		recaptured bool
		applied    string // the token main's snapshot keeps when not recaptured
		declined   bool   // the switch-away recapture declines, leaving the copy live
	}{
		{
			name:       "incident: fresh target login over an expired snapshot",
			snapshot:   func(f fixture) string { return dead(f, "main-uuid") },
			live:       func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			recaptured: true,
		},
		{
			name:       "incident under the Keychain driver",
			keychain:   true,
			snapshot:   func(f fixture) string { return dead(f, "main-uuid") },
			live:       func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			recaptured: true,
		},
		{
			name:       "tombstone snapshot",
			snapshot:   func(f fixture) string { return dead(f, "main-uuid") },
			override:   func(fixture) string { return endOfLifeClaudeCred(time.Unix(0, 0), 0, "") },
			live:       func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			recaptured: true,
		},
		{
			// recaptureWouldDowngrade's first refusal: the later live copy is dead and
			// the snapshot can still refresh.
			name: "live later but needs a re-login, snapshot usable",
			snapshot: func(f fixture) string {
				return liveClaude(targetOldToken, "main-uuid", in(f, -10*time.Hour), in(f, 20*24*time.Hour))
			},
			live: func(f fixture, e targetRecaptureEnv) {
				e.setLive(liveClaude(targetFreshToken, "main-uuid", in(f, -5*time.Hour), in(f, -time.Hour)), "main-uuid")
			},
			applied: targetOldToken, declined: true,
		},
		{
			// A rollback-shaped copy: main's own login, but older than the snapshot.
			name: "older than the target's snapshot",
			snapshot: func(f fixture) string {
				return liveClaude(targetOldToken, "main-uuid", in(f, 3*time.Hour), in(f, 27*24*time.Hour))
			},
			live: func(f fixture, e targetRecaptureEnv) {
				e.setLive(liveClaude(targetFreshToken, "main-uuid", in(f, time.Hour), in(f, 27*24*time.Hour)), "main-uuid")
			},
			applied: targetOldToken, declined: true,
		},
		{
			// An id-less target snapshot, so the identity records alone must refuse.
			name:     "identity and credential name a third account",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			override: func(f fixture) string {
				return attributedClaudeOAuth(targetOldToken, "", in(f, -72*time.Hour), in(f, -73*time.Hour))
			},
			live:    func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "alt-uuid"), "alt-uuid") },
			applied: targetOldToken, declined: true,
		},
		{
			// Absence is not agreement. The switch-away recapture declines this copy:
			// its credential names main, not side, whose snapshot it would overwrite.
			name:     "no live identity record",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			live:     func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "") },
			applied:  targetOldToken, declined: true,
		},
		{
			// An upstream expiresAt type change: the one copy nothing backs up, unordered.
			name:     "target snapshot kae cannot order",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			override: func(fixture) string {
				return `{"accessToken":"` + targetOldToken + `","refreshToken":"r","expiresAt":"soon"}`
			},
			live:    func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			applied: targetOldToken, declined: true,
		},
		{
			// A login as main without Keychain access (ssh, mosh) rewrote the identity
			// record while the Keychain item still holds side's refreshed chain.
			// An id-less target snapshot, so the credential-owner comparison alone
			// must refuse.
			name:     "identity names the target, credential is another account's",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			override: func(f fixture) string {
				return attributedClaudeOAuth(targetOldToken, "", in(f, -72*time.Hour), in(f, -73*time.Hour))
			},
			live:    func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "side-uuid"), "main-uuid") },
			applied: targetOldToken, declined: true,
		},
		{
			name:     "credential carries no account ids",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			live:     func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, ""), "main-uuid") },
			applied:  targetOldToken, declined: true,
		},
		{
			name:     "target snapshot credential names another account",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			override: func(f fixture) string {
				return attributedClaudeOAuth(targetOldToken, "alt-uuid", in(f, -72*time.Hour), in(f, -73*time.Hour))
			},
			live:    func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			applied: targetOldToken, declined: true,
		},
		{
			name:      "real-home plaintext fallback under the Keychain driver",
			keychain:  true,
			snapshot:  func(f fixture) string { return dead(f, "main-uuid") },
			live:      func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			plaintext: true,
			applied:   targetOldToken, declined: true,
		},
		{
			// The identity confirms side as well, so it cannot say whose login it is;
			// the switch-away recapture files it under side, which is its case.
			name:     "live identity also confirms the active account",
			sideUUID: "main-uuid",
			snapshot: func(f fixture) string { return dead(f, "main-uuid") },
			live:     func(f fixture, e targetRecaptureEnv) { e.setLive(fresh(f, "main-uuid"), "main-uuid") },
			applied:  targetOldToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, tc.keychain, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				f := fixture{now: app.Now()}
				sideUUID := tc.sideUUID
				if sideUUID == "" {
					sideUUID = "side-uuid"
				}
				env.setLive(tc.snapshot(f), "main-uuid")
				code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)
				if tc.override != nil {
					writeSnapshotPayload(t, app, constants.ToolClaude, "main", tc.override(f))
				}
				env.setLive(liveClaude(sideToken, sideUUID, in(f, 2*time.Hour), in(f, 27*24*time.Hour)), sideUUID)
				code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "side") })
				mustExit(t, constants.ExitOK, code, out)
				enrollClaudeManagedLogin(t, app, "main")
				seedClaudeGeneration(t, app, "side", strings.TrimSuffix(sideUUID, "-uuid"), managedSourceFirst, true)
				code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
				mustExit(t, constants.ExitOK, code, out)
				// The global item is live only while the user settings select it.
				pointClaudeSettingsAtTheOrdinaryLogin(t, app)
				tc.live(f, env)
				if tc.plaintext {
					writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
						plaintextClaudeCredential("main-uuid", "org-1"))
				}
				live := env.readLive()

				code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out+stderr)
				if got := env.readLive(); got != live {
					t.Errorf("the switch wrote the global login: %s, want %s", got, live)
				}
				snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main")
				if !tc.recaptured {
					if strings.Contains(stderr, targetRefreshed) {
						t.Errorf("nothing may be recaptured into the target here: %q", stderr)
					}
					if !strings.Contains(snap, tc.applied) || strings.Contains(snap, targetFreshToken) {
						t.Errorf("the target's snapshot must be left as it was: %s", snap)
					}
					if got := strings.Contains(stderr, "snapshot claude/side left unchanged"); got != tc.declined {
						t.Errorf("switch-away recapture declined = %v, want %v: %q", got, tc.declined, stderr)
					}
					// The declined copy stays live, so no backup is named for it.
					if strings.Contains(stderr, "preserved only in backup") {
						t.Errorf("a switch by reference backs up no login, so it must not name a backup for it: %q", stderr)
					}
					return
				}
				if !strings.Contains(snap, targetFreshToken) {
					t.Errorf("the target's snapshot must hold the live login: %s", snap)
				}
				if side := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "side"); !strings.Contains(side, sideToken) {
					t.Errorf("the previously active account's snapshot must be untouched: %s", side)
				}
				if !strings.Contains(stderr, targetRefreshed) {
					t.Errorf("the switch must say it refreshed the target's snapshot: %q", stderr)
				}
				for _, unwanted := range []string{"preserved only in backup", "outside kae", "snapshot credential is stale"} {
					if strings.Contains(stderr, unwanted) {
						t.Errorf("a recaptured target must not also be reported as %q: %q", unwanted, stderr)
					}
				}
				for _, pii := range []string{"main-uuid", "@example.com", targetFreshToken} {
					if strings.Contains(stderr, pii) {
						t.Errorf("identity/credential value %q must not reach stderr: %q", pii, stderr)
					}
				}
			})
		})
	}
}
