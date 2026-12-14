package cmd

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
)

const (
	refreshedToken  = "sk-ant-oat01-REFRESHED-cccc"
	rolledBackToken = "sk-ant-oat01-ROLLED-BACK-dddd"
)

// expiryIn derives a credential deadline from the app's own clock rather than
// restating it, and every test below takes **three** distinct deadlines from it. Two
// copies given one value compare equal, which stops before the ordering guard the
// test means to exercise — the false pass measured on 2026-08-04.
func expiryIn(app *App, d time.Duration) time.Time { return app.Now().Add(d) }

// codexAuthAt renders a codex auth.json whose access token carries a known expiry.
// codex dates a credential from its JWT `exp`, not from a JSON field, which is why
// this cannot reuse claudeOAuthPayload's shape — the two derivations are per-tool and
// must never be ported across.
func codexAuthAt(app *App, d time.Duration) string {
	return `{"tokens":{"access_token":"` + jwtWithExp(expiryIn(app, d)) +
		`","refresh_token":"codex-rt"}}`
}

// codexDeadAuthAt is the same with **no** refresh token, which is what makes a past
// deadline mean "needs a re-login": with a refresh token and no published refresh
// expiry, needsRelogin has nothing to judge and answers false however old the access
// token is. Tests that need to get past that early return must use this one.
func codexDeadAuthAt(app *App, d time.Duration) string {
	return `{"tokens":{"access_token":"` + jwtWithExp(expiryIn(app, d)) + `","refresh_token":""}}`
}

// writeSnapshotPayload replaces what an account's snapshot holds for its credential,
// which is what a bound-directory harvest or a switch-away recapture leaves there.
// The mechanism that put it there is not what these tests are about, so they state
// the resulting copy directly.
func writeSnapshotPayload(t *testing.T, app *App, tool, accountName, payload string) {
	t.Helper()
	be := testBackend(t, app)
	acc, found, err := account.Load(app.Paths.AccountDir(tool, accountName))
	if err != nil || !found {
		t.Fatalf("load snapshot %s/%s: found=%v err=%v", tool, accountName, found, err)
	}
	art := acc.Artifacts[credentialArtifactName(tool)]
	if !art.Present {
		t.Fatalf("snapshot %s/%s records no credential", tool, accountName)
	}
	if err := be.Set(context.Background(), art.SecretRef, []byte(payload)); err != nil {
		t.Fatal(err)
	}
}

// assertRolledBack is the positive control the quiet-rollback tests need. Each of them
// asserts only the *absence* of a warning, and measured 2026-08-05 all four still passed
// with warnRestoringSupersededCredential replaced by an immediate return — they were
// leaning on other tests in the file to prove it runs at all. This makes each one
// self-sufficient: the rollback demonstrably happened, so the silence is a decision.
func assertRolledBack(t *testing.T, app *App, wantToken string) {
	t.Helper()
	live := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"))
	if !strings.Contains(live, wantToken) {
		t.Fatalf("the rollback did not restore %s, so its silence proves nothing: %s", wantToken, live)
	}
}

// codex's refresh token does not rotate single-use (rotatesSingleUse), so `kae run -s
// codex` always puts the pre-child login back, whichever account was active and
// whatever the child left. claude's `run -s` restores nothing: it copies nothing.
func TestRunSharedCodexRestoresThePreviousLoginWhateverTheChildLeft(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		// child is what the child leaves in the live store; "" leaves it alone.
		child string
	}{
		{"a different account", "main", consistentLogin(conflictAcctMain, "rt-main-CHILD")},
		{"the account that was already active", "side", consistentLogin(conflictAcctSide, "rt-side-CHILD")},
		{"nothing refreshed", "main", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatText}
			seedCodexAccounts(t, app) // side is the active account
			before := readFile(t, codexAuthFile(app))

			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				if tc.child != "" {
					writeFile(t, codexAuthFile(app), tc.child)
				}
				return 0, nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return runRun(ctx, app, opts, runModeShared, "codex", tc.target, []string{"codex"})
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if live := readFile(t, codexAuthFile(app)); live != before {
				t.Fatalf("the previous login was not restored: %s", live)
			}
			if !strings.Contains(stderr, "previous auth state restored") {
				t.Fatalf("the restore must be reported: %q", stderr)
			}
			// The single-use skip is claude's alone, and claude no longer reaches it.
			if strings.Contains(stderr, "was already the active account") {
				t.Fatalf("codex has no single-use refresh token to protect: %q", stderr)
			}
			if tc.child != "" {
				if got := snapshotPayload(t, app, testBackend(t, app), "codex", tc.target); !strings.Contains(got, "-CHILD") {
					t.Fatalf("the child's login was not recaptured: %s", got)
				}
			}
		})
	}
}

