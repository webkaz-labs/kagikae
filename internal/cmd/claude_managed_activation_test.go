package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	activationIdentity = `{"accountUuid":"fixture-user","emailAddress":"you@example.com","organizationUuid":"fixture-org"}`
	previousName       = "store-00000000000000000000000000000000"
	nextName           = "store-11111111111111111111111111111111"
)

// activationFixture registers claude/main and returns an app that passes the
// launch checks of activation, with the identity digest of the fixture login.
func activationFixture(t *testing.T) (*App, string) {
	t.Helper()
	app := testApp(t, nil)
	app.Env.LookPath = managedClaudeFixtureLookPath
	t.Chdir(t.TempDir())
	digest := claudeadapter.OAuthIdentityDigest([]byte(activationIdentity))
	if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, "main"), account.Account{
		Tool: constants.ToolClaude, Name: "main", ClaudeIdentityDigest: digest, CapturedAt: app.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	return app, digest
}

// seedActivationGeneration creates generation under the managed login root of
// place, signed in as the fixture identity, and returns its path.
func seedActivationGeneration(t *testing.T, app *App, place, generation string) string {
	t.Helper()
	dir := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(place)), generation)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".claude.json"), `{"oauthAccount":`+activationIdentity+`}`)
	return dir
}

func TestActivateClaudeNativeHomePreservesThePreviousStore(t *testing.T) {
	app, digest := activationFixture(t)
	const name = "main"
	shared := app.Paths.ClaudeSharedRunDir(name)
	root := claudeNativeStoreRoot(shared)
	for _, generation := range []string{previousName, nextName} {
		seedActivationGeneration(t, app, name, generation)
	}
	writeFile(t, filepath.Join(root, previousName, ".credentials.json"), "previous store")
	writeFile(t, filepath.Join(root, nextName, ".credentials.json"), "new store")
	writeFile(t, filepath.Join(root, claudeNativeSelectorName), previousName+"\n")

	previous, err := app.selectedClaudeNativeHome(shared)
	if err != nil || filepath.Base(previous) != previousName {
		t.Fatalf("previous selection = %q, error = %v", previous, err)
	}
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, previous, previous, nextName, "different workspace", nil, nil); err == nil {
		t.Fatal("accepted activation without workspace confirmation")
	}
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, previous, previous, nextName, digest, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, previous, previous, previousName, digest, nil, nil); err == nil {
		t.Fatal("accepted stale activation after the selected path changed")
	}
	selected, err := app.selectedClaudeNativeHome(shared)
	if err != nil || filepath.Base(selected) != nextName {
		t.Fatalf("selected = %q, error = %v", selected, err)
	}
	originalSync := patch.SyncFile
	t.Cleanup(func() { patch.SyncFile = originalSync })
	patch.SyncFile = func(*os.File) error { return errors.New("simulated interruption") }
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, selected, selected, previousName, digest, nil, nil); err == nil {
		t.Fatal("accepted activation after a failed write")
	}
	unchanged, err := app.selectedClaudeNativeHome(shared)
	if err != nil || unchanged != selected {
		t.Fatalf("failed write changed the selection: %q, %v", unchanged, err)
	}
	consent := true
	patch.SyncFile = func(file *os.File) error {
		consent = false
		return originalSync(file)
	}
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, selected, selected, previousName, digest, nil,
		func(context.Context) bool { return consent }); err == nil {
		t.Fatal("accepted activation after automatic maintenance consent was revoked")
	}
	if got, err := app.selectedClaudeNativeHome(shared); err != nil || got != selected {
		t.Fatalf("revocation changed the selected store: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	patch.SyncFile = func(file *os.File) error {
		if !strings.HasPrefix(file.Name(), ".active-") {
			t.Fatalf("unexpected sync before the selector write: %s", file.Name())
		}
		if err := originalSync(file); err != nil {
			return err
		}
		cancel()
		return nil
	}
	if err := app.activateClaudeNativeHome(ctx, app.Paths.DataDir, name, selected, selected, previousName, digest, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("activation canceled during selector sync returned %v", err)
	}
	if unchanged, err := app.selectedClaudeNativeHome(shared); err != nil || unchanged != selected {
		t.Fatalf("cancellation changed the selection: %q, %v", unchanged, err)
	}
	temporary, err := filepath.Glob(filepath.Join(root, ".active-*"))
	if err != nil || len(temporary) != 0 {
		t.Fatalf("temporary selector leaked: %q, %v", temporary, err)
	}
	if got := readFile(t, filepath.Join(root, previousName, ".credentials.json")); got != "previous store" {
		t.Fatal("the previous store was modified")
	}
	if got := readFile(t, filepath.Join(root, nextName, ".credentials.json")); got != "new store" {
		t.Fatal("the new store's credential was modified")
	}

	displaced := root + "-displaced"
	patch.SyncFile = func(file *os.File) error {
		if err := originalSync(file); err != nil {
			return err
		}
		if err := os.Rename(root, displaced); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, nextName), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, claudeNativeSelectorName), nextName+"\n")
		return nil
	}
	if err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, selected, selected, previousName, digest, nil, nil); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("activation returned %v after its root changed", err)
	}
	for _, dir := range []string{root, displaced} {
		if got := readFile(t, filepath.Join(dir, claudeNativeSelectorName)); got != nextName+"\n" {
			t.Fatal("refused activation changed a selector")
		}
	}
}

// The new generation inherits the settings of the login the account used
// until now, which a rename can leave under an earlier name, while the
// selector it replaces is the account's own.
func TestActivationInheritsFromTheReplacedLogin(t *testing.T) {
	const name = "main"
	for _, tc := range []struct {
		name string
		// ownStale selects a generation under the account's own name that is
		// not the login it uses.
		ownStale bool
		// replacedChanged gives the replaced login a local shared setting.
		replacedChanged bool
		wantRefused     bool
	}{
		{name: "first move, own selector empty, replaced login changed", replacedChanged: true, wantRefused: true},
		{name: "rename back, stale own selector changed, replaced login clean", ownStale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, digest := activationFixture(t)
			replaced := seedActivationGeneration(t, app, "alt", previousName)
			if tc.replacedChanged {
				writeFile(t, filepath.Join(replaced, "CLAUDE.md"), "local change")
			}
			own := ""
			root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
			if tc.ownStale {
				stale := seedActivationGeneration(t, app, name, previousName)
				writeFile(t, filepath.Join(stale, "CLAUDE.md"), "local change")
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), previousName+"\n")
				var err error
				if own, err = app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name)); err != nil || own == "" {
					t.Fatalf("own selection = %q, %v", own, err)
				}
			}
			next := seedActivationGeneration(t, app, name, nextName)
			writeFile(t, filepath.Join(next, ".credentials.json"), "new store")
			err := app.activateClaudeNativeHome(t.Context(), app.Paths.DataDir, name, own, replaced, nextName, digest, nil, nil)
			refused := err != nil && exitOf(err) == constants.ExitUnsafeRefused && strings.Contains(err.Error(), "local change")
			if refused != tc.wantRefused || !tc.wantRefused && err != nil {
				t.Fatalf("activation = %v", err)
			}
			selected, selErr := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
			if published := selErr == nil && filepath.Base(selected) == nextName; published == tc.wantRefused {
				t.Fatalf("selection = %q, %v", selected, selErr)
			}
		})
	}
}
