package cmd

// kae run -s claude points the child alone at the account's managed login, runs it
// in that login's directory and writes no global login (docs/CLI.md § kae run
// Semantics). codex's `run -s` still copies the snapshot in and recaptures it
// (run_shared_test.go).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// runClaudeFixture is a home where main and side are captured, side is the active
// account and the real user settings name side's managed login (after `kae use claude
// side`). enrolled lists the accounts given a managed login.
type runClaudeFixture struct {
	env targetRecaptureEnv
	app *App
}

func newRunClaudeFixture(t *testing.T, env targetRecaptureEnv, enrolled ...string) runClaudeFixture {
	t.Helper()
	app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
	now := app.Now()
	for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
		env.setLive(liveClaude(acc.token, acc.name+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc.name+"-uuid")
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc.name) })
		mustExit(t, constants.ExitOK, code, out)
	}
	for _, name := range enrolled {
		enrollClaudeManagedLogin(t, app, name)
	}
	if slices.Contains(enrolled, "side") {
		code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
		mustExit(t, constants.ExitOK, code, out)
	}
	return runClaudeFixture{env: env, app: app}
}

// generation is the canonical path of account's selected managed login.
func (f runClaudeFixture) generation(t *testing.T, account string) string {
	t.Helper()
	return canonicalPath(t, filepath.Join(claudeNativeStoreRoot(f.app.Paths.ClaudeSharedRunDir(account)), managedSourceFirst))
}

// global is every part of the global login a run -s must leave as it was: the live
// credential, ~/.claude.json, the real user settings and main's snapshot.
func (f runClaudeFixture) global(t *testing.T) string {
	t.Helper()
	read := func(path string) string { return readFileOrAbsent(t, path) }
	be := testBackend(t, f.app)
	return strings.Join([]string{
		f.env.readLive(),
		read(filepath.Join(f.app.Env.Home, ".claude.json")),
		read(f.app.claudeUserSettingsPath()),
		snapshotPayload(t, f.app, be, constants.ToolClaude, "main"),
		snapshotArtifact(t, f.app, be, constants.ToolClaude, "main", claudeadapter.OAuthIdentityArtifact),
	}, "\n---\n")
}

// runChild is what the child of kae run -s claude main received: its arguments, the
// environment kae added and the global login while it ran.
type runChild struct {
	started bool
	args    []string
	env     []string
	during  string
}

// run runs the child under kae run -s claude main; body, when set, runs as the child.
func (f runClaudeFixture) run(t *testing.T, opts commonOpts, child []string, body func()) (code int, out, stderr string, got *runChild) {
	t.Helper()
	got = &runChild{}
	withInteractive(t, func(_ context.Context, extraEnv []string, name string, args ...string) (int, error) {
		got.started, got.args, got.env = true, append([]string{name}, args...), extraEnv
		got.during = f.global(t)
		if body != nil {
			body()
		}
		return 0, nil
	})
	code, out, stderr = captureBoth(t, func() int {
		return runRun(context.Background(), f.app, opts, runModeShared, constants.ToolClaude, "main", child)
	})
	return code, out, stderr, got
}

// settingsEnv reads the CLAUDE_SECURESTORAGE_CONFIG_DIR a --settings argument carries,
// whether its env sets it (an empty value selects the global login item), and the
// other top-level keys of that document.
func settingsEnv(t *testing.T, args []string) (dir string, set bool, doc map[string]json.RawMessage) {
	t.Helper()
	i := slices.Index(args, "--settings")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("the child got no --settings: %q", args)
	}
	if err := json.Unmarshal([]byte(args[i+1]), &doc); err != nil {
		t.Fatalf("--settings is not JSON: %v: %s", err, args[i+1])
	}
	var env map[string]*string
	if err := json.Unmarshal(doc["env"], &env); err != nil || env == nil {
		t.Fatalf("--settings has no env object: %s", args[i+1])
	}
	if value := env[claudeadapter.EnvSecureStorageDir]; value != nil {
		return *value, true, doc
	}
	return "", false, doc
}

// oauthAccountOf is the oauthAccount object of a ~/.claude.json document.
func oauthAccountOf(t *testing.T, doc string) string {
	t.Helper()
	var parsed struct {
		OAuthAccount json.RawMessage `json:"oauthAccount"`
	}
	if err := json.Unmarshal([]byte(doc), &parsed); err != nil || len(parsed.OAuthAccount) == 0 {
		t.Fatalf("no oauthAccount in %s (%v)", doc, err)
	}
	return string(parsed.OAuthAccount)
}