func TestSupersedesOrdersByExpiryAlone(t *testing.T) {
	early := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	usable := func(at time.Time) freshness.Info {
		return freshness.Info{Known: true, ExpiresAt: at, HasRefresh: true}
	}
	cases := []struct {
		name string
		a, b freshness.Info
		want bool
	}{
		{"later beats earlier", usable(late), usable(early), true},
		{"earlier loses to later", usable(early), usable(late), false},
		// Equal deadlines are the same copy as far as kae can tell, and "not newer"
		// is what keeps a no-op restore from being treated as destructive.
		{"equal is not later", usable(early), usable(early), false},
		// b degrading to the zero cutoff: a copy with no comparable deadline loses to
		// any usable one.
		{"unreadable b loses", usable(early), freshness.Info{}, true},
		{"tombstoned b loses", usable(early), freshness.Info{Known: true, Revoked: true, ExpiresAt: late}, true},
		{"undated b loses", usable(early), freshness.Info{Known: true}, true},
		// The a-side guard. Only the `Revoked` row is killable, and that is a property
		// of the arithmetic rather than a gap: the cutoff floor *is* the zero time, so a
		// zero `ExpiresAt` is never `After` it and the `Known`/`IsZero` rows answer false
		// with or without their guards (measured 2026-08-05, the same reason the `IsZero`
		// half is documented as unobservable on readLiveCredential). They are kept as a
		// statement of the contract, not as assertions that can fail. A tombstone is a
		// fully-formed payload, so presence proves nothing — that row does the work.
		{"unreadable a never wins", freshness.Info{}, freshness.Info{}, false},
		{"tombstoned a never wins", freshness.Info{Known: true, Revoked: true, ExpiresAt: late}, usable(early), false},
		{"undated a never wins", freshness.Info{Known: true}, freshness.Info{}, false},
	}
	for _, c := range cases {
		if got := supersedes(c.a, c.b); got != c.want {
			t.Errorf("%s: supersedes = %v, want %v", c.name, got, c.want)
		}
	}
}

// The laundering path: `kae rollback` deliberately puts an *older* copy in the live
// store, and the switch-away recapture used to file it over the snapshot — which by
// then held the only copy that could still refresh. recaptureWouldDowngrade's
// usability test cannot see this: both copies are usable, they differ only in order.
func TestSwitchAwayKeepsASnapshotNewerThanTheLiveStore(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")

	captureClaudeAt(t, app, "side", sideToken, expiryIn(app, 2*time.Hour))
	enrollClaudeManagedLogin(t, app, "side", "side")
	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 3*time.Hour))
	// What a rollback leaves: an older copy of main's own login in the live store,
	// with main's identity cache still beside it (so attribution confirms and only
	// the ordering separates the two).
	writeFile(t, credsPath, claudeOAuthPayload(rolledBackToken, expiryIn(app, 1*time.Hour)))

	code, _, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	if code != constants.ExitOK {
		t.Fatalf("switch failed: %d (%s)", code, stderr)
	}
	snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main")
	if !strings.Contains(snap, mainToken) {
		t.Fatalf("the later snapshot copy was overwritten: %s", snap)
	}
	if strings.Contains(snap, rolledBackToken) {
		t.Fatalf("the older live copy was recaptured over it: %s", snap)
	}
	if !strings.Contains(stderr, "holds a later claude credential than the live store") {
		t.Fatalf("the refusal must be reported: %q", stderr)
	}
}

