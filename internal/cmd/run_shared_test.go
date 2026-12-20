package cmd

// kae run tests in shared mode: recapture, refusal to adopt a foreign login
// and the backups a declined recapture leaves behind.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// `run -s`'s own recapture goes through the guards the switch-away recapture
// applies: the owner comparison (codex_attribution_test.go), the mixed-login check
// (credential_conflict_test.go) and the two below. claude's `run -s` copies nothing on
// macOS and its copied plan reaches them elsewhere; these cases use codex (docs/CLI.md
// § kae run Semantics).
//
// The healthy case is first on purpose: it is the positive control that makes the
// refusals mean something. Without it, a recapture that simply never ran would
// satisfy every "the snapshot was not poisoned" assertion below.
func TestRunSharedRecapturesAndKeepsTheRecordedIdentity(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedCodexAccounts(t, app)
	before := recordedIdentity(t, app, "codex", "side")

	const rotated = "rt-side-ROTATED-IN-CHILD"
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, codexAuthFile(app), consistentLogin(conflictAcctSide, rotated)) // an ordinary in-tool refresh
		return 0, nil
	})
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeShared, "codex", "side", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out)

	be := testBackend(t, app)
	if got := snapshotPayload(t, app, be, "codex", "side"); !strings.Contains(got, rotated) {
		t.Fatalf("the child's refreshed credential was not recaptured: %s", got)
	}
	// persistSnapshot writes plan.Identity, which the run paths never set — so this is
	// the assertion that fails if the recapture stops carrying the snapshot's own.
	if id := recordedIdentity(t, app, "codex", "side"); id != before {
		t.Fatalf("the recapture changed the recorded identity: %q, was %q", id, before)
	}
}

// A refresh failed inside the child, so codex left a payload with no refresh token and
// a past deadline. readLiveValues proves only that the artifact exists, so without the
// downgrade refusal the tombstone overwrites a snapshot that still works —
// irrecoverably, since the backup this run took reads the same dead store.
func TestRunSharedRefusesToRecaptureATombstone(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	const good = "codex-main-live"
	writeFile(t, codexAuthFile(app), strings.Replace(codexAuthAt(app, 2*time.Hour), "codex-rt", good, 1))
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "main") })

	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, codexAuthFile(app), codexDeadAuthAt(app, -time.Hour))
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(ctx, app, opts, runModeShared, "codex", "main", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(stderr, "needs a re-login") {
		t.Errorf("expected a warning that the live credential is dead: %q", stderr)
	}
	// A refusal that *can* say the copy is finished must not also preserve it: the pair
	// would offer a two-step to resurrect what the previous sentence declared dead, and
	// spend a backup doing it.
	if strings.Contains(stderr, "preserved only in backup") {
		t.Errorf("nothing worth keeping here, so no backup may be claimed: %q", stderr)
	}
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, meta := range metas {
		if meta.Reason == constants.BackupReasonRunUnattributable {
			t.Errorf("a provably-dead copy must not get a preserved-copy backup: %+v", meta)
		}
	}
	be := testBackend(t, app)
	if got := snapshotPayload(t, app, be, "codex", "main"); !strings.Contains(got, good) {
		t.Fatalf("the tombstone overwrote a usable snapshot: %s", got)
	}
}