// A person's relogin finishes while a conversation that kae run started is open. The
// conversation's login stays as it was, and the next launch uses the new one.
func TestClaudeReloginBesideAnOpenConversation(t *testing.T) {
	withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		configureBrowserVerificationFixture(t, f.app)
		f.app.Env.LookPath = managedClaudeFixtureLookPath
		f.app.Config.Browser.Accounts[constants.ToolClaude] = f.app.Config.Browser.Accounts[constants.ToolCodex]
		credential := func(home string) string { return filepath.Join(home, ".credentials.json") }
		opened := f.generation(t, "main")
		const before = "the login the open conversation uses"
		writeFile(t, credential(opened), before)

		var renewed string
		stage := func(_ context.Context, _ string, _ adapter.Env, home string, _ func(context.Context, string) error) (claudeadapter.BrowserLoginIdentity, func(context.Context) error, error) {
			renewed = home
			writeFile(t, filepath.Join(home, claudeRunConfigName), claudeIdentityFile("main-uuid"))
			writeFile(t, credential(home), claudeOAuthPayload(refreshedToken, f.app.Now().Add(time.Hour)))
			return claudeadapter.BrowserLoginIdentity{
				Email: "main-uuid@example.com", WorkspaceDigest: claudeadapter.OAuthIdentityDigest([]byte(fixtureClaudeOAuth("main"))),
			}, func(context.Context) error { return nil }, nil
		}
		// Nothing of the relogin leaves the process: no Keychain item, no Claude status.
		revision, deadline, run := selectedClaudeBrowserRevision, reloginClaudeDeadline, runner.RunWithEnv
		t.Cleanup(func() {
			selectedClaudeBrowserRevision, reloginClaudeDeadline, runner.RunWithEnv = revision, deadline, run
		})
		selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) {
			return keychain.LoginItemRevision{}, os.ErrInvalid
		}
		reloginClaudeDeadline = func(context.Context, *App, string, string) (claudeadapter.LoginDeadline, error) {
			return claudeadapter.LoginDeadline{}, os.ErrInvalid
		}
		runner.RunWithEnv = func(context.Context, runner.Request) (string, string, int) { return "", keychain.NotFoundMarker, 44 }

		opts := commonOpts{Format: formatText}
		code, out, stderr, _ := f.run(t, opts, []string{"claude"}, func() {
			if _, err := f.app.reloginManagedClaude(context.Background(), "main", stage, true); err != nil {
				t.Errorf("the relogin beside the open conversation: %v", err)
			}
			if readFile(t, credential(opened)) != before {
				t.Error("the relogin changed the login of the open conversation")
			}
			// The next launch prepares its login beside the open conversation.
			home, release, err := f.app.prepareRunClaudeHome(context.Background(), opts, "main")
			if err != nil {
				t.Errorf("the next launch beside the open conversation: %v", err)
				return
			}
			release()
			if canonicalPath(t, home) != canonicalPath(t, renewed) {
				t.Errorf("the next launch prepares %s, want %s", home, renewed)
			}
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		code, out, stderr, next := f.run(t, opts, []string{"claude"}, nil)
		mustExit(t, constants.ExitOK, code, out+stderr)
		if dir, _, _ := settingsEnv(t, next.args); renewed == "" || renewed == opened || canonicalPath(t, dir) != canonicalPath(t, renewed) {
			t.Fatalf("the next launch uses %s, want the renewed login %s", dir, renewed)
		}
	})
}

// The claude child reads the account's managed login through --settings and the
// environment, and nothing global changes before, during or after the run: not the
// live login item or file, the user settings (which still name side), ~/.claude.json
// nor main's snapshot. A caller inside a kae home (a bound directory's
// CLAUDE_CONFIG_DIR) gets the login's directory in its place.
func TestRunSharedClaudePointsOnlyTheChildAtTheManagedLogin(t *testing.T) {
	for _, tc := range []struct {
		name               string
		keychain, inKaeDir bool
	}{
		{"file driver", false, false},
		{"Keychain driver", true, false},
		{"caller in a kae home", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, tc.keychain, func(env targetRecaptureEnv) {
				f := newRunClaudeFixture(t, env, "main", "side")
				if tc.inKaeDir {
					withUserClaudeConfig(f.app, f.app.Paths.IsolatedConfigDir("0123456789abcdef", constants.ToolClaude, "side"))
				}
				wantClaudeReference(t, f.app, "side")
				before := f.global(t)

				code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, nil)
				mustExit(t, constants.ExitOK, code, out+stderr)
				if !got.started {
					t.Fatal("the child did not start")
				}
				want := f.generation(t, "main")
				dir, _, _ := settingsEnv(t, got.args)
				if got.args[0] != "claude" || canonicalPath(t, dir) != want {
					t.Fatalf("the child got %q, want --settings naming main's managed login %s", got.args, want)
				}
				if v, ok := envValue(got.env, claudeadapter.EnvSecureStorageDir); !ok || canonicalPath(t, v) != want {
					t.Errorf("the child's %s = %q (set: %v), want %s", claudeadapter.EnvSecureStorageDir, v, ok, want)
				}
				if v, ok := envValue(got.env, isolationEnvVar(constants.ToolClaude)); !ok || canonicalPath(t, v) != want {
					t.Errorf("the child's CLAUDE_CONFIG_DIR = %q (set: %v), want main's managed login %s", v, ok, want)
				}
				// Prepared as a shared-config launch prepares it: saved projects are
				// shared with the normal Claude home.
				if info, err := os.Lstat(filepath.Join(want, "projects")); err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Errorf("the login's directory does not link the shared projects: %v", err)
				}
				if v, ok := envValue(got.env, constants.EnvKaeClaudeRunAccount); !ok || !strings.HasPrefix(v, "main:") {
					t.Errorf("the child's %s = %q (set: %v), want main's scope", constants.EnvKaeClaudeRunAccount, v, ok)
				}
				if got.during != before {
					t.Errorf("the global login changed while the child ran:\n%s\nwas\n%s", got.during, before)
				}
				if after := f.global(t); after != before {
					t.Errorf("the global login changed by the run:\n%s\nwas\n%s", after, before)
				}
				wantClaudeReference(t, f.app, "side")
			})
		})
	}
}