// `kae rollback` restores a credential kae recorded earlier. When something has
// refreshed that account since — and been harvested back into its snapshot — the
// recorded copy is the one that can no longer refresh, so "Rolled back to" alone
// would be a success report for a rejected token.
func TestRollbackWarnsWhenTheSnapshotHoldsALaterCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	// side is deliberately *later* than what the backup will record for main. Giving the
	// two the same deadline made the live candidate lose on a tie, so this test proved
	// nothing about attribution and the snapshot branch would have been chosen either way
	// (review finding, measured 2026-08-05).
	captureClaudeAt(t, app, "side", sideToken, expiryIn(app, 4*time.Hour))
	enrollClaudeManagedLogin(t, app, "side", "side")
	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 2*time.Hour))
	// A backup that recorded the live main login, so active_before names main, and
	// then a switch away.
	recorded := backupClaudeCredential(t, app)
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	mustExit(t, constants.ExitOK, code, out)
	// A bound directory refreshed main and the harvest brought that copy back.
	writeSnapshotPayload(t, app, constants.ToolClaude, "main",
		claudeOAuthPayload(refreshedToken, expiryIn(app, 3*time.Hour)))

	code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, recorded.ID) })
	if code != constants.ExitOK {
		t.Fatalf("rollback must still happen: %d (%s)", code, stderr)
	}
	if !strings.Contains(stderr, "than the one in snapshot claude/main") {
		t.Fatalf("the superseded restore must be reported: %q", stderr)
	}
	// Branch-specific remedy: the newer copy survives the rollback in the snapshot,
	// so applying it is one switch away — naming the pre-rollback backup here would
	// send the user to a copy that is not the newest.
	if !strings.Contains(stderr, "kae use claude main") {
		t.Fatalf("the snapshot remedy must be named: %q", stderr)
	}
}

// The other source: main stayed active and the tool refreshed in place with nothing
// harvesting it, so the newer copy is in the live store the rollback overwrites.
func TestRollbackWarnsWhenTheLiveStoreHoldsALaterCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")

	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 2*time.Hour))
	// The backup records main both as the active account and as the credential.
	backupClaudeCredential(t, app)
	writeFile(t, credsPath, claudeOAuthPayload(refreshedToken, expiryIn(app, 3*time.Hour)))

	code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, "") })
	if code != constants.ExitOK {
		t.Fatalf("rollback must still happen: %d (%s)", code, stderr)
	}
	if !strings.Contains(stderr, "than the one in the live store") {
		t.Fatalf("the superseded restore must be reported: %q", stderr)
	}
	if !strings.Contains(stderr, "the newer copy is left only in backup") {
		t.Fatalf("the pre-rollback backup must be named: %q", stderr)
	}
	// Not the snapshot branch: the snapshot holds the same copy the backup recorded,
	// so telling the user to apply it would achieve nothing.
	if strings.Contains(stderr, "kae use claude main") {
		t.Fatalf("the wrong remedy was offered: %q", stderr)
	}
}

// Both places can hold a later copy at once, and then the remedy has to name the
// live store: that is the copy the rollback overwrites, so afterwards only the
// pre-rollback backup still has it. Naming the snapshot would send the user to a copy
// that is not the newest.
func TestRollbackPrefersTheLiveStoreWhenItIsTheNewestCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")

	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 1*time.Hour))
	backupClaudeCredential(t, app)
	// A bound directory's copy was harvested back, and the real home then refreshed
	// past it — three distinct deadlines, so the two candidates cannot tie.
	writeSnapshotPayload(t, app, constants.ToolClaude, "main",
		claudeOAuthPayload(rolledBackToken, expiryIn(app, 2*time.Hour)))
	writeFile(t, credsPath, claudeOAuthPayload(refreshedToken, expiryIn(app, 3*time.Hour)))

	code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, "") })
	if code != constants.ExitOK {
		t.Fatalf("rollback must still happen: %d (%s)", code, stderr)
	}
	if !strings.Contains(stderr, "than the one in the live store") {
		t.Fatalf("the live store holds the newest copy and must be named: %q", stderr)
	}
	if strings.Contains(stderr, "kae use claude main") {
		t.Fatalf("the snapshot remedy names a copy that is not the newest: %q", stderr)
	}
}

