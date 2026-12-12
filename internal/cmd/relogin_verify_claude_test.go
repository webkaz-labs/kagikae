package cmd

import (
	"bytes"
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
	const workspace = "registered-workspace-digest"
	for _, tc := range []struct {
		name, email, reason            string
		change, missingProfile, cancel bool
		digest, wantStatus             string
	}{
		{name: "same email", email: "you@example.com", wantStatus: constants.ReloginStatusEmailMatched},
		{name: "same workspace", email: "you@example.com", digest: workspace, wantStatus: constants.ReloginStatusVerified},
		{name: "workspace differs", email: "you@example.com", digest: "another-workspace-digest", wantStatus: constants.ReloginStatusEmailMatched},
		{name: "other email", email: "side@example.com", reason: constants.ReloginReasonOwnershipMismatch},
		{name: "missing Chrome profile directory", missingProfile: true, reason: constants.ReloginReasonBrowserProfileUnavailable},
		{name: "canceled with matching identity", email: "you@example.com", digest: workspace, cancel: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "no isolated identity", reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "capture changed during approval", email: "you@example.com", reason: constants.ReloginReasonOwnershipUnverified, change: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
			if tc.missingProfile {
				profile := app.Config.Browser.Profiles["work"]
				if err := os.Remove(filepath.Join(app.Env.Home, reloginChromeDataRoot, profile.Directory)); err != nil {
					t.Fatal(err)
				}
			}
			app.Env.LookPath = func(string) (string, error) {
				if tc.missingProfile {
					t.Fatal("missing Chrome profile should stop before resolving the Claude executable")
				}
				return "/fixture/bin/claude", nil
			}
			query := runner.QueryBounded
			t.Cleanup(func() { runner.QueryBounded = query })
			runner.QueryBounded = func(context.Context, string, string, ...string) (string, int) {
				t.Fatal("verification fixture should not start a subprocess")
				return "", 1
			}
			dir := app.Paths.AccountDir(constants.ToolClaude, "main")
			capture := account.Account{Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com", CapturedAt: app.Now(), ClaudeIdentityDigest: workspace}
			if err := account.Save(dir, capture); err != nil {
				t.Fatal(err)
			}
			metadata := filepath.Join(dir, "account.toml")
			before, err := os.ReadFile(metadata)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			status, err := app.verifyClaudeBrowserRelogin(ctx, "main", app.reloginChromeProfile(constants.ToolClaude, "main"), func(_ context.Context, binary string, _ adapter.Env, _ func(context.Context, string) error) (claude.BrowserLoginIdentity, error) {
				if tc.missingProfile {
					t.Fatal("missing Chrome profile should stop before browser verification")
				}
				if binary != "/fixture/bin/claude" {
					t.Fatal("unexpected browser verifier executable")
				}
				if tc.change {
					capture.Identity = "side@example.com"
					if err := account.Save(dir, capture); err != nil {
						t.Fatal(err)
					}
				}
				if tc.cancel {
					cancel()
				}
				return claude.BrowserLoginIdentity{Email: tc.email, WorkspaceDigest: tc.digest}, nil
			}, true, nil, nil, nil)
			if tc.cancel && ctx.Err() == nil {
				t.Fatal("fixture did not reach the verifier before cancellation")
			}
			if !tc.change {
				after, err := os.ReadFile(metadata)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("browser verification changed registered account metadata (read error: %v)", err)
				}
			}
			if tc.reason == "" {
				if err != nil || status != tc.wantStatus {
					t.Fatalf("status %q (want %q), error %v", status, tc.wantStatus, err)
				}
				return
			}
			var failure *cmdError
			if status != "" || !errors.As(err, &failure) || failure.exit != constants.ExitUnsafeRefused ||
				failure.reason != tc.reason || strings.Contains(err.Error(), "@example.com") {
				t.Fatalf("unexpected status %q, error %v", status, err)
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
	runner.QueryBounded = func(_ context.Context, _ string, program string, args ...string) (string, int) {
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
