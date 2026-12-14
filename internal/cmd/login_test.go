package cmd

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// newLoginTestApp seeds a claude main login and replaces the interactive
// login flow with flow (nil = a flow that exits without touching auth,
// e.g. claude: "/login isn't available in this environment.").
func newLoginTestApp(t *testing.T, flow func(credsPath string)) (*App, string) {
	t.Helper()
	app := testApp(t, nil)
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	seedClaude(t, app, mainToken, "main-uuid")
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		if flow != nil {
			flow(credsPath)
		}
		return 0, nil
	})
	return app, credsPath
}

// swapToPersonalToken simulates a login flow that switches to another
// account by rewriting the live credential.
func swapToPersonalToken(t *testing.T) func(string) {
	return func(credsPath string) {
		live := readFile(t, credsPath)
		writeFile(t, credsPath, strings.Replace(live, mainToken, sideToken, 1))
	}
}

// TestLoginUnchangedAuthRefused: a login flow that exits without touching
// the credential state must not be captured as a new account.
func TestLoginUnchangedAuthRefused(t *testing.T) {
	app, _ := newLoginTestApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}

	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", false) })
	mustExit(t, constants.ExitAuthUnchanged, code, out)
	if !strings.Contains(out, string(constants.CodeAuthUnchanged)) {
		t.Fatalf("expected error_code %q in output: %s", constants.CodeAuthUnchanged, out)
	}
	if !strings.Contains(out, "kae add --no-login claude main") {
		t.Fatalf("expected kae add --no-login guidance in output: %s", out)
	}
	if _, found, err := account.Load(app.Paths.AccountDir("claude", "main")); err != nil || found {
		t.Fatalf("account must not be captured (found=%v err=%v)", found, err)
	}
}

// TestLoginUnchangedAuthWithRestore: --restore with an unchanged login flow
// still refuses and leaves the (untouched) live state alone.
func TestLoginUnchangedAuthWithRestore(t *testing.T) {
	app, credsPath := newLoginTestApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}

	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", true) })
	mustExit(t, constants.ExitAuthUnchanged, code, out)
	if live := readFile(t, credsPath); !strings.Contains(live, mainToken) {
		t.Fatalf("live state must stay on the previous login: %s", live)
	}
}

// TestLoginCapturesChangedAuth: a login flow that rewrites the credential is
// captured and becomes active.
func TestLoginCapturesChangedAuth(t *testing.T) {
	app, _ := newLoginTestApp(t, swapToPersonalToken(t))
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", false) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "now active") {
		t.Fatalf("expected active confirmation: %s", out)
	}
	if _, found, err := account.Load(app.Paths.AccountDir("claude", "main")); err != nil || !found {
		t.Fatalf("account must be captured (found=%v err=%v)", found, err)
	}
}

// TestLoginRestorePutsPreviousLoginBack: --restore captures the new login
// and ends on the previous one.
func TestLoginRestorePutsPreviousLoginBack(t *testing.T) {
	app, credsPath := newLoginTestApp(t, swapToPersonalToken(t))
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", true) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "restored the previous login") {
		t.Fatalf("expected restore confirmation: %s", out)
	}
	if live := readFile(t, credsPath); !strings.Contains(live, mainToken) {
		t.Fatalf("previous login must be restored: %s", live)
	}
	if _, found, err := account.Load(app.Paths.AccountDir("claude", "main")); err != nil || !found {
		t.Fatalf("account must be captured (found=%v err=%v)", found, err)
	}
}

func TestRecoveryWithoutLoginSupport(t *testing.T) {
	app := testApp(t, nil)
	code, out := captureStdout(t, func() int {
		return runLogin(context.Background(), app, commonOpts{Format: formatJSON}, constants.ToolAgy, "main", true)
	})
	mustExit(t, constants.ExitUnsupported, code, out)
	global := globalLoginRemedy(constants.ToolAgy, "main", loginRoute{active: true})
	bound := pinLoginRemedy(constants.ToolAgy, "~/code/side-project").Error()
	for _, want := range []string{"kae cannot launch a login", "verify the live agy login belongs to account main", "kae add --no-login agy main"} {
		if !strings.Contains(global.Error(), want) {
			t.Fatalf("missing %q: %s", want, global)
		}
	}
	for _, want := range []string{"kae cannot launch a login", "mise activation, trust", "bound store"} {
		if !strings.Contains(bound, want) {
			t.Fatalf("missing %q: %s", want, bound)
		}
	}
	if strings.Contains(global.Error()+bound, "kae add --restore") || strings.Contains(bound, "kae relogin") {
		t.Fatal("recommended unsupported login")
	}
}

