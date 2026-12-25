package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const (
	inPlaceNewAccess   = "fixture-new-access"
	inPlaceNewRefresh  = "fixture-new-refresh"
	inPlaceOtherAccess = "fixture-other-access"
	signedOutClaude    = `{"mcpOAuth": {"server": "<kept & as it is>"},  "claudeAiOauth": {"accessToken": "", "refreshToken": "", "expiresAt": 0}, "later": [1, 2]}`
)

// claudeItemsFake is the login Keychain of a test: the managed login items by service.
// Claude Code's part is played by calls to set.
type claudeItemsFake struct {
	t      *testing.T
	base   time.Time
	items  map[string]claudeItemFake
	serial int
	// writes counts what kae wrote. afterWrite runs after each write, readError and
	// writeError replace an answer when they return an error.
	writes     int
	afterWrite func(service string)
	readError  func(service string) error
	writeError func(ctx context.Context) error
	onWrite    func(raw string)
	// reads counts the reads of each item's content.
	reads map[string]int
}

type claudeItemFake struct {
	raw      string
	revision keychain.LoginItemRevision
}

func (f *claudeItemsFake) set(service, raw string) {
	f.serial++
	f.items[service] = claudeItemFake{raw, keychain.LoginItemRevision{
		Identity: [32]byte{byte(len(service)), service[len(service)-1]}, Modified: f.base.Add(time.Duration(f.serial) * time.Second),
	}}
}

func (f *claudeItemsFake) Run(ctx context.Context, req proc.Request) proc.Result {
	f.t.Helper()
	if req.Name != "security" || len(req.Args) != 8 || !slices.Equal(req.Args[:3], []string{"add-generic-password", "-U", "-s"}) || req.Args[4] != "-a" || req.Args[6] != "-w" {
		f.t.Fatalf("unexpected command %s with %d arguments", req.Name, len(req.Args))
	}
	if _, limited := ctx.Deadline(); !limited || ctx.Err() != nil {
		f.t.Errorf("the write has no limit of its own or a finished context: %v", ctx.Err())
	}
	if f.onWrite != nil {
		f.onWrite(req.Args[7])
	}
	if f.writeError != nil {
		if err := f.writeError(ctx); err != nil {
			return proc.Result{Err: err}
		}
	}
	f.writes++
	f.set(req.Args[3], req.Args[7])
	if f.afterWrite != nil {
		f.afterWrite(req.Args[3])
	}
	return proc.Result{}
}

// inPlaceFixture is claude/main with a dedicated Chrome profile and a selected managed
// login whose item Claude Code emptied.
type inPlaceFixture struct {
	app     *App
	capture account.Account
	home    string
	item    string
	fake    *claudeItemsFake
	staged  []string
}

func inPlaceClaudeItem(access, organization string, app *App) string {
	return fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":%q,"expiresAt":%d,"refreshTokenExpiresAt":%d,"scopes":["user:inference","user:profile"],"subscriptionType":"max","accountUuid":"fixture-user","organizationUuid":%q},"stagedOnly":true}`,
		access, inPlaceNewRefresh, app.Now().Add(time.Hour).UnixMilli(), app.Now().Add(30*24*time.Hour).UnixMilli(), organization)
}

func newInPlaceFixture(t *testing.T) *inPlaceFixture {
	t.Helper()
	app, capture, home := selectedClaudeDeadlineFixture(t)
	t.Chdir(t.TempDir())
	app.Paths.DataDir = canonicalPath(t, app.Paths.DataDir)
	if !app.provisionDedicatedChromeSelection(t.Context(), capture.Tool, capture.Name) {
		t.Fatal("could not prepare the dedicated profile")
	}
	profile := app.reloginChromeProfile(capture.Tool, capture.Name)
	writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")

	f := &inPlaceFixture{app: app, capture: capture, home: home, item: claude.NativeConfigKeychainNamespace(home)}
	f.fake = &claudeItemsFake{t: t, base: app.Now().Add(-time.Hour), items: map[string]claudeItemFake{}, reads: map[string]int{}}
	f.fake.set(f.item, signedOutClaude)
	useProc(app, f.fake)
	app.sleepForTest = func(time.Duration) {}
	app.claudeRenewal = &claudeRenewalStores{managedLogin: func(ctx context.Context, service, _ string) ([]byte, bool, error) {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		f.fake.reads[service]++
		if f.fake.readError != nil {
			if err := f.fake.readError(service); err != nil {
				return nil, false, err
			}
		}
		item, ok := f.fake.items[service]
		if !ok {
			return nil, false, errors.New("fixture: no item")
		}
		return []byte(item.raw), true, nil
	}}
	revision, deadline, remove := selectedClaudeBrowserRevision, reloginClaudeDeadline, removeStagedClaudeItem
	t.Cleanup(func() {
		selectedClaudeBrowserRevision, reloginClaudeDeadline, removeStagedClaudeItem = revision, deadline, remove
	})
	removeStagedClaudeItem = func(_ context.Context, _ *App, home string) error {
		delete(f.fake.items, claude.NativeConfigKeychainNamespace(home))
		return nil
	}
	selectedClaudeBrowserRevision = func(_ context.Context, _ *App, home string) (keychain.LoginItemRevision, error) {
		item, ok := f.fake.items[claude.NativeConfigKeychainNamespace(home)]
		if !ok {
			return keychain.LoginItemRevision{}, fs.ErrNotExist
		}
		return item.revision, nil
	}
	reloginClaudeDeadline = func(context.Context, *App, string, string) (claude.LoginDeadline, error) {
		return claude.LoginDeadline{Reported: true, Latest: app.Now().Add(30 * 24 * time.Hour)}, nil
	}
	stubClaudeDeadlineRevisionFromSelected(t)
	run := runner.RunWithEnv
	t.Cleanup(func() { runner.RunWithEnv = run })
	runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
		if req.Name != "/usr/bin/security" || len(req.Args) != 5 || req.Args[0] != "find-generic-password" {
			t.Fatalf("unexpected command %s %q", req.Name, req.Args)
		}
		if _, ok := f.fake.items[req.Args[2]]; !ok {
			return "", keychain.NotFoundMarker, 44
		}
		return "", "", 0
	}
	return f
}

