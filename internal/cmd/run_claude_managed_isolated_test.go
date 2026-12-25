package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// attributedClaudeCredential is a stored grant with the user and organization
// official sign-in records beside it.
func attributedClaudeCredential(token, user string, expiresAt time.Time) string {
	return fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"rt-%s","expiresAt":%d,`+
		`"scopes":["user:inference","user:profile"],"subscriptionType":"max","accountUuid":%q,"organizationUuid":"org-1"}}`,
		token, token, expiresAt.UnixMilli(), user)
}

// managedGenerationFixture selects one managed generation for claude/main and
// returns its canonical path and credential file.
func managedGenerationFixture(t *testing.T, app *App, owner, credential string, selected bool) (string, string) {
	t.Helper()
	raw := filepath.Join(app.Paths.ClaudeSharedRunDir("main"), ".native-login", fixtureClaudeNativeStoreName)
	writeFile(t, filepath.Join(raw, ".claude.json"), claudeIdentityFile(owner))
	if credential != "" {
		writeFile(t, filepath.Join(raw, ".credentials.json"), credential)
	}
	if selected {
		writeFile(t, filepath.Join(filepath.Dir(raw), "active"), fixtureClaudeNativeStoreName+"\n")
	}
	generation, err := filepath.EvalSymlinks(raw)
	if err != nil {
		t.Fatal(err)
	}
	return generation, filepath.Join(generation, ".credentials.json")
}

// stubManagedAuthStatus answers official auth status for the generation and
// counts the calls. claudeGuardedFake checks that the status client runs
// without leases under the renewal guard.
func stubManagedAuthStatus(t *testing.T, binary, generation string) *int {
	t.Helper()
	status, err := json.Marshal(map[string]any{
		"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
		"subscriptionType": "fixture", "configDirectory": generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	previous := runner.RunLeasedStdioToCompletion
	t.Cleanup(func() { runner.RunLeasedStdioToCompletion = previous })
	runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(_ context.Context, name, dir string, env, args []string,
		exchange func(io.WriteCloser, io.Reader) error,
	) error {
		calls++
		if name != binary || dir != generation || !slices.Equal(args, []string{"auth", "status", "--json"}) ||
			!slices.Contains(env, "CLAUDE_CONFIG_DIR="+generation) {
			t.Fatalf("unexpected auth status = %q %q %v with %v", name, dir, args, env)
		}
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		return exchange(writer, strings.NewReader(string(status)))
	})
	return &calls
}

// childEnvGetter reads one variable from a child's extra environment.
func childEnvGetter(env []string) func(string) string {
	return func(key string) string {
		value, _ := envValue(env, key)
		return value
	}
}

// envValue is the value env sets for key and whether it sets key at all.
func envValue(env []string, key string) (string, bool) {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value, true
		}
	}
	return "", false
}

// stubManagedKeychain answers the Keychain item checks of the fictional
// directories, so no real Keychain is read, and records the services asked.
func stubManagedKeychain(t *testing.T, found bool) *[]string {
	t.Helper()
	var services []string
	previousRun := runner.RunWithEnv
	t.Cleanup(func() { runner.RunWithEnv = previousRun })
	runner.RunWithEnv = func(ctx context.Context, req runner.Request) (string, string, int) {
		name, args := req.Name, req.Args
		if name != "/usr/bin/security" {
			return previousRun(ctx, req)
		}
		if i := slices.Index(args, "-s"); i >= 0 && i+1 < len(args) {
			services = append(services, args[i+1])
		}
		if found {
			return "", "", 0
		}
		return "", "The specified item " + keychain.NotFoundMarker + " in the keychain.", 44
	}
	previousProbe := probeClaudeLoginRevision
	t.Cleanup(func() { probeClaudeLoginRevision = previousProbe })
	probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
		return keychain.LoginItemRevision{}, os.ErrNotExist
	}
	return &services
}

// errManagedItemAbsent is the managed login reader's answer for an absent
// item: like keychain.ReadLoginThroughSecurity, it reports an error, never
// found=false.
var errManagedItemAbsent = errors.New("fixture: no managed login item")

// withKeychainDriver drops the explicit file driver, so macOS addresses the
// Keychain item and allows parallel launches, and gives the app a managed
// login reader that returns item, or errManagedItemAbsent for nil, and records
// the address. The ordinary in-process reader fails the test: the selected
// item is read only through /usr/bin/security.
func withKeychainDriver(app *App, item []byte, readErr error) *[]string {
	getenv := app.Env.Getenv
	app.Env.Getenv = func(key string) string {
		if key == constants.EnvKaeClaudeDriver {
			return ""
		}
		return getenv(key)
	}
	var addresses []string
	app.claudeRenewal = &claudeRenewalStores{
		managedLogin: func(_ context.Context, service, account string) ([]byte, bool, error) {
			addresses = append(addresses, service+"|"+account)
			if item == nil && readErr == nil {
				return nil, false, errManagedItemAbsent
			}
			// A fresh copy, as the reader returns: bind clears what it read.
			return bytes.Clone(item), readErr == nil, readErr
		},
		keychain: func(context.Context, string, string) ([]byte, bool, error) {
			panic("the selected managed login was read through the in-process reader")
		},
	}
	return &addresses
}

// selectedManagedBase returns the canonical data app and the selected
// generation of claude/main.
func selectedManagedBase(t *testing.T, app *App) (*App, guardedSourceRoot) {
	t.Helper()
	native, err := app.withCanonicalClaudeData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base, err := native.selectedClaudeNativeGeneration(native.Paths.ClaudeSharedRunDir("main"))
	if err != nil {
		t.Fatal(err)
	}
	return native, base
}

// kae run -i --managed-login keeps the isolated home's settings and history and
// points only the credential at the account's selected managed generation. The
// launch binds the credential itself to the saved account, prepares the home
// from the selected profile without the account store, holds the lease renewal
// takes, and is refused, not redirected to another store, when the selection
// or the credential cannot be verified.
func TestRunIsolatedManagedLogin(t *testing.T) {
	for _, tc := range []struct {
		name             string
		owner            string
		credentialUser   string
		noCredential     bool
		noSelection      bool
		homeSettings     string
		selectedSettings string
		projectSettings  string
		override         map[string]string
		child            []string
		nativeHeld       string
		signsInAnother   bool
		keychainItem     bool
		keychainDriver   bool
		keychainRead     bool
		homePrepared     bool
		// renewedAtRead selects another login of the account during that read of the item.
		renewedAtRead   int
		wantCode        int
		wantStatusCalls int
	}{
		{name: "selected generation", owner: "main-uuid", credentialUser: "main-uuid", wantCode: constants.ExitOK, wantStatusCalls: 1},
		{name: "no selected generation", noSelection: true, wantCode: constants.ExitAuthMissing},
		{name: "profile of another account", owner: "side-uuid", credentialUser: "side-uuid", wantCode: constants.ExitUnsafeRefused},
		// A stock /login in an isolated session can leave the selected profile
		// naming one account and the shared credential another.
		{name: "credential of another account", owner: "main-uuid", credentialUser: "side-uuid", wantCode: constants.ExitUnsafeRefused},
		{name: "credential without its account", owner: "main-uuid", credentialUser: "", wantCode: constants.ExitAuthMissing},
		{name: "credential signed out", owner: "main-uuid", noCredential: true, wantCode: constants.ExitAuthMissing},
		{name: "relogin holds the managed login", owner: "main-uuid", credentialUser: "main-uuid", nativeHeld: "exclusive", wantCode: constants.ExitLockBusy},
		{name: "another launch shares the managed login", owner: "main-uuid", credentialUser: "main-uuid", nativeHeld: "shared", wantCode: constants.ExitOK, wantStatusCalls: 1},
		{name: "background child", owner: "main-uuid", credentialUser: "main-uuid", child: []string{"claude", "--bg"}, wantCode: constants.ExitUnsupported},
		{
			name: "home settings redirect the provider", owner: "main-uuid", credentialUser: "main-uuid",
			homeSettings: `{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}`, wantCode: constants.ExitUnsafeRefused, wantStatusCalls: 1,
		},
		{
			name: "selected settings redirect the provider", owner: "main-uuid", credentialUser: "main-uuid",
			selectedSettings: `{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}`, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "project settings redirect the credential", owner: "main-uuid", credentialUser: "main-uuid",
			projectSettings: `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "ambient refresh override", owner: "main-uuid", credentialUser: "main-uuid",
			override: map[string]string{"CLAUDE_CODE_OAUTH_REFRESH_TOKEN": "do-not-report"}, wantCode: constants.ExitUnsafeRefused,
		},
		{name: "session signs in another account", owner: "main-uuid", credentialUser: "main-uuid", signsInAnother: true, wantCode: constants.ExitOK, wantStatusCalls: 1},
		// Stock Claude on macOS reads an item before the file, so a file read
		// cannot bind it.
		{name: "Keychain item beside the file", owner: "main-uuid", credentialUser: "main-uuid", keychainItem: true, wantCode: constants.ExitAuthMissing},
		{name: "prepared home", owner: "main-uuid", credentialUser: "main-uuid", homePrepared: true, wantCode: constants.ExitOK, wantStatusCalls: 1},
		{
			name: "Keychain driver reads the item", owner: "main-uuid", credentialUser: "main-uuid",
			keychainDriver: true, keychainRead: true, homePrepared: true, wantCode: constants.ExitOK, wantStatusCalls: 1,
		},
		// The /usr/bin/security reader cannot prove absence, so a file beside
		// no item is unverified rather than read.
		{
			name: "Keychain driver without an item", owner: "main-uuid", credentialUser: "main-uuid",
			keychainDriver: true, homePrepared: true, wantCode: constants.ExitAuthMissing,
		},
		{
			name: "login renewed while the replaced one fails its check", owner: "main-uuid", credentialUser: "main-uuid",
			keychainDriver: true, homePrepared: true, renewedAtRead: 1, wantCode: constants.ExitLockBusy,
		},
		{
			name: "login renewed during the last check", owner: "main-uuid", credentialUser: "main-uuid",
			keychainDriver: true, keychainRead: true, homePrepared: true, renewedAtRead: 2, wantCode: constants.ExitLockBusy, wantStatusCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := applyTestApp(t, nil)
			ctx := t.Context()
			if tc.keychainItem || tc.keychainDriver {
				app.Env.GOOS = "darwin"
			}
			services := stubManagedKeychain(t, tc.keychainItem || tc.keychainRead)
			be := testBackend(t, app)
			snapshot := snapshotPayload(t, app, be, "claude", "main")
			expiresAt := app.Now().Add(time.Hour)
			if tc.projectSettings != "" {
				writeFile(t, filepath.Join(".claude", "settings.json"), tc.projectSettings)
			}

			var credential string
			if !tc.noCredential {
				credential = attributedClaudeCredential(refreshedToken, tc.credentialUser, expiresAt)
				if tc.credentialUser == "" {
					credential = claudeOAuthPayload(refreshedToken, expiresAt)
				}
			}
			fileCredential := credential
			if tc.keychainRead {
				fileCredential = ""
			}
			var addresses *[]string
			if tc.keychainDriver {
				var item []byte
				if tc.keychainRead {
					item = []byte(credential)
				}
				addresses = withKeychainDriver(app, item, nil)
			}
			if tc.renewedAtRead > 0 {
				read, reads := app.claudeRenewal.managedLogin, 0
				app.claudeRenewal.managedLogin = func(ctx context.Context, service, account string) ([]byte, bool, error) {
					if reads++; reads == tc.renewedAtRead {
						seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
					}
					return read(ctx, service, account)
				}
			}
			generation, generationCredential := managedGenerationFixture(t, app, tc.owner, fileCredential, !tc.noSelection)
			if tc.selectedSettings != "" {
				writeFile(t, filepath.Join(generation, "settings.json"), tc.selectedSettings)
			}
			// An unusable legacy copy: the account store and a pre-split copy in
			// the home. This route neither reads nor writes either.
			legacyStore := filepath.Join(app.Paths.CredStoreDir("claude", "main"), ".credentials.json")
			isolated := app.Paths.GlobalIsolatedHomeDir("claude", "main")
			legacyHome := filepath.Join(isolated, ".credentials.json")
			writeFile(t, legacyStore, "unusable legacy credential")
			writeFile(t, legacyHome, "unusable pre-split credential")
			if tc.homeSettings != "" {
				writeFile(t, filepath.Join(isolated, "settings.json"), tc.homeSettings)
			}
			if tc.homePrepared {
				writeFile(t, filepath.Join(isolated, ".claude.json"), claudeIdentityFile("main-uuid"))
			}
			if tc.override != nil {
				app.Env.Getenv = func(key string) string { return tc.override[key] }
				app.Env.LookupEnv = func(key string) (string, bool) {
					value, found := tc.override[key]
					return value, found
				}
			}
			binary := filepath.Join(t.TempDir(), "claude")
			statusCalls := stubManagedAuthStatus(t, binary, generation)
			app.Env.LookPath = func(name string) (string, error) {
				switch name {
				case "claude":
					return binary, nil
				case "security":
					// The macOS rows check the managed-settings policy.
					return "/usr/bin/security", nil
				}
				t.Fatalf("unexpected lookup %s", name)
				return "", nil
			}
			if tc.nativeHeld != "" {
				// Only the managed login's lease: the run lease stays free, so a
				// refusal comes from the lease this route adds.
				native, err := app.withCanonicalClaudeData(ctx)
				if err != nil {
					t.Fatal(err)
				}
				held, err := native.acquireClaudeNativeLease(ctx, "main", tc.nativeHeld == "shared", false)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(held.Release)
			}

			started := false
			withInteractive(t, func(_ context.Context, env []string, name string, _ ...string) (int, error) {
				started = true
				childEnv := adapter.Env{Home: app.Env.Home, GOOS: app.Env.GOOS, Getenv: childEnvGetter(env)}
				if childEnv.Getenv("CLAUDE_CONFIG_DIR") != isolated {
					t.Fatalf("child left the isolated settings and history: %v", env)
				}
				// The credential the child requests with: resolved from its own env
				// by the adapter rule, as Claude resolves it.
				spec, found, err := app.dirCredentialSpec(ctx, "claude", credentialArtifactName("claude"),
					bindDirs{Config: isolated, Cred: childEnv.Getenv(claude.EnvSecureStorageDir)})
				if err != nil || !found {
					t.Fatalf("child credential address: %v %v", found, err)
				}
				if name != binary || childEnv.Getenv(claude.EnvSecureStorageDir) != generation {
					t.Fatalf("unexpected launch = %q with %v", name, env)
				}
				// The shared-config launch names the generation as its config dir;
				// both routes must address one credential.
				native, _, err := app.dirCredentialSpec(ctx, "claude", credentialArtifactName("claude"), bindDirs{Config: generation})
				if err != nil || native.Target != spec.Target || native.Kind != spec.Kind {
					t.Fatalf("credential address = %+v, shared-config launch = %+v (%v)", spec, native, err)
				}
				// The Keychain rows check the reader's address below.
				if spec.Kind != constants.KindKeychain {
					if got := readFile(t, spec.Target); got != credential {
						t.Fatalf("child would request with %q", got)
					}
				}
				if claude.NativeConfigWorkspaceDigest(isolated) != claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("main-uuid", "main-uuid@example.com"))) {
					t.Fatal("isolated home does not carry the selected account's profile")
				}
				report, held := claudeLaunchAttribution(ctx, app.Paths, childEnv, "", 0, app.Now(), nil, testNewApp)
				held.Release()
				if report.Status != constants.ClaudeLaunchStatusMatched || report.Account != "main" ||
					report.Scope != constants.ClaudeLaunchScopeTemporaryShared {
					t.Fatalf("launch attribution = %+v", report)
				}
				writer, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
				writer.Release()
				if !errors.Is(err, lock.ErrBusy) {
					t.Fatalf("account writer can race the launch: %v", err)
				}
				// A prepared or just-written home lets parallel launches share
				// the account.
				if app.claudeRunAllowsParallel() {
					reader, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
					if err != nil {
						t.Fatalf("a parallel launch cannot share the account: %v", err)
					}
					reader.Release()
				}
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				alias := filepath.Join(t.TempDir(), "data")
				if err := os.Symlink(app.Paths.DataDir, alias); err != nil {
					t.Fatal(err)
				}
				other.Paths.DataDir = alias
				// Managed renewal shares the launch's leases, as with a
				// shared-config launch; Claude Code's lock orders its renewal
				// against the session. A browser relogin's exclusive native
				// lease sees the launch across runtimes and data aliases.
				if app.claudeRunAllowsParallel() {
					renewal, _, err := other.acquireClaudeRenewalLocks(ctx, "main", true)
					releaseLocks(renewal)
					if err != nil {
						t.Fatalf("renewal waits for an open launch: %v", err)
					}
				}
				if native, err := other.acquireClaudeNativeLease(ctx, "main", false, true); exitOf(err) != constants.ExitLockBusy {
					if native != nil {
						native.Release()
					}
					t.Fatalf("a relogin through another data alias can replace the store under the launch: %v", err)
				}
				if tc.signsInAnother {
					// /login in the session writes another account to the shared store.
					credential = attributedClaudeCredential(sideToken, "side-uuid", expiresAt)
					writeFile(t, generationCredential, credential)
				}
				return constants.ExitOK, nil
			})
			opts := commonOpts{Format: formatJSON, RunManagedLogin: true}
			code, out, stderr := captureBoth(t, func() int {
				return runRun(ctx, app, opts, runModeIsolated, "claude", "main", tc.child)
			})
			mustExit(t, tc.wantCode, code, out+stderr)
			if started != (tc.wantCode == constants.ExitOK) {
				t.Fatalf("launched = %t, response = %q", started, out)
			}
			if *statusCalls != tc.wantStatusCalls {
				t.Fatalf("auth status calls = %d, want %d", *statusCalls, tc.wantStatusCalls)
			}
			if warned := strings.Contains(stderr, "still belongs to that account after Claude exited"); warned != tc.signsInAnother {
				t.Fatalf("after-exit warning = %t: %s", warned, stderr)
			}
			if !tc.noCredential && !tc.keychainRead && readFile(t, generationCredential) != credential || snapshotPayload(t, app, be, "claude", "main") != snapshot {
				t.Fatal("isolated launch changed a credential")
			}
			if readFile(t, legacyStore) != "unusable legacy credential" || readFile(t, legacyHome) != "unusable pre-split credential" {
				t.Fatal("managed launch wrote a legacy credential")
			}
			if tc.keychainItem && !slices.Contains(*services, claude.NativeConfigKeychainNamespace(generation)) {
				t.Fatalf("the item of the selected directory was not checked: %v", *services)
			}
			if tc.keychainDriver &&
				(len(*addresses) == 0 || !strings.HasPrefix((*addresses)[0], claude.NativeConfigKeychainNamespace(generation)+"|")) {
				t.Fatalf("managed login reader addresses = %v", *addresses)
			}
			for _, secret := range []string{refreshedToken, sideToken, mainToken, "do-not-report"} {
				if strings.Contains(out, secret) || strings.Contains(stderr, secret) {
					t.Fatalf("launch output contains a credential: %s %s", out, stderr)
				}
			}
		})
	}
}