// While the real user settings name a managed login, the official login kae starts
// for kae add would write into that login, which kae neither compares nor
// captures. The child gets --settings with the empty value, which selects the
// global login item; without the entry it gets its arguments as they are.
// Ordinary Claude keeps following the named login, so kae add of another account
// restores the previous login and identity instead of making it active: the active
// record, the reference and the identity keep naming one account. --restore is
// refused there before any login, and so is kae add of the active account: the
// ordinary terminal reads the managed login, so the global one it renews is
// unused. Where the settings name a login of the user's own and the managed
// login cannot run (this Linux fixture), no command makes the account usable,
// so the message names none.
func TestLoginSelectsTheGlobalItemUnderTheUserSettingsReference(t *testing.T) {
	for _, tc := range []struct {
		name       string
		account    string
		reference  bool
		own        bool
		restore    bool
		refused    bool
		wantActive string
	}{
		{name: "no reference", wantActive: "side"},
		{name: "reference", reference: true, wantActive: "main"},
		{name: "reference with --restore", reference: true, restore: true, refused: true},
		{name: "reference, active account", account: "main", reference: true, refused: true},
		{name: "login of the user's own", reference: true, own: true, wantActive: "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, credsPath := newLoginTestApp(t, nil)
			if err := app.saveActive(map[string]string{"claude": "main"}, ""); err != nil {
				t.Fatal(err)
			}
			var dir string
			if tc.own {
				dir = t.TempDir()
				writeFile(t, app.claudeUserSettingsPath(), `{"env":{"`+claudeadapter.EnvSecureStorageDir+`":"`+dir+`"}}`)
			} else if tc.reference {
				enrollClaudeManagedLogin(t, app, "main")
				dir = filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst)
				if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
					t.Fatal(err)
				}
			}
			identityPath := filepath.Join(app.Env.Home, ".claude.json")
			var args []string
			withInteractive(t, func(_ context.Context, _ []string, name string, rest ...string) (int, error) {
				args = append([]string{name}, rest...)
				swapToPersonalToken(t)(credsPath)
				writeFile(t, identityPath, `{"oauthAccount":`+fixtureClaudeOAuth("side")+`}`)
				return 0, nil
			})
			code, out := captureStdout(t, func() int {
				return runLogin(context.Background(), app, commonOpts{Format: formatText}, "claude", cmp.Or(tc.account, "side"), tc.restore)
			})
			if tc.refused {
				mustExit(t, constants.ExitUnsafeRefused, code, out)
				if args != nil {
					t.Fatalf("the refused login ran: %q", args)
				}
				return
			}
			mustExit(t, constants.ExitOK, code, out)
			st, err := app.loadState()
			if err != nil {
				t.Fatal(err)
			}
			if got := st.Active["claude"]; got != tc.wantActive {
				t.Fatalf("active claude account = %q, want %q: %s", got, tc.wantActive, out)
			}
			if identity := readFile(t, identityPath); !strings.Contains(identity, tc.wantActive+"-uuid") {
				t.Fatalf("the identity must name the active account %s: %s", tc.wantActive, identity)
			}
			if _, found, err := account.Load(app.Paths.AccountDir("claude", "side")); err != nil || !found {
				t.Fatalf("claude/side must be captured (found=%v err=%v)", found, err)
			}
			if !tc.reference {
				if !slices.Equal(args, loginCommand(constants.ToolClaude)) {
					t.Fatalf("the login got %q, want %q", args, loginCommand(constants.ToolClaude))
				}
				return
			}
			if tc.own {
				if strings.Contains(out, claudeReloginCommand("side")) || !strings.Contains(out, "requires macOS") {
					t.Fatalf("kae add must say why claude/side cannot be used, naming no command: %s", out)
				}
				return
			}
			wantClaudeSettingsRef(t, app, claudeUserSettingsRef{Value: dir, Present: true}, "kae add")
			if v, set, _ := settingsEnv(t, args); !set || v != "" {
				t.Fatalf("the login's --settings must set %s to the empty value: %q", claudeadapter.EnvSecureStorageDir, args)
			}
			if args[0] != "claude" || args[len(args)-1] != "/login" {
				t.Fatalf("the login command changed: %q", args)
			}
			if !tc.restore && (!strings.Contains(out, claudeReloginCommand("side")) || !strings.Contains(out, claudeManagedUseCommand("side"))) {
				t.Fatalf("kae add must name the managed login enrollment and kae use of claude/side: %s", out)
			}
		})
	}
}