// Without a managed login the run stops before the child, as a switch does.
func TestRunSharedClaudeNeedsAManagedLogin(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "side") // main has none
		before := f.global(t)
		code, out, stderr, got := f.run(t, commonOpts{Format: formatJSON}, []string{"claude"}, nil)
		mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
		if got.started {
			t.Fatal("the child started without a managed login")
		}
		if !strings.Contains(out+stderr, constants.ReloginReasonManagedLoginRequired) {
			t.Errorf("the refusal must carry reason %s: out=%q stderr=%q", constants.ReloginReasonManagedLoginRequired, out, stderr)
		}
		if after := f.global(t); after != before {
			t.Errorf("a refused run changed the global login:\n%s\nwas\n%s", after, before)
		}
	})
}

// A run stops before its backup and its child when the account's managed login holds
// another account's credential, whichever configuration directory the child would get.
func TestRunSharedClaudeRefusesALoginOfAnotherAccount(t *testing.T) {
	for _, tc := range []struct{ name, userConfig string }{{name: "in the login's directory"}, {name: "in the user's own directory", userConfig: "own"}} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				f := newRunClaudeFixture(t, env, "main", "side")
				if tc.userConfig != "" {
					withUserClaudeConfig(f.app, filepath.Join(f.app.Env.Home, tc.userConfig))
				}
				writeFile(t, filepath.Join(claudeNativeStoreRoot(f.app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst, ".credentials.json"),
					attributedClaudeCredential(refreshedToken, "side-uuid", f.app.Now().Add(time.Hour)))
				backups := backupCount(t, f.app)
				code, out, stderr, got := f.run(t, commonOpts{Format: formatJSON}, []string{"claude"}, nil)
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				if got.started || backupCount(t, f.app) != backups {
					t.Fatalf("started=%v with %d backups, was %d", got.started, backupCount(t, f.app), backups)
				}
				if reason := jsonReason(t, out); reason != constants.ReloginReasonOwnershipMismatch {
					t.Errorf("reason %q, want %s", reason, constants.ReloginReasonOwnershipMismatch)
				}
			})
		})
	}
}

// A run whose account gets another login while kae checks the selected one stops before
// its child, whichever configuration directory the child would get.
func TestRunSharedClaudeStopsWhenTheLoginIsRenewed(t *testing.T) {
	for _, tc := range []struct{ name, userConfig string }{{name: "in the login's directory"}, {name: "in the user's own directory", userConfig: "own"}} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
				f := newRunClaudeFixture(t, env, "main", "side")
				if tc.userConfig != "" {
					withUserClaudeConfig(f.app, filepath.Join(f.app.Env.Home, tc.userConfig))
				}
				run := runner.RunWithEnv
				t.Cleanup(func() { runner.RunWithEnv = run })
				runner.RunWithEnv = func(context.Context, runner.Request) (string, string, int) { return "", "", 0 }
				reads := 0
				f.app.claudeRenewal = &claudeRenewalStores{managedLogin: func(context.Context, string, string) ([]byte, bool, error) {
					reads++
					seedClaudeGeneration(t, f.app, "main", "main", managedSourceSecond, true)
					return []byte(attributedClaudeCredential(refreshedToken, "side-uuid", f.app.Now().Add(time.Hour))), true, nil
				}}
				code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, nil)
				mustExit(t, constants.ExitLockBusy, code, out+stderr)
				if got.started || reads == 0 || !strings.Contains(stderr, "was just renewed") {
					t.Fatalf("started %v after %d checks: %q", got.started, reads, stderr)
				}
			})
		})
	}
}