// stage is the official client of an approval: it stores the login of organization in
// a new directory's item. during runs while the person approves.
func (f *inPlaceFixture) stage(t *testing.T, organization string, during func(staged string)) claudeNativeLoginStage {
	return func(ctx context.Context, _ string, _ adapter.Env, home string, _ func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		f.staged = append(f.staged, home)
		record := strings.Replace(claudeOAuthAccount("fixture-user", "you@example.com"), "org-1", organization, 1)
		writeFile(t, filepath.Join(home, claudeRunConfigName), `{"oauthAccount":`+record+`}`)
		service := claude.NativeConfigKeychainNamespace(home)
		f.fake.set(service, inPlaceClaudeItem(inPlaceNewAccess, organization, f.app))
		if during != nil {
			during(service)
		}
		discard := func(ctx context.Context) error {
			if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
				return err
			}
			delete(f.fake.items, service)
			return nil
		}
		return claude.BrowserLoginIdentity{Email: "you@example.com", WorkspaceDigest: claude.OAuthIdentityDigest([]byte(record))}, discard, nil
	}
}

// openConversation holds what a conversation of kae run holds, until the test ends.
func (f *inPlaceFixture) openConversation(t *testing.T) {
	t.Helper()
	runtime, err := f.app.acquireNamedSharedLock(claudeSharedRunLockName(f.capture.Name), claudeSharedRunBusy, f.capture.Name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runtime.Release() })
	native, err := f.app.acquireClaudeNativeLease(t.Context(), f.capture.Name, true, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { native.Release() })
}