// An account whose capture records no identity cannot be compared with its managed
// login, and the re-login would stop at the same comparison, so both routes of a
// launch on that login name the capture. An identity that was saved but cannot be read
// now is no such capture: the refusal names another try and the re-login.
func TestManagedLaunchWithoutASavedIdentityNamesTheCapture(t *testing.T) {
	for _, tc := range []struct {
		name string
		// recorded keeps the capture's record of an identity, as before its digest
		// was kept, whose snapshot the secret backend then fails to read; damaged
		// makes the capture's metadata unreadable.
		recorded, damaged bool
	}{
		{name: "no identity"},
		{name: "recorded identity the backend cannot read", recorded: true},
		{name: "unreadable metadata", damaged: true},
	} {
		t.Run(tc.name, func(t *testing.T) { checkManagedLaunchWithoutASavedIdentity(t, tc.recorded, tc.damaged) })
	}
}

func checkManagedLaunchWithoutASavedIdentity(t *testing.T, recorded, damaged bool) {
	t.Helper()
	t.Chdir(t.TempDir())
	app := applyTestApp(t, nil)
	app.Env.LookPath = managedClaudeFixtureLookPath
	stubManagedKeychain(t, false)
	generation, _ := managedGenerationFixture(t, app, "main-uuid", attributedClaudeCredential(refreshedToken, "main-uuid", app.Now().Add(time.Hour)), true)
	dir := app.Paths.AccountDir("claude", "main")
	record, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	record.ClaudeIdentityDigest = ""
	if !recorded {
		delete(record.Artifacts, claude.OAuthIdentityArtifact)
	}
	if err := account.Save(dir, record); err != nil {
		t.Fatal(err)
	}
	if damaged {
		writeFile(t, filepath.Join(dir, "account.toml"), "x\n")
	}
	app.backendForTest = failingGetBackend{testBackend(t, app)}
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("claude was started")
		return 0, nil
	})
	check := func(route string, code int, out string) {
		t.Helper()
		report := decodeReport[errorReport](t, out, "error_report")
		want, command := "capture the account again: ", report.ReloginCommand
		if recorded || damaged {
			want = "run it again"
		} else if report.Recapture != nil {
			command = report.Recapture.Command
		}
		if code != constants.ExitAuthMissing || report.Reason != constants.RunAuthUnverified || len(command) == 0 ||
			(len(report.ReloginCommand) != 0) == (report.Recapture != nil) || (report.Recapture == nil) != (recorded || damaged) ||
			!strings.Contains(report.Message, want) || !strings.Contains(report.Message, strings.Join(command, " ")) {
			t.Errorf("%s: exit %d, %s", route, code, out)
		}
	}
	opts := commonOpts{Format: formatJSON, RunManagedLogin: true}
	code, out := captureStdout(t, func() int { return runRun(t.Context(), app, opts, runModeIsolated, "claude", "main", nil) })
	check("isolated", code, out)
	code, out = captureStdout(t, func() int { return finish(opts, app.verifyClaudeHomeOwner(t.Context(), "main", generation)) })
	check("shared config", code, out)
}

