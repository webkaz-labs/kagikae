package cmd

import (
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
// --restore is refused there before any login: the ordinary terminal reads the
// managed login, so the global one it renews is unused.
func TestLoginSelectsTheGlobalItemUnderTheUserSettingsReference(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reference bool
		restore   bool
		refused   bool
	}{
		{name: "no reference"},
		{name: "reference", reference: true},
		{name: "reference with --restore", reference: true, restore: true, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, credsPath := newLoginTestApp(t, nil)
			if tc.reference {
				enrollClaudeManagedLogin(t, app, "main")
				dir := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst)
				if err := app.writeClaudeUserSettingsRef("main", dir); err != nil {
					t.Fatal(err)
				}
			}
			var args []string
			withInteractive(t, func(_ context.Context, _ []string, name string, rest ...string) (int, error) {
				args = append([]string{name}, rest...)
				swapToPersonalToken(t)(credsPath)
				return 0, nil
			})
			code, out := captureStdout(t, func() int {
				return runLogin(context.Background(), app, commonOpts{Format: formatText}, "claude", "side", tc.restore)
			})
			if tc.refused {
				mustExit(t, constants.ExitUnsafeRefused, code, out)
				if args != nil {
					t.Fatalf("the refused login ran: %q", args)
				}
				return
			}
			mustExit(t, constants.ExitOK, code, out)
			if !tc.reference {
				if !slices.Equal(args, loginCommand(constants.ToolClaude)) {
					t.Fatalf("the login got %q, want %q", args, loginCommand(constants.ToolClaude))
				}
				return
			}
			if v, set, _ := settingsEnv(t, args); !set || v != "" {
				t.Fatalf("the login's --settings must set %s to the empty value: %q", claudeadapter.EnvSecureStorageDir, args)
			}
			if args[0] != "claude" || args[len(args)-1] != "/login" {
				t.Fatalf("the login command changed: %q", args)
			}
		})
	}
}