// stores is every file kae keeps of the managed logins, but the deadline record.
func (f *inPlaceFixture) stores(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(filepath.Dir(f.home), func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			files[path] = "directory"
		case strings.HasPrefix(entry.Name(), "login-deadline"):
		default:
			files[path] = readFile(t, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameStores(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, content := range a {
		if other, ok := b[path]; !ok || other != content {
			return false
		}
	}
	return true
}

func (f *inPlaceFixture) selected(t *testing.T) string {
	t.Helper()
	home, err := f.app.selectedClaudeNativeHome(f.app.Paths.ClaudeSharedRunDir(f.capture.Name))
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// checkReplaced requires the item to hold the approved login with every other byte as
// Claude Code left it, the stores as they were and no staged login.
func (f *inPlaceFixture) checkReplaced(t *testing.T, stores map[string]string) {
	t.Helper()
	got := f.fake.items[f.item].raw
	before, _, _ := strings.Cut(signedOutClaude, `{"accessToken"`)
	if !strings.HasPrefix(got, before) || !strings.HasSuffix(got, `, "later": [1, 2]}`) ||
		!strings.Contains(got, inPlaceNewAccess) || !strings.Contains(got, inPlaceNewRefresh) || strings.Contains(got, "stagedOnly") {
		t.Fatalf("the item does not hold only a new claudeAiOauth: %s", got)
	}
	if after := f.stores(t); !sameStores(stores, after) {
		t.Fatalf("the stores changed:\nbefore %v\nafter  %v", stores, after)
	}
	f.checkNoStagedLogin(t)
}

func (f *inPlaceFixture) checkNoStagedLogin(t *testing.T) {
	t.Helper()
	for _, home := range f.staged {
		if _, err := os.Lstat(home); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the staged directory remains: %v", err)
		}
		if _, ok := f.fake.items[claude.NativeConfigKeychainNamespace(home)]; ok {
			t.Error("the staged item remains")
		}
	}
}

// checkNoMark requires that no generation is marked for removal.
func (f *inPlaceFixture) checkNoMark(t *testing.T) {
	t.Helper()
	marks, err := filepath.Glob(filepath.Join(filepath.Dir(f.home), claudeMovingLoginPrefix+"*"))
	if err != nil || len(marks) != 0 {
		t.Fatalf("generations marked for removal: %v, %v", marks, err)
	}
}

func checkNoClaudeSecret(t *testing.T, output string) {
	t.Helper()
	for _, secret := range []string{inPlaceNewAccess, inPlaceNewRefresh, inPlaceOtherAccess, "fixture-user", "you@example.com"} {
		if strings.Contains(output, secret) {
			t.Errorf("the output carries %q: %s", secret, output)
		}
	}
}

// A person's relogin beside an open conversation puts the approved login into the
// signed-out item, or, whenever kae cannot prove that this loses nothing, leaves that
// item as it is and selects a new store.
func TestClaudeReloginIntoASignedOutStore(t *testing.T) {
	const inPlace, newStore, refused = "in place", "new store", "refused"
	unreadable := errors.New("fixture: a dialog")
	for _, tc := range []struct {
		name string
		want string
		// before runs on the ready fixture, during at the approval.
		before func(t *testing.T, f *inPlaceFixture)
		during func(f *inPlaceFixture, staged string)
		// organization is the approved login's, org-1 when empty.
		organization string
		writes       int
		text         bool
		exit         int
		stderr       string
		// moved: something other than kae changed the item.
		moved bool
	}{
		{name: "signed out", want: inPlace, writes: 1},
		{name: "signed out, text", want: inPlace, writes: 1, text: true},
		{name: "text of a new store", want: newStore, text: true, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
		}},
		{name: "the login works", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
		}},
		{name: "no item", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) { delete(f.fake.items, f.item) }},
		{name: "partly empty", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.set(f.item, strings.Replace(signedOutClaude, `"refreshToken": ""`, `"refreshToken": "fixture-other-refresh"`, 1))
		}},
		{name: "expiry kept", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.set(f.item, strings.Replace(signedOutClaude, `"expiresAt": 0`, `"expiresAt": 1`, 1))
		}},
		{name: "unreadable", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.readError = func(service string) error {
				if service == f.item {
					return unreadable
				}
				return nil
			}
		}},
		{name: "unreadable after the approval", want: newStore, during: func(f *inPlaceFixture, _ string) {
			f.fake.readError = func(service string) error {
				if service == f.item {
					return unreadable
				}
				return nil
			}
		}},
		{name: "a credential file beside it", want: newStore, before: func(t *testing.T, f *inPlaceFixture) {
			writeFile(t, filepath.Join(f.home, ".credentials.json"), "{}")
		}},
		{name: "a directory of another account", want: newStore, before: func(t *testing.T, f *inPlaceFixture) {
			writeFile(t, filepath.Join(f.home, claudeRunConfigName), `{"oauthAccount":`+claudeOAuthAccount("other-user", "side@example.com")+`}`)
		}},
		{name: "signed in again during the approval", want: newStore, moved: true, during: func(f *inPlaceFixture, _ string) {
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
		}},
		{name: "another organization signed in during the approval", want: newStore, moved: true, during: func(f *inPlaceFixture, _ string) {
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-2", f.app))
		}},
		{name: "partly empty during the approval", want: newStore, moved: true, during: func(f *inPlaceFixture, _ string) {
			f.fake.set(f.item, strings.Replace(signedOutClaude, `"refreshToken": ""`, `"refreshToken": "fixture-other-refresh"`, 1))
		}},
		{name: "written again empty during the approval", want: inPlace, writes: 1, during: func(f *inPlaceFixture, _ string) {
			f.fake.set(f.item, signedOutClaude)
		}},
		{name: "unreadable approved login", want: newStore, during: func(f *inPlaceFixture, staged string) {
			f.fake.readError = func(service string) error {
				if service == staged {
					return unreadable
				}
				return nil
			}
		}},
		{name: "approved item of another organization", want: newStore, during: func(f *inPlaceFixture, staged string) {
			f.fake.set(staged, inPlaceClaudeItem(inPlaceNewAccess, "org-2", f.app))
		}},
		{name: "approved item without an owner", want: newStore, during: func(f *inPlaceFixture, staged string) {
			raw := inPlaceClaudeItem(inPlaceNewAccess, "org-1", f.app)
			f.fake.set(staged, strings.Replace(raw, "accountUuid", "unknownUuid", 1))
		}},
		{name: "the write fails", want: newStore, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.writeError = func(context.Context) error { return unreadable }
		}},
		{name: "the write fails and a client writes the item", want: newStore, moved: true, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.writeError = func(context.Context) error { f.fake.set(f.item, signedOutClaude); return unreadable }
		}},
		{name: "a client renews the login", want: newStore, during: func(f *inPlaceFixture, _ string) {
			mkdirs(f.fake.t, filepath.Join(f.home, claude.UpstreamRefreshLock))
		}},
		{name: "unreadable at first after the write", want: inPlace, writes: 1, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.afterWrite = func(string) {
				failures := 0
				f.fake.readError = func(string) error {
					if failures++; failures <= 3 {
						return unreadable
					}
					return nil
				}
			}
		}},
		{name: "another account approved", want: refused, organization: "org-2", exit: constants.ExitUnsafeRefused},
		{name: "emptied again after the write", want: inPlace, writes: 2, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.afterWrite = func(service string) {
				if f.fake.writes == 1 {
					f.fake.set(service, signedOutClaude)
				}
			}
		}},
		{name: "emptied after both writes", want: newStore, writes: 2, moved: true, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.afterWrite = func(service string) { f.fake.set(service, signedOutClaude) }
		}},
		{name: "unreadable after the write", want: refused, writes: 1, exit: constants.ExitAuthMissing, before: func(_ *testing.T, f *inPlaceFixture) {
			f.fake.afterWrite = func(string) { f.fake.readError = func(string) error { return unreadable } }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			if tc.before != nil {
				tc.before(t, f)
			}
			f.openConversation(t)
			stores, item := f.stores(t), f.fake.items[f.item]
			selector := filepath.Join(filepath.Dir(f.home), claudeNativeSelectorName)
			published, err := os.Lstat(selector)
			if err != nil {
				t.Fatal(err)
			}
			organization, format := tc.organization, formatJSON
			if organization == "" {
				organization = "org-1"
			}
			if tc.text {
				format = formatText
			}
			stage := f.stage(t, organization, func(staged string) {
				if tc.during != nil {
					tc.during(f, staged)
				}
			})
			code, stdout, stderr := captureBoth(t, func() int {
				return runNamedClaudeRelogin(t.Context(), f.app, commonOpts{Format: format}, f.capture.Name, constants.ReloginScopeSharedRun, stage)
			})
			checkNoClaudeSecret(t, stdout+stderr)
			mustExit(t, tc.exit, code, stdout+stderr)
			if f.fake.writes != tc.writes {
				t.Fatalf("kae wrote %d times, want %d", f.fake.writes, tc.writes)
			}
			if tc.want != inPlace && tc.writes == 0 && !tc.moved && f.fake.items[f.item] != item {
				t.Fatal("kae changed the item")
			}
			f.checkNoMark(t)
			switch tc.want {
			case inPlace:
				f.checkReplaced(t, stores)
				if info, err := os.Lstat(selector); err != nil || os.SameFile(info, published) {
					t.Fatalf("the selection was not published again for its login time: %v", err)
				}
				if observed := f.app.readClaudeLoginObservation(t.Context(), f.capture, f.app.Now()); observed == nil || observed.State != constants.ClaudeLoginDated {
					t.Fatalf("the renewed login's deadline was not recorded: %+v", observed)
				}
			case newStore:
				if got := f.selected(t); len(f.staged) != 1 || got != f.staged[0] {
					t.Fatalf("selected %s, want the staged store %v", got, f.staged)
				}
			case refused:
				if after := f.stores(t); !sameStores(stores, after) {
					t.Fatalf("the refused relogin changed the stores: %v", after)
				}
				f.checkNoStagedLogin(t)
				return
			}
			if tc.text {
				if continues := strings.Contains(stdout, "wait about a minute, then send your next message"); continues != (tc.want == inPlace) ||
					strings.Contains(stdout, "keep their previous login") == continues {
					t.Fatalf("wrong text for %s: %s", tc.want, stdout)
				}
				return
			}
			if report := decodeReport[managedClaudeSelectionReport](t, stdout, "relogin_claude_managed_report"); report.LoginReplacedInPlace != (tc.want == inPlace) {
				t.Fatalf("report = %+v, want %s", report, tc.want)
			}
		})
	}
}