// The command line reaches the same route: cmdRun starts the child with the
// isolated home and the selected generation as its credential directory.
func TestRunIsolatedManagedLoginThroughCmdRun(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	isolateProcessEnv(t, app)
	ctx := t.Context()
	seedClaude(t, app, mainToken, "main-uuid")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, commonOpts{Format: formatText}, "claude", "main"), "")
	credential := attributedClaudeCredential(refreshedToken, "main-uuid", time.Now().Add(time.Hour))
	generation, _ := managedGenerationFixture(t, app, "main-uuid", credential, true)

	bin := t.TempDir()
	binary := filepath.Join(bin, "claude")
	writeFile(t, binary, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	stubManagedAuthStatus(t, binary, generation)
	stubManagedKeychain(t, false)
	isolated := app.Paths.GlobalIsolatedHomeDir("claude", "main")
	launched := false
	withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
		launched = true
		get := childEnvGetter(env)
		if name != binary || len(args) != 0 || get("CLAUDE_CONFIG_DIR") != isolated || get(claude.EnvSecureStorageDir) != generation {
			t.Fatalf("launch = %q %v with %v", name, args, env)
		}
		return constants.ExitOK, nil
	})
	code, stdout, stderr := captureBoth(t, func() int { return cmdRun(ctx, []string{"-i", "--managed-login", "claude", "main"}, testNewApp) })
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	if !launched {
		t.Fatal("the managed-login run did not start the child")
	}
}