// withUserClaudeConfig gives app's environment CLAUDE_CONFIG_DIR=dir: the user's own,
// or a kae home a bound directory exported.
func withUserClaudeConfig(app *App, dir string) {
	key := isolationEnvVar(constants.ToolClaude)
	getenv, lookup := app.Env.Getenv, app.Env.LookupEnv
	app.Env.Getenv = func(name string) string {
		if name == key {
			return dir
		}
		return getenv(name)
	}
	app.Env.LookupEnv = func(name string) (string, bool) {
		if name == key {
			return dir, true
		}
		if lookup == nil {
			value := getenv(name)
			return value, value != ""
		}
		return lookup(name)
	}
}

// In the login's directory the child's claude keeps its account record there, so
// kae writes nothing back: a change another process makes to ~/.claude.json while
// the child runs, such as a /login in another terminal, stays, without a warning.
func TestRunSharedClaudeLeavesClaudeJSONToOtherWriters(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		path := filepath.Join(f.app.Env.Home, ".claude.json")
		other := `{"oauthAccount":` + claudeOAuthAccount("stranger-uuid", "stranger@example.com") + `,"projects":{}}`

		code, out, stderr, _ := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, func() {
			writeFile(t, path, other)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if got := readFile(t, path); got != other {
			t.Errorf("kae rewrote another process's ~/.claude.json: %s, want %s", got, other)
		}
		if strings.Contains(stderr, "changed while the child ran") {
			t.Errorf("a run in the login's directory warned about ~/.claude.json: %q", stderr)
		}
	})
}

// With the user's own CLAUDE_CONFIG_DIR the child keeps it, and the identity in that
// directory, which ordinary Claude reads too, is the run's to put back: a child that
// rewrites it gets it back from the backup; a child that leaves it alone does not see
// the file written at all.
func TestRunSharedClaudeRestoresOnlyAnIdentityTheChildChanged(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		own := t.TempDir()
		path := filepath.Join(own, ".claude.json")
		writeFile(t, path, `{"oauthAccount":`+claudeOAuthAccount("side-uuid", "side-uuid@example.com")+`,"projects":{}}`)
		withUserClaudeConfig(f.app, own)
		before := readFile(t, path)

		code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, func() {
			writeFile(t, path, `{"oauthAccount":`+claudeOAuthAccount("stranger-uuid", "stranger@example.com")+`,"projects":{}}`)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if v, set := envValue(got.env, isolationEnvVar(constants.ToolClaude)); set && v != own {
			t.Errorf("the child's CLAUDE_CONFIG_DIR = %q, want the user's own %s kept", v, own)
		}
		// Only the identity goes back: the rest of the file is the child's to change.
		if got, want := oauthAccountOf(t, readFile(t, path)), oauthAccountOf(t, before); got != want {
			t.Errorf("the identity the child rewrote was not restored: %s, want %s", got, want)
		}

		// Unchanged: the file keeps its inode and modification time, which any write
		// (even of the same bytes) would move. Aged first so a rewrite cannot hide
		// inside the clock's resolution.
		old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		unchanged := readFile(t, path)
		statBefore, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		code, out, stderr, _ = f.run(t, commonOpts{Format: formatText}, []string{"claude"}, nil)
		mustExit(t, constants.ExitOK, code, out+stderr)
		statAfter, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(statBefore, statAfter) || !statAfter.ModTime().Equal(old) || readFile(t, path) != unchanged {
			t.Errorf("an unchanged identity must not be rewritten: modtime %v (want %v)", statAfter.ModTime(), old)
		}
	})
}

// A claude child that already has --settings keeps its other keys: kae sets the
// credential directory in the env object and passes the rest through.
func TestRunSharedClaudeKeepsTheChildsOwnSettings(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		own := `{"permissions":{"allow":["Bash(ls)"]},"model":"opus","env":{"KAE_TEST_OWN":"kept"}}`
		code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude", "--settings", own, "--resume", "abc"}, nil)
		mustExit(t, constants.ExitOK, code, out+stderr)
		dir, _, doc := settingsEnv(t, got.args)
		if canonicalPath(t, dir) != f.generation(t, "main") {
			t.Errorf("the merged settings name %s, want main's managed login", dir)
		}
		for _, key := range []string{"permissions", "model"} {
			if _, ok := doc[key]; !ok {
				t.Errorf("the child's own %q was dropped: %q", key, got.args)
			}
		}
		var childEnv map[string]string
		if err := json.Unmarshal(doc["env"], &childEnv); err != nil || childEnv["KAE_TEST_OWN"] != "kept" {
			t.Errorf("the child's own env entry was dropped: %q", got.args)
		}
		if rest := got.args[3:]; !slices.Equal(rest, []string{"--resume", "abc"}) {
			t.Errorf("the other arguments changed: %q", got.args)
		}
	})
}