// A staged login that stays after the move is a warning that says how to remove it, and
// the next relogin removes it: not the store selected, nor one that carries no mark.
func TestClaudeReloginInPlaceRemovesAStagedStoreThatStayed(t *testing.T) {
	f := newInPlaceFixture(t)
	stage := f.stage(t, "org-1", nil)
	relogin := func(stage claudeNativeLoginStage) (inPlace bool, stderr string) {
		var err error
		_, stderr = captureStderr(t, func() int {
			inPlace, err = f.app.reloginManagedClaude(t.Context(), f.capture.Name, stage, false)
			return 0
		})
		if err != nil {
			t.Fatal(err)
		}
		return inPlace, stderr
	}
	inPlace, stderr := relogin(func(ctx context.Context, binary string, env adapter.Env, home string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		identity, _, err := stage(ctx, binary, env, home, open)
		return identity, func(context.Context) error { return os.ErrPermission }, err
	})
	left := f.staged[0]
	service := claude.NativeConfigKeychainNamespace(left)
	if !inPlace || !strings.Contains(stderr, "could not remove the temporary copy") || !strings.Contains(stderr, service) || !strings.Contains(stderr, left) {
		t.Fatalf("in place %t: %q", inPlace, stderr)
	}
	if f.selected(t) != f.home || !strings.Contains(f.fake.items[f.item].raw, inPlaceNewAccess) || f.fake.items[service].raw == "" {
		t.Fatal("the renewed login is not the selected one, or its copy is gone")
	}
	other := filepath.Join(filepath.Dir(f.home), "store-"+strings.Repeat("a", 32))
	writeFile(t, filepath.Join(other, claudeRunConfigName), "{}")

	if inPlace, stderr := relogin(f.stage(t, "org-1", nil)); inPlace || strings.Contains(stderr, "temporary copy") {
		t.Fatalf("in place %t: %q", inPlace, stderr)
	}
	if _, err := os.Lstat(left); !errors.Is(err, fs.ErrNotExist) || f.fake.items[service].raw != "" {
		t.Fatalf("the copy remains: %v", err)
	}
	if f.selected(t) != f.staged[1] || !strings.Contains(f.fake.items[f.item].raw, inPlaceNewAccess) || readFile(t, filepath.Join(other, claudeRunConfigName)) != "{}" {
		t.Fatal("the relogin removed or kept another store than the copy")
	}
	f.checkNoMark(t)
}