// Without the flag, run -i keeps the account store and the selected managed
// generation stays unused.
func TestRunIsolatedWithoutManagedLoginKeepsAccountStore(t *testing.T) {
	t.Chdir(t.TempDir())
	app := applyTestApp(t, nil)
	ctx := t.Context()
	managedGenerationFixture(t, app, "main-uuid", attributedClaudeCredential(refreshedToken, "main-uuid", app.Now().Add(time.Hour)), true)
	withInteractive(t, func(_ context.Context, env []string, name string, _ ...string) (int, error) {
		get := childEnvGetter(env)
		if name != "claude" || get(claude.EnvSecureStorageDir) != app.Paths.CredStoreDir("claude", "main") ||
			get(constants.EnvKaeClaudeRunAccount) != "" {
			t.Fatalf("plain run -i changed its credential route: %q %v", name, env)
		}
		return constants.ExitOK, nil
	})
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, commonOpts{Format: formatJSON}, runModeIsolated, "claude", "main", nil)
	})
	mustExit(t, constants.ExitOK, code, out)
}

func TestRunManagedLoginRequiresAnIsolatedClaudeAccount(t *testing.T) {
	ctx := t.Context()
	for _, args := range [][]string{
		{"--managed-login", "claude", "main"},
		{"--managed-login", "--shared-config", "claude", "main"},
		{"-i", "--managed-login", "--connection-status", "codex", "main"},
		{"-i", "--managed-login", "--resume", "00000000-0000-4000-8000-000000000000", "claude", "main"},
	} {
		code, out := captureStdout(t, func() int { return cmdRun(ctx, append([]string{"--json"}, args...), testNewApp) })
		mustExit(t, constants.ExitUsage, code, out)
		// The managed-login message, not a later check of the other flag.
		if !strings.Contains(out, constants.RunReasonUnsupportedOption) || !strings.Contains(out, managedLoginUsage) {
			t.Fatalf("%v: %s", args, out)
		}
	}
	app := applyTestApp(t, nil)
	started := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		started = true
		return constants.ExitOK, nil
	})
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, commonOpts{Format: formatJSON, RunManagedLogin: true}, runModeIsolated, "main", "", []string{"claude"})
	})
	mustExit(t, constants.ExitUsage, code, out)
	if started {
		t.Fatal("a profile target started with --managed-login")
	}
}

