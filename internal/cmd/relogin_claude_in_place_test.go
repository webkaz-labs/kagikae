package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	writeError func() error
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
	if f.writeError != nil {
		if err := f.writeError(); err != nil {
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
	f.fake = &claudeItemsFake{t: t, base: app.Now().Add(-time.Hour), items: map[string]claudeItemFake{}}
	f.fake.set(f.item, signedOutClaude)
	useProc(app, f.fake)
	app.claudeRenewal = &claudeRenewalStores{managedLogin: func(ctx context.Context, service, _ string) ([]byte, bool, error) {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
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
	revision, deadline := selectedClaudeBrowserRevision, reloginClaudeDeadline
	t.Cleanup(func() { selectedClaudeBrowserRevision, reloginClaudeDeadline = revision, deadline })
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
		{name: "written again during the approval", want: newStore, moved: true, during: func(f *inPlaceFixture, _ string) {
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
			f.fake.writeError = func() error { return unreadable }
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
		{name: "a store left by a stopped relogin", want: inPlace, writes: 1, before: func(t *testing.T, f *inPlaceFixture) {
			left := filepath.Join(filepath.Dir(f.home), "store-"+strings.Repeat("a", 32))
			writeFile(t, filepath.Join(left, claudeRunConfigName), readFile(t, filepath.Join(f.home, claudeRunConfigName)))
		}},
		{name: "stopped after the write", want: newStore, before: func(t *testing.T, f *inPlaceFixture) {
			left := filepath.Join(filepath.Dir(f.home), "store-"+strings.Repeat("a", 32))
			writeFile(t, filepath.Join(left, claudeRunConfigName), readFile(t, filepath.Join(f.home, claudeRunConfigName)))
			f.fake.set(claude.NativeConfigKeychainNamespace(left), inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
			f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app))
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

// A staged login kae cannot remove after the move is a warning: the login is renewed.
func TestClaudeReloginInPlaceWarnsOfAStagedStoreThatStays(t *testing.T) {
	f := newInPlaceFixture(t)
	stage := f.stage(t, "org-1", nil)
	inPlace, err := false, error(nil)
	_, stderr := captureStderr(t, func() int {
		inPlace, err = f.app.reloginManagedClaude(t.Context(), f.capture.Name, func(ctx context.Context, binary string, env adapter.Env, home string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
			identity, _, err := stage(ctx, binary, env, home, open)
			return identity, func(context.Context) error { return os.ErrPermission }, err
		}, false)
		return 0
	})
	if err != nil || !inPlace || !strings.Contains(stderr, "could not remove the temporary store") {
		t.Fatalf("in place %t, %v: %q", inPlace, err, stderr)
	}
	if f.selected(t) != f.home || !strings.Contains(f.fake.items[f.item].raw, inPlaceNewAccess) {
		t.Fatal("the renewed login is not the selected one")
	}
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

// The scheduled relogin runs beside open conversations only while the selected login is
// signed out, and discards its approval when a person repaired the login meanwhile.
func TestScheduledClaudeReloginBesideOpenConversations(t *testing.T) {
	repair := func(f *inPlaceFixture) { f.fake.set(f.item, inPlaceClaudeItem(inPlaceOtherAccess, "org-1", f.app)) }
	for _, tc := range []struct {
		name     string
		idle     bool
		healthy  bool
		recorded bool
		// approval runs during the approval, late when the new login's date is read.
		approval, late func(f *inPlaceFixture)
		want           string
		staged         bool
		inPlace        bool
	}{
		{name: "signed out", recorded: true, want: constants.ReloginWatchRefreshed, staged: true, inPlace: true},
		{name: "signed out, nothing open", idle: true, recorded: true, want: constants.ReloginWatchRefreshed, staged: true, inPlace: true},
		{name: "rejected but not emptied", healthy: true, recorded: true, want: constants.ReloginWatchRetryLater},
		{name: "no rejection recorded", healthy: true, want: constants.ReloginWatchRetryLater},
		{name: "repaired during the approval", recorded: true, approval: repair, want: constants.ReloginWatchNotDue, staged: true},
		{name: "repaired before the write", recorded: true, late: repair, want: constants.ReloginWatchNotDue, staged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			if tc.healthy {
				repair(f)
			}
			if !tc.idle {
				f.openConversation(t)
			}
			app, item := f.app, f.fake.items[f.item]
			if tc.recorded {
				app.recordClaudeRenewalRejection(f.capture.Name, &claudeRenewalRejection{}, f.capture.ClaudeIdentityDigest,
					claudeLoginRejectedBinding(app.claudeDeadlineOwner(t.Context(), f.capture, f.home), item.revision), false)
			}
			stores := f.stores(t)
			schedule := &claudeBrowserSchedule{
				configuredData: app.Paths.DataDir,
				capture:        f.capture,
				allowed:        func(context.Context) bool { return true },
				observe: func(ctx context.Context, _ string, _ adapter.Env, _ string, check func(context.Context) error) (claude.LoginDeadline, error) {
					latest := app.Now().Add(time.Hour)
					if f.fake.writes != 0 {
						latest = app.Now().Add(30 * 24 * time.Hour)
					} else if tc.recorded {
						t.Error("a recorded rejection was read again from the official status")
					}
					return claude.LoginDeadline{Reported: true, Latest: latest}, check(ctx)
				},
				deadline: func(context.Context, string, adapter.Env, string) (claude.LoginDeadline, error) {
					if tc.late != nil {
						tc.late(f)
					}
					return claude.LoginDeadline{Reported: true, Latest: app.Now().Add(30 * 24 * time.Hour)}, nil
				},
				revision: func(ctx context.Context, _ adapter.Env, home string) (keychain.LoginItemRevision, error) {
					return selectedClaudeBrowserRevision(ctx, app, home)
				},
			}
			stage := f.stage(t, "org-1", func(string) {
				if tc.approval != nil {
					tc.approval(f)
				}
			})
			var err error
			_, stdout, stderr := captureBoth(t, func() int {
				err = app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule)
				return 0
			})
			checkNoClaudeSecret(t, stdout+stderr+fmt.Sprint(err))
			if got := claudeScheduledBrowserStatus(err); got != tc.want {
				t.Fatalf("status %s, want %s: %v", got, tc.want, err)
			}
			if (len(f.staged) != 0) != tc.staged {
				t.Fatalf("%d approvals", len(f.staged))
			}
			if tc.inPlace {
				f.checkReplaced(t, stores)
				if observed := app.readClaudeLoginObservation(t.Context(), f.capture, app.Now()); observed == nil || observed.State != constants.ClaudeLoginDated {
					t.Fatalf("the renewed login's deadline was not recorded: %+v", observed)
				}
				// The next pass asks for no other approval.
				if again := app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule); len(f.staged) != 1 {
					t.Fatalf("the next pass asked again: %d approvals, %v", len(f.staged), again)
				}
				return
			}
			if f.fake.writes != 0 || !sameStores(stores, f.stores(t)) {
				t.Fatalf("the pass wrote %d times or changed the stores", f.fake.writes)
			}
			f.checkNoStagedLogin(t)
			if tc.want == constants.ReloginWatchNotDue && schedule.observed.rejected {
				t.Fatal("the pass still reports the repaired login rejected")
			}
		})
	}
}

// While conversations stay open, a failed approval waits for the retry time and one
// that needs a person asks once.
func TestScheduledClaudeReloginOfASignedOutLoginAsksOnce(t *testing.T) {
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	for _, tc := range []struct {
		name, first, second string
		open                bool
	}{
		{"failed", constants.ReloginWatchUnavailable, constants.ReloginWatchRetryLater, false},
		{"needs a person", constants.ReloginWatchReloginNeeded, constants.ReloginWatchReloginNeeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInPlaceFixture(t)
			f.openConversation(t)
			stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
			f.app.recordClaudeRenewalRejection(f.capture.Name, &claudeRenewalRejection{}, f.capture.ClaudeIdentityDigest,
				claudeLoginRejectedBinding(f.app.claudeDeadlineOwner(t.Context(), f.capture, f.home), f.fake.items[f.item].revision), false)
			attempts := 0
			stage := func(ctx context.Context, _ string, _ adapter.Env, _ string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
				attempts++
				if tc.open {
					return claude.BrowserLoginIdentity{}, nil, open(ctx, approval)
				}
				return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
			}
			for _, want := range []string{tc.first, tc.second} {
				schedule := &claudeBrowserSchedule{
					configuredData: f.app.Paths.DataDir, capture: f.capture, allowed: func(context.Context) bool { return true },
				}
				err := f.app.reloginManagedClaudeWithSchedule(t.Context(), f.capture.Name, stage, false, schedule)
				if got := claudeScheduledBrowserStatus(err); got != want {
					t.Fatalf("status %s, want %s: %v", got, want, err)
				}
			}
			if attempts != 1 || f.fake.writes != 0 {
				t.Fatalf("%d approvals and %d writes", attempts, f.fake.writes)
			}
		})
	}
}