// A refusal on this path is only safe because kae backs the declined copy up first.
// `meta` predates the child, so the child's credential lives in the live store alone
// until then — and the restore below overwrites it. Refusing without the backup was a
// logout reported as success.
func TestRunSharedPreservesALoginItDeclinesToAdopt(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	stderr := runDecliningForeignCodex(t, app)

	id := backupIDFromWarning(t, stderr)
	// The message is worthless unless the id it names is a backup that really holds the
	// copy, so read the object rather than trusting the sentence. It is the newest one:
	// the pre-child backup was taken before this and the refusal's after it.
	meta, found, err := backup.Latest(app.Paths.BackupsDir())
	if err != nil || !found {
		t.Fatalf("no backup written: found=%v err=%v", found, err)
	}
	if meta.ID != id {
		t.Fatalf("the refusal named backup %s but the newest is %s", id, meta.ID)
	}
	if !backupHolds(t, app, id, "codex", outsideRefresh) {
		t.Fatalf("backup %s does not hold the login kae declined to adopt", id)
	}
	if strings.Contains(stderr, "could not preserve") {
		t.Errorf("the backup succeeded, so kae must not say it could not preserve it: %q", stderr)
	}
	// It covers only the tool whose recapture was declined, which is what the remedy's
	// scope clause promises.
	if len(meta.Tools) != 1 || meta.Tools[0] != "codex" {
		t.Errorf("the backup must cover only the declined tools, got %v", meta.Tools)
	}
	// And it is a preserved artifact, not an undo target: a bare `kae rollback` must not
	// install the login kae refused to name, even though this is the newest backup.
	code, out := captureStdout(t, func() int {
		return runRollback(ctx, app, commonOpts{Format: formatText}, "")
	})
	mustExit(t, constants.ExitOK, code, out)
	if strings.Contains(out, id) {
		t.Errorf("bare rollback must not target the declined-copy backup %s: %s", id, out)
	}
	if live := readFile(t, codexAuthFile(app)); strings.Contains(live, outsideRefresh) {
		t.Errorf("bare rollback installed the login kae declined to adopt: %s", live)
	}
}

// runDecliningForeignCodex runs `kae run -s codex side` whose child logs in as another
// user of side's workspace, which the owner comparison declines, and returns what the
// run warned.
func runDecliningForeignCodex(t *testing.T, app *App) string {
	t.Helper()
	tc := codexAttributionCases()["different user, same workspace"]
	seedCodexAttribution(t, app, tc)
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, codexAuthFile(app), tc.live)
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, "codex", "side", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out)
	return stderr
}

// backupIDFromWarning extracts the id out of the refusal's second line, which is the
// only place it appears.
func backupIDFromWarning(t *testing.T, stderr string) string {
	t.Helper()
	const marker = "preserved only in backup "
	i := strings.Index(stderr, marker)
	if i < 0 {
		t.Fatalf("no backup named in the refusal: %q", stderr)
	}
	rest := stderr[i+len(marker):]
	if j := strings.IndexAny(rest, " \n"); j >= 0 {
		return rest[:j]
	}
	t.Fatalf("could not read the backup id out of %q", stderr)
	return ""
}

// A child that logged out must not erase the snapshot. The arm that stops it was
// rewritten in this diff (from captureSnapshot's ExitAuthMissing to `!anyPresent`) and
// had no test: for claude the downgrade guard converges on the same answer, so a
// mutation removing it survives — the tool that shows it is one whose rotation is not
// measured, where nothing else declines and persistSnapshot deletes the credential ref.
// codex is that tool.
func TestRunSharedLoggedOutChildKeepsTheSnapshot(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	seedCodex(t, app, "codex-main-token")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "main") })
	seedCodex(t, app, "codex-side-token")
	captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "side") })
	captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "side") })

	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		if err := os.Remove(filepath.Join(app.Env.Home, ".codex", "auth.json")); err != nil {
			t.Fatal(err)
		}
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(ctx, app, opts, runModeShared, "codex", "main", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(stderr, "logged out during the run") {
		t.Errorf("expected the logged-out warning: %q", stderr)
	}
	if got := snapshotPayload(t, app, testBackend(t, app), "codex", "main"); !strings.Contains(got, "codex-main-token") {
		t.Errorf("a logged-out child erased the snapshot: %s", got)
	}
}