// A store that a relogin marked and that is selected all the same is in use.
func TestClaudeReloginKeepsAMarkedStoreThatIsSelected(t *testing.T) {
	f := newInPlaceFixture(t)
	item := f.fake.items[f.item]
	if err := f.app.markMovingClaudeLogin(t.Context(), f.capture.Name, f.home); err != nil {
		t.Fatal(err)
	}
	f.app.removeMovedClaudeLogins(t.Context(), f.capture.Name)
	if f.selected(t) != f.home || f.fake.items[f.item] != item {
		t.Fatal("the selected store was removed")
	}
}

// Right before the write kae checks that the login is still the selected one.
func TestClaudeReloginInPlaceWritesOnlyTheSelectedStore(t *testing.T) {
	f := newInPlaceFixture(t)
	item := f.fake.items[f.item]
	other := "store-" + strings.Repeat("b", 32)
	stage := f.stage(t, "org-1", func(string) {
		mkdirs(t, filepath.Join(filepath.Dir(f.home), other))
		writeFile(t, filepath.Join(filepath.Dir(f.home), claudeNativeSelectorName), other+"\n")
	})
	if inPlace, err := f.app.reloginManagedClaude(t.Context(), f.capture.Name, stage, false); inPlace || err == nil {
		t.Fatalf("in place %t, %v", inPlace, err)
	}
	if f.fake.writes != 0 || f.fake.items[f.item] != item || filepath.Base(f.selected(t)) != other {
		t.Fatalf("%d writes, selected %s", f.fake.writes, f.selected(t))
	}
	f.checkNoStagedLogin(t)
}

// A write stopped at its limit may still arrive: kae reads until the item holds it.
func TestClaudeReloginInPlaceWaitsForAWriteStoppedAtItsLimit(t *testing.T) {
	f := newInPlaceFixture(t)
	stores := f.stores(t)
	var handed string
	f.fake.onWrite = func(raw string) { handed = raw }
	f.fake.writeError = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	polls := 0
	f.app.sleepForTest = func(time.Duration) {
		if polls++; polls == 2 {
			f.fake.set(f.item, handed)
		}
	}
	stage := f.stage(t, "org-1", nil)
	synctest.Test(t, func(t *testing.T) {
		if inPlace, err := f.app.reloginManagedClaude(t.Context(), f.capture.Name, stage, false); err != nil || !inPlace || polls != 2 {
			t.Fatalf("in place %t after %d polls, %v", inPlace, polls, err)
		}
	})
	f.checkReplaced(t, stores)
}

