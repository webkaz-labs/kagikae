package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestClaudeBrowserVerificationMatchesCapturedEmail(t *testing.T) {
	for _, tc := range []struct {
		name, email, reason string
		change              bool
		digest, wantStatus  string
	}{
		{name: "same email", email: "you@example.com", wantStatus: constants.ReloginStatusEmailMatched},
		{name: "same workspace", email: "you@example.com", digest: "registered-workspace-digest", wantStatus: constants.ReloginStatusVerified},
		{name: "workspace differs", email: "you@example.com", digest: "another-workspace-digest", wantStatus: constants.ReloginStatusEmailMatched},
		{name: "other email", email: "side@example.com", reason: constants.ReloginReasonOwnershipMismatch},
		{name: "no isolated identity", reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "capture changed during approval", email: "you@example.com", reason: constants.ReloginReasonOwnershipUnverified, change: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
			app.Env.LookPath = func(string) (string, error) { return "/fixture/bin/claude", nil }
			dir := app.Paths.AccountDir(constants.ToolClaude, "main")
			capture := account.Account{Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com", CapturedAt: app.Now(), ClaudeIdentityDigest: "registered-workspace-digest"}
			if err := account.Save(dir, capture); err != nil {
				t.Fatal(err)
			}
			status, err := app.verifyClaudeBrowserRelogin(t.Context(), "main", func(_ context.Context, binary string, _ adapter.Env, _ func(context.Context, string) error) (claude.BrowserLoginIdentity, error) {
				if binary != "/fixture/bin/claude" {
					t.Fatal("unexpected browser verifier executable")
				}
				if tc.change {
					capture.Identity = "side@example.com"
					if err := account.Save(dir, capture); err != nil {
						t.Fatal(err)
					}
				}
				return claude.BrowserLoginIdentity{Email: tc.email, WorkspaceDigest: tc.digest}, nil
			})
			if tc.reason == "" {
				if err != nil || status != tc.wantStatus {
					t.Fatalf("status %q (want %q), error %v", status, tc.wantStatus, err)
				}
				return
			}
			var failure *cmdError
			if !errors.As(err, &failure) || failure.reason != tc.reason || strings.Contains(err.Error(), "@example.com") {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestClaudeBrowserExecutableResolvesMiseShim(t *testing.T) {
	root := t.TempDir()
	mise := filepath.Join(root, "mise")
	resolved := filepath.Join(root, "installed-claude")
	for _, path := range []string{mise, resolved} {
		if err := os.WriteFile(path, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	shim := filepath.Join(root, "shims", "claude")
	if err := os.Mkdir(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mise, shim); err != nil {
		t.Fatal(err)
	}
	app := testApp(t, nil)
	app.Env.LookPath = func(name string) (string, error) {
		switch name {
		case "claude":
			return shim, nil
		case "mise":
			return mise, nil
		default:
			return "", os.ErrNotExist
		}
	}
	query := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = query })
	runner.QueryBounded = func(_ context.Context, program string, args ...string) (string, int) {
		if program != mise || !slices.Equal(args, []string{"which", "claude"}) {
			t.Fatalf("unexpected resolution call: %s %v", program, args)
		}
		return resolved + "\n", 0
	}
	got, err := app.claudeBrowserExecutable(t.Context())
	if err != nil || got != resolved {
		t.Fatalf("got resolved = %t, error %v", got == resolved, err)
	}
}