// The other direction, which is what makes the two candidates a comparison rather
// than a priority list: the live store is newer than the backup but the snapshot is
// newer still, so the newest copy survives the rollback and `kae use` is the remedy.
// Naming the pre-rollback backup here would point at a copy that is not the newest.
func TestRollbackPrefersTheSnapshotWhenItIsTheNewestCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")

	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 1*time.Hour))
	backupClaudeCredential(t, app)
	writeFile(t, credsPath, claudeOAuthPayload(refreshedToken, expiryIn(app, 2*time.Hour)))
	writeSnapshotPayload(t, app, constants.ToolClaude, "main",
		claudeOAuthPayload(rolledBackToken, expiryIn(app, 3*time.Hour)))

	code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, "") })
	if code != constants.ExitOK {
		t.Fatalf("rollback must still happen: %d (%s)", code, stderr)
	}
	if !strings.Contains(stderr, "than the one in snapshot claude/main") {
		t.Fatalf("the snapshot holds the newest copy and must be named: %q", stderr)
	}
	if strings.Contains(stderr, "the newer copy is left only in backup") {
		t.Fatalf("the newest copy survives the rollback, so it is not backup-only: %q", stderr)
	}
}

// The other refusal recaptureWouldDowngrade carries, which had no test in the suite
// at all (measured by mutation, 2026-08-05): claude's tombstone is a fully-formed
// payload with a future deadline, so only the usability test separates it from a
// healthy copy, and recapturing it would overwrite a snapshot that still works.
func TestSwitchAwayKeepsAUsableSnapshotOverATombstone(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	now := app.Now()

	captureClaudeAt(t, app, "side", sideToken, expiryIn(app, 2*time.Hour))
	enrollClaudeManagedLogin(t, app, "side", "side")
	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 2*time.Hour))
	// Blank tokens with both deadlines already past: usable-looking structure, nothing
	// left to authenticate or refresh with.
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), fmt.Sprintf(
		`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":%d,"refreshTokenExpiresAt":%d}}`,
		now.Add(-2*time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli(),
	))

	code, _, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") })
	if code != constants.ExitOK {
		t.Fatalf("switch failed: %d (%s)", code, stderr)
	}
	snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main")
	if !strings.Contains(snap, mainToken) {
		t.Fatalf("a usable snapshot was overwritten by a dead live copy: %s", snap)
	}
	if !strings.Contains(stderr, "needs a re-login while snapshot claude/main still holds a usable one") {
		t.Fatalf("the refusal must be reported: %q", stderr)
	}
}

// The backend-read arm, which no command-level test can reach: a backend that errors
// rather than reporting the payload absent. Left unguarded, an errored read would hand
// the comparison a zero cutoff and skip the restore.
func TestReadRecordedCredentialRefusesAnErroringBackend(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 2*time.Hour))
	meta := backupClaudeCredential(t, app)

	// Positive first: through a working backend the same backup reads as both present and
	// orderable, so a false below cannot come from the fixture being wrong.
	if rec := readRecordedCredential(ctx, testBackend(t, app), meta, constants.ToolClaude); !rec.Present || !rec.Orderable() {
		t.Fatalf("the backup must record an orderable credential for this test to mean anything: %+v", rec)
	}
	if rec := readRecordedCredential(ctx, secrettest.FailingBackend{GetErr: secrettest.ErrBackendDown}, meta, constants.ToolClaude); rec.Present || rec.Orderable() {
		t.Fatalf("a payload kae could not read is not a credential worth comparing: %+v", rec)
	}
}