// confirm rereads the isolated home's identity, the selection and the
// credential under the leases the child keeps.
func TestClaudeManagedCredentialConfirm(t *testing.T) {
	t.Chdir(t.TempDir())
	app := applyTestApp(t, nil)
	ctx := t.Context()
	stubManagedKeychain(t, false)
	expiresAt := app.Now().Add(time.Hour)
	_, credentialFile := managedGenerationFixture(t, app, "main-uuid", attributedClaudeCredential(refreshedToken, "main-uuid", expiresAt), true)
	native, base := selectedManagedBase(t, app)
	expected := claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("main-uuid", "main-uuid@example.com")))
	for _, tc := range []struct {
		name        string
		owner       string
		selected    string
		credential  string
		homeOutside bool
		want        int
	}{
		{name: "same account and selection", owner: "main-uuid", selected: base.path, credential: "main-uuid", want: constants.ExitOK},
		{name: "home of another account", owner: "side-uuid", selected: base.path, credential: "main-uuid", want: constants.ExitUnsafeRefused},
		{
			name: "selection changed", owner: "main-uuid", selected: filepath.Join(filepath.Dir(base.path), "store-ffffffffffffffffffffffffffffffff"),
			credential: "main-uuid", want: constants.ExitLockBusy,
		},
		{name: "credential of another account", owner: "main-uuid", selected: base.path, credential: "side-uuid", want: constants.ExitUnsafeRefused},
		{name: "home outside the data directory", owner: "main-uuid", selected: base.path, credential: "main-uuid", homeOutside: true, want: constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, credentialFile, attributedClaudeCredential(refreshedToken, tc.credential, expiresAt))
			home := app.Paths.GlobalIsolatedHomeDir("claude", "main")
			if tc.homeOutside {
				home = t.TempDir()
			}
			writeFile(t, filepath.Join(home, ".claude.json"), claudeIdentityFile(tc.owner))
			managed := claudeManagedCredential{native: native, sharedRunDir: native.Paths.ClaudeSharedRunDir("main"), generation: base, dir: tc.selected, expected: expected}
			err := managed.confirm(ctx, app, "main", home)
			if got := exitOf(err); err != nil && got != tc.want || err == nil && tc.want != constants.ExitOK {
				t.Fatalf("confirm = %v, want exit %d", err, tc.want)
			}
		})
	}
}