// A relogin stopped while it writes still reads the item back and removes the staged
// login, so the login lives in one store.
func TestClaudeReloginInPlaceFinishesAWriteThatAStopInterrupts(t *testing.T) {
	f := newInPlaceFixture(t)
	stores := f.stores(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	f.fake.afterWrite = func(string) { stop() }
	inPlace, err := f.app.reloginManagedClaude(ctx, f.capture.Name, f.stage(t, "org-1", nil), false)
	if err != nil || !inPlace || f.fake.writes != 1 {
		t.Fatalf("in place %t after %d writes, %v", inPlace, f.fake.writes, err)
	}
	f.checkReplaced(t, stores)
}

// An account renamed after its login keeps the place its login lives in: the store did
// not move.
func TestClaudeReloginInPlaceKeepsTheLoginPlaceOfARenamedAccount(t *testing.T) {
	f := newInPlaceFixture(t)
	renamed := f.capture
	renamed.Name = "alt"
	if err := account.Save(f.app.Paths.AccountDir(renamed.Tool, renamed.Name), renamed); err != nil {
		t.Fatal(err)
	}
	if !f.app.provisionDedicatedChromeSelection(t.Context(), renamed.Tool, renamed.Name) {
		t.Fatal("could not prepare the dedicated profile")
	}
	places := map[string]state.ClaudeLoginPlace{renamed.Name: {From: f.capture.Name}}
	st := state.New()
	st.ClaudeLoginPlaces = places
	if err := state.Save(f.app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	stores := f.stores(t)
	inPlace, err := f.app.reloginManagedClaude(t.Context(), renamed.Name, f.stage(t, "org-1", nil), true)
	if err != nil || !inPlace {
		t.Fatalf("in place %t, %v", inPlace, err)
	}
	f.checkReplaced(t, stores)
	if st, err := f.app.loadState(); err != nil || st.ClaudeLoginPlaces[renamed.Name] != places[renamed.Name] {
		t.Fatalf("login places = %+v, %v", st.ClaudeLoginPlaces, err)
	}
}

// uncarriedSettings makes the selected store hold a setting that a new store cannot take.
func (f *inPlaceFixture) uncarriedSettings(t *testing.T) {
	t.Helper()
	const key = "login:11111111-1111-1111-1111-111111111111:22222222-2222-2222-2222-222222222222>login:33333333-3333-3333-3333-333333333333:44444444-4444-4444-4444-444444444444"
	config := filepath.Join(f.home, claudeRunConfigName)
	writeFile(t, config, strings.TrimSuffix(readFile(t, config), "}")+`,"approvedAccountMoves":{"`+key+`":false}}`)
	writeFile(t, filepath.Join(f.home, claudeRunInheritanceName), `{"`+claudeRunApprovalPrefix+key+`":["`+claudeRunValueDigest(json.RawMessage("true"))+`"]}`)
}

// schedule is the maintenance job's pass, whose official status gives status.
func (f *inPlaceFixture) schedule(status func() (claude.LoginDeadline, error)) *claudeBrowserSchedule {
	app := f.app
	return &claudeBrowserSchedule{
		configuredData: app.Paths.DataDir,
		capture:        f.capture,
		allowed:        func(context.Context) bool { return true },
		observe: func(ctx context.Context, _ string, _ adapter.Env, _ string, check func(context.Context) error) (claude.LoginDeadline, error) {
			deadline, err := status()
			if err == nil {
				err = check(ctx)
			}
			return deadline, err
		},
		deadline: func(context.Context, string, adapter.Env, string) (claude.LoginDeadline, error) {
			return claude.LoginDeadline{Reported: true, Latest: app.Now().Add(30 * 24 * time.Hour)}, nil
		},
		revision: func(ctx context.Context, _ adapter.Env, home string) (keychain.LoginItemRevision, error) {
			return selectedClaudeBrowserRevision(ctx, app, home)
		},
	}
}

// recordRejection records that the provider rejected the selected login.
func (f *inPlaceFixture) recordRejection(t *testing.T) {
	t.Helper()
	f.app.recordClaudeRenewalRejection(f.capture.Name, &claudeRenewalRejection{}, f.capture.ClaudeIdentityDigest,
		claudeLoginRejectedBinding(f.app.claudeDeadlineOwner(t.Context(), f.capture, f.home), f.fake.items[f.item].revision), false)
}

// The scheduled relogin runs beside open conversations only while the selected login is
// signed out, which the item shows whatever kae recorded, and discards its approval when
// a person repaired the login meanwhile.
func TestScheduledClaudeReloginBesideOpenConversations(t *testing.T) {
	repair := func(f *inPlaceFixture) { f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app)) }
	empty := func(f *inPlaceFixture) { f.fake.set(f.item, signedOutClaude) }
	noRecord, unnamed := claude.ErrSignedOut, claude.ErrSignedOutUnconfirmed
	const refreshed, retryLater, notDue, unavailable = constants.ReloginWatchRefreshed, constants.ReloginWatchRetryLater, constants.ReloginWatchNotDue, constants.ReloginWatchUnavailable
	const unverified = constants.ReloginAutomaticSignedOutUnverified
	for _, tc := range []struct {
		name    string
		idle    bool
		healthy bool
		// status is what the official status says; nil records a rejection instead.
		status error
		// approval runs during the approval, late when the new login's date is read, off
		// turns the job off there.
		approval, late func(f *inPlaceFixture)
		off            bool
		written        func(f *inPlaceFixture)
		want           string
		reason         constants.ReloginAutomaticCheckReason
		staged         bool
		writes         int
	}{
		{name: "signed out", want: refreshed, staged: true, writes: 1},
		{name: "signed out, nothing open", idle: true, want: refreshed, staged: true, writes: 1},
		{name: "no record", status: noRecord, want: refreshed, staged: true, writes: 1},
		{name: "no record, nothing open", status: noRecord, idle: true, want: refreshed, staged: true, writes: 1},
		{name: "status names no directory", status: unnamed, want: refreshed, staged: true, writes: 1},
		{name: "status names no directory, nothing open", status: unnamed, idle: true, want: refreshed, staged: true, writes: 1},
		{name: "rejected but not emptied", healthy: true, want: retryLater, reason: constants.ReloginAutomaticLoginRejected},
		{name: "signed out but not emptied", healthy: true, status: noRecord, want: retryLater, reason: unverified},
		{name: "signed out but not emptied, nothing open", healthy: true, status: noRecord, idle: true, want: unavailable, reason: unverified},
		{name: "repaired during the approval", approval: repair, want: notDue, staged: true},
		{name: "repaired before the write", late: repair, want: notDue, staged: true},
		{name: "written again empty during the approval", approval: empty, want: refreshed, staged: true, writes: 1},
		{name: "emptied right after the write", written: empty, want: refreshed, staged: true, writes: 2},
		{name: "turned off before the write", off: true, want: unavailable, staged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			f.uncarriedSettings(t)
			if tc.healthy {
				repair(f)
			}
			if !tc.idle {
				f.openConversation(t)
			}
			if tc.status == nil {
				f.recordRejection(t)
			}
			f.fake.afterWrite = func(string) {
				if tc.written != nil && f.fake.writes == 1 {
					tc.written(f)
				}
			}
			app, stores := f.app, f.stores(t)
			schedule := f.schedule(func() (claude.LoginDeadline, error) {
				if f.fake.writes != 0 {
					return claude.LoginDeadline{Reported: true, Latest: app.Now().Add(30 * 24 * time.Hour)}, nil
				}
				if tc.status == nil {
					t.Error("a recorded rejection was read again from the official status")
				}
				return claude.LoginDeadline{}, tc.status
			})
			allowed, deadline := true, schedule.deadline
			schedule.allowed = func(context.Context) bool { return allowed }
			schedule.deadline = func(ctx context.Context, binary string, env adapter.Env, home string) (claude.LoginDeadline, error) {
				if tc.late != nil {
					tc.late(f)
				}
				return deadline(ctx, binary, env, home)
			}
			stage := f.stage(t, "org-1", func(string) {
				if tc.approval != nil {
					tc.approval(f)
				}
			})
			if tc.off {
				// Off once kae starts on the write.
				f.fake.readError = func(service string) error {
					if service != f.item {
						allowed = false
					}
					return nil
				}
			}
			var err error
			_, stdout, stderr := captureBoth(t, func() int {
				err = app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule)
				return 0
			})
			checkNoClaudeSecret(t, stdout+stderr+fmt.Sprint(err))
			status := claudeScheduledBrowserStatus(err)
			if status != tc.want {
				t.Fatalf("status %s, want %s: %v", status, tc.want, err)
			}
			if (len(f.staged) != 0) != tc.staged || f.fake.writes != tc.writes {
				t.Fatalf("%d approvals and %d writes", len(f.staged), f.fake.writes)
			}
			if tc.writes != 0 {
				f.checkReplaced(t, stores)
				if strings.Contains(stderr, "cannot carry") {
					t.Fatalf("the pass warns of settings that stay where they are: %q", stderr)
				}
				if observed := app.readClaudeLoginObservation(t.Context(), f.capture, app.Now()); observed == nil || observed.State != constants.ClaudeLoginDated {
					t.Fatalf("the renewed login's deadline was not recorded: %+v", observed)
				}
				// The next pass asks for no other approval.
				if again := app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule); len(f.staged) != 1 {
					t.Fatalf("the next pass asked again: %d approvals, %v", len(f.staged), again)
				}
				return
			}
			if !sameStores(stores, f.stores(t)) || f.selected(t) != f.home {
				t.Fatal("the pass changed the stores")
			}
			f.checkNoStagedLogin(t)
			if tc.off {
				return
			}
			observed := claudePassObservation{rejected: schedule.observed.rejected, signedOutUnverified: schedule.observed.signedOutUnverified}
			if check := claudeAutomaticCheck(f.capture.Name, status, observed, app.Now()); check.Reason != tc.reason {
				t.Fatalf("check = %+v, want reason %q", check, tc.reason)
			}
		})
	}
}