// A refusal that cannot name a backup must say the copy is lost rather than imply it
// survives. Unreachable through a command (createBackup would have to fail), so it is
// asserted on the helper directly — the alternative is an untested claim about a
// credential being destroyed.
func TestRecaptureRefusalWithNoBackupSaysTheCopyIsLost(t *testing.T) {
	_, stderr := captureStderr(t, func() int {
		warnRecaptureDeclined("claude", "main", msgf("kae cannot tell"), "", declinedByUse, declinedOneAccount)
		return 0
	})
	if !strings.Contains(stderr, "could not preserve") || !strings.Contains(stderr, "lost once") {
		t.Errorf("want a warning that the declined login is lost: %q", stderr)
	}
	if strings.Contains(stderr, "preserved only in backup") {
		t.Errorf("with no backup, kae must not claim the copy survives: %q", stderr)
	}
	_, withID := captureStderr(t, func() int {
		warnRecaptureDeclined("claude", "main", msgf("kae cannot tell"), "20260101T000000Z", declinedByRun, declinedOneAccount)
		return 0
	})
	if strings.Contains(withID, "could not preserve") {
		t.Errorf("with a backup, kae must not say it could not preserve it: %q", withID)
	}
	// What restoring that backup puts back besides this login differs per caller, so
	// the remedy has to say; without it the sentence is over-precise on `kae use`,
	// where the same rollback reverts every tool the switch touched.
	if want := "preserved only in backup 20260101T000000Z (that backup covers only the tools whose recapture kae declined) — " +
		"to keep it as its own account, run: kae rollback --to 20260101T000000Z, then kae add --no-login claude <account>\n"; !strings.Contains(withID, want) {
		t.Errorf("the remedy must state what else the rollback reverts, in full: want %q in %q", want, withID)
	}
}

// When the only backup left is a preserved copy, the bare-rollback default has nothing it
// may target — and the refusal must name that state rather than claim no backup exists,
// which `kae backup list` would immediately falsify.
//
// The state is **constructed** rather than produced: a declining run used to reach it at
// backup_keep = 1, because the preserved copy is written last and sorts newest, so the
// prune evicted the undo target instead. That is fixed (backup_keep counts undo targets
// only), which leaves this branch as defence for a backups dir something else has thinned
// — so the test removes the run backup by hand rather than relying on a prune that no
// longer misbehaves. Asserted anyway: the branch makes a claim about a credential, and an
// unreachable-today claim is exactly the kind that rots.
func TestBareRollbackWithOnlyAPreservedBackupSaysWhy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	runDecliningForeignCodex(t, app)

	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	// The run wrote both kinds and the prune kept both — which is the F10(a) fix, asserted
	// here because it is the premise of the construction below.
	if len(metas) != 2 {
		t.Fatalf("a declining run must leave the undo target beside the preserved copy; got %+v", metas)
	}
	for _, meta := range metas {
		if meta.Reason == constants.BackupReasonRunUnattributable {
			continue
		}
		if err := os.Remove(filepath.Join(app.Paths.BackupsDir(), meta.ID+".json")); err != nil {
			t.Fatal(err)
		}
	}
	metas, err = backup.List(app.Paths.BackupsDir())
	if err != nil || len(metas) != 1 || metas[0].Reason != constants.BackupReasonRunUnattributable {
		t.Fatalf("construction failed: %+v (err=%v)", metas, err)
	}

	// The refusal is an error, so it lands on stderr.
	code, out, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, "") })
	if code != constants.ExitNotFound {
		t.Fatalf("bare rollback must refuse when nothing is restorable: %d (%s)", code, out)
	}
	if strings.Contains(stderr, "no backups exist yet") {
		t.Errorf("a backup does exist; the message must not deny it: %q", stderr)
	}
	for _, want := range []string{constants.BackupReasonRunUnattributable, "kae backup list", "kae rollback --to"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal must name %q: %q", want, stderr)
		}
	}
}

// backup_keep counts undo targets. A declining run writes two backups and the preserved
// copy sorts newest — it is created last — so counting them alike let it evict the run's
// own backup, leaving the command with nothing a bare rollback could target. At the
// default keep count nothing is pruned at all, which is why this fixture sets it to 1.
func TestDecliningRunKeepsItsUndoTargetAtKeepOne(t *testing.T) {
	app := testApp(t, nil)
	app.Config.Security.BackupKeep = 1
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	runDecliningForeignCodex(t, app)

	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]bool{}
	for _, meta := range metas {
		reasons[meta.Reason] = true
	}
	if !reasons[constants.BackupReasonRun] {
		t.Fatalf("the run's own backup was evicted by the preserved copy: %+v", metas)
	}
	if !reasons[constants.BackupReasonRunUnattributable] {
		t.Fatalf("the preserved copy must survive too: %+v", metas)
	}
	// And a bare rollback finds the undo target rather than refusing.
	code, out := captureStdout(t, func() int { return runRollback(ctx, app, opts, "") })
	mustExit(t, constants.ExitOK, code, out)
}