// readProfile refuses a selected profile that names another account than the
// saved one, before the home is written from it.
func TestClaudeManagedCredentialReadProfile(t *testing.T) {
	t.Chdir(t.TempDir())
	app := applyTestApp(t, nil)
	managedGenerationFixture(t, app, "side-uuid", "", true)
	_, base := selectedManagedBase(t, app)
	managed := claudeManagedCredential{
		generation: base, dir: base.path,
		expected: claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("main-uuid", "main-uuid@example.com"))),
	}
	if err := managed.readProfile(t.Context(), app, "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("readProfile = %v, want exit %d", err, constants.ExitUnsafeRefused)
	}
	if managed.profile != nil {
		t.Fatal("readProfile kept another account's profile")
	}
}

// Under the macOS Keychain driver only the managed login's /usr/bin/security
// reader reads the selected directory's item. An absent item is unverified,
// not a reason to read the file beside it.
func TestClaudeManagedCredentialReadsTheKeychainItem(t *testing.T) {
	t.Chdir(t.TempDir())
	app := applyTestApp(t, nil)
	ctx := t.Context()
	app.Env.GOOS = "darwin"
	stubManagedKeychain(t, false)
	expiresAt := app.Now().Add(time.Hour)
	fileCredential := attributedClaudeCredential(refreshedToken, "main-uuid", expiresAt)
	managedGenerationFixture(t, app, "main-uuid", fileCredential, true)
	native, base := selectedManagedBase(t, app)
	item := []byte(attributedClaudeCredential(sideToken, "side-uuid", expiresAt))
	for _, tc := range []struct {
		name    string
		item    []byte
		readErr error
		noRead  bool
		want    string
		wantErr bool
	}{
		{name: "item", item: item, want: string(item)},
		{name: "no item", wantErr: true},
		{name: "reader fails", readErr: os.ErrPermission, wantErr: true},
		{name: "no managed login reader", noRead: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addresses := withKeychainDriver(app, tc.item, tc.readErr)
			if tc.noRead {
				app.claudeRenewal = nil
			}
			spec, _, err := app.dirCredentialSpec(ctx, "claude", credentialArtifactName("claude"), bindDirs{Config: base.path, Cred: base.path})
			if err != nil || spec.Kind != constants.KindKeychain {
				t.Fatalf("macOS credential spec = %+v (%v)", spec, err)
			}
			managed := claudeManagedCredential{native: native, generation: base, dir: base.path}
			raw, err := managed.readCredential(ctx, app)
			if (err != nil) != tc.wantErr || string(raw) != tc.want {
				t.Fatalf("read = %q, %v", raw, err)
			}
			want := claude.NativeConfigKeychainNamespace(base.path) + "|" + spec.KeychainAccount
			if !tc.noRead && (len(*addresses) != 1 || (*addresses)[0] != want) {
				t.Fatalf("managed login reader addresses = %v, want %s", *addresses, want)
			}
		})
	}
}