// Where the approved login goes into a new store after all, the pass says which settings
// do not go with it.
func TestScheduledClaudeReloginWarnsOnceItSelectsANewStore(t *testing.T) {
	f := newInPlaceFixture(t)
	f.uncarriedSettings(t)
	f.recordRejection(t)
	f.fake.writeError = func(context.Context) error { return os.ErrPermission }
	var err error
	_, stderr := captureStderr(t, func() int {
		err = f.app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, f.stage(t, "org-1", nil), false, f.schedule(nil))
		return 0
	})
	if err != nil || len(f.staged) != 1 || f.selected(t) != f.staged[0] || !strings.Contains(stderr, "cannot carry") {
		t.Fatalf("selected %s, %v: %q", f.selected(t), err, stderr)
	}
	f.checkNoMark(t)
}

// A preview reads no password. It leaves out the settings a new store would lack once
// the job has found the selected login signed out.
func TestClaudeReloginPreviewOfASignedOutLogin(t *testing.T) {
	f := newInPlaceFixture(t)
	f.uncarriedSettings(t)
	preview := func() bool {
		t.Helper()
		code, stdout, stderr := captureBoth(t, func() int {
			return runReloginPreview(t.Context(), f.app, commonOpts{Format: formatJSON, DryRun: true}, f.capture.Tool, f.capture.Name, "shared-config")
		})
		mustExit(t, constants.ExitOK, code, stdout+stderr)
		return strings.Contains(stdout, `"uncarried_settings"`)
	}
	if !preview() || len(f.fake.reads) != 0 {
		t.Fatalf("the preview leaves out the settings, or read %v", f.fake.reads)
	}
	owner := f.app.claudeDeadlineOwner(t.Context(), f.capture, f.home)
	if signedOut, err := f.app.claudeItemSignedOut(t.Context(), f.capture.Name, f.home, owner, f.fake.items[f.item].revision, nil); err != nil || !signedOut {
		t.Fatalf("signed out %t, %v", signedOut, err)
	}
	if preview() || f.fake.reads[f.item] != 1 {
		t.Fatalf("the preview lists settings that stay, or read %v", f.fake.reads)
	}
}

// Open conversations defer nothing for a login that is not due.
func TestScheduledClaudePassBesideOpenConversationsReadsTheDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		left time.Duration
		want string
	}{
		{"not due", reloginLeadTime + time.Hour, constants.ReloginWatchNotDue},
		{"due", reloginLeadTime - time.Hour, constants.ReloginWatchRetryLater},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
			f.openConversation(t)
			latest := f.app.Now().Add(tc.left)
			schedule := f.schedule(func() (claude.LoginDeadline, error) {
				return claude.LoginDeadline{Reported: true, Latest: latest}, nil
			})
			err := f.app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, f.stage(t, "org-1", nil), false, schedule)
			if got := claudeScheduledBrowserStatus(err); got != tc.want || !schedule.observed.latest.Equal(latest) || len(f.staged) != 0 {
				t.Fatalf("status %s, want %s; deadline %v, %d approvals: %v", got, tc.want, schedule.observed.latest, len(f.staged), err)
			}
		})
	}
}

// A failed approval waits for the retry time and one that needs a person asks once.
// Until then, and while the item does not change, no pass reads the item again.
func TestScheduledClaudeReloginOfASignedOutLoginAsksOnce(t *testing.T) {
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	const unavailable, retryLater, needed = constants.ReloginWatchUnavailable, constants.ReloginWatchRetryLater, constants.ReloginWatchReloginNeeded
	for _, tc := range []struct {
		name          string
		first, second string
		open, idle    bool
		status        error
	}{
		{name: "failed", first: unavailable, second: retryLater},
		{name: "failed, nothing open", first: unavailable, second: retryLater, idle: true},
		{name: "failed without a record", first: unavailable, second: retryLater, status: claude.ErrSignedOut},
		{name: "needs a person", first: needed, second: needed, open: true},
		{name: "needs a person, nothing open", first: needed, second: needed, open: true, idle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			if !tc.idle {
				f.openConversation(t)
			}
			stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
			if tc.status == nil {
				f.recordRejection(t)
			}
			attempts := 0
			stage := func(ctx context.Context, _ string, _ adapter.Env, _ string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
				attempts++
				if tc.open {
					return claude.BrowserLoginIdentity{}, nil, open(ctx, approval)
				}
				return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
			}
			for _, want := range []string{tc.first, tc.second, tc.second} {
				schedule := f.schedule(func() (claude.LoginDeadline, error) { return claude.LoginDeadline{}, tc.status })
				err := f.app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule)
				if got := claudeScheduledBrowserStatus(err); got != want {
					t.Fatalf("status %s, want %s: %v", got, want, err)
				}
			}
			if attempts != 1 || f.fake.writes != 0 || f.fake.reads[f.item] > 1 {
				t.Fatalf("%d approvals, %d writes and %d reads", attempts, f.fake.writes, f.fake.reads[f.item])
			}
		})
	}
}

// A pass that ends during the read learned nothing about the item, so the next one
// reads it at once.
func TestScheduledClaudePassThatEndsLeavesNoAnswer(t *testing.T) {
	f := newInPlaceFixture(t)
	owner := f.app.claudeDeadlineOwner(t.Context(), f.capture, f.home)
	check := func(ctx context.Context) (bool, error) {
		return f.app.claudeItemSignedOut(ctx, f.capture.Name, f.home, owner, f.fake.items[f.item].revision, nil)
	}
	ctx, stop := context.WithCancel(t.Context())
	f.fake.readError = func(string) error { stop(); return ctx.Err() }
	if signedOut, err := check(ctx); signedOut || !errors.Is(err, context.Canceled) {
		t.Fatalf("signed out %t, %v", signedOut, err)
	}
	f.fake.readError = nil
	if signedOut, err := check(t.Context()); err != nil || !signedOut {
		t.Fatalf("the next pass: signed out %t, %v", signedOut, err)
	}
}

// The job reads the item of a login it suspects once for each revision, not while an
// attempt waits, and an item it could not read again only after a day.
func TestScheduledClaudePassReadsTheItemOnce(t *testing.T) {
	f := newInPlaceFixture(t)
	f.openConversation(t)
	now := f.app.Now()
	f.app.Now = func() time.Time { return now }
	f.fake.readError = func(string) error { return errors.New("fixture: a dialog") }
	pass := func(reads int, reason constants.ReloginAutomaticCheckReason) {
		t.Helper()
		schedule := f.schedule(func() (claude.LoginDeadline, error) { return claude.LoginDeadline{}, claude.ErrSignedOut })
		err := f.app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, func(context.Context, string, adapter.Env, string, func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
			return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
		}, false, schedule)
		observed := claudePassObservation{rejected: schedule.observed.rejected, signedOutUnverified: schedule.observed.signedOutUnverified}
		if check := claudeAutomaticCheck(f.capture.Name, claudeScheduledBrowserStatus(err), observed, now); check.Reason != reason || f.fake.reads[f.item] != reads {
			t.Fatalf("%d reads, want %d; check = %+v, want reason %q", f.fake.reads[f.item], reads, check, reason)
		}
	}
	const unverified, rejected = constants.ReloginAutomaticSignedOutUnverified, constants.ReloginAutomaticLoginRejected
	pass(1, unverified)
	now = now.Add(23 * time.Hour)
	pass(1, unverified)
	now = now.Add(2 * time.Hour)
	pass(2, unverified)
	// A rewritten item, while an attempt has just ended.
	f.fake.readError = nil
	f.fake.set(f.item, signedOutClaude)
	if status := f.app.updateWatchRetryCooldown(t.Context(), reloginWatchBrowserFile, f.capture.Name, true); status != "" {
		t.Fatal(status)
	}
	pass(2, unverified)
	now = now.Add(time.Hour)
	pass(3, "") // the attempt failed: unavailable carries no rejection
	now = now.Add(time.Minute)
	pass(3, rejected)
}
