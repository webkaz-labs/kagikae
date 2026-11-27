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
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestCodexBrowserVerificationChecksSavedUserAndWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name, user, workspace, failure string
		captureChanged                 bool
	}{
		{"same user and workspace", officialQuotaFixtureUser, officialQuotaFixtureWorkspace, "", false},
		{"different user", officialQuotaFixtureOtherUser, officialQuotaFixtureWorkspace, constants.ReloginReasonOwnershipMismatch, false},
		{"same user in different workspace", officialQuotaFixtureUser, "fixture-other-workspace", constants.ReloginReasonOwnershipMismatch, false},
		{"missing provider user", "", officialQuotaFixtureWorkspace, constants.ReloginReasonBrowserVerificationFailed, false},
		{"missing provider workspace", officialQuotaFixtureUser, "", constants.ReloginReasonBrowserVerificationFailed, false},
		{"saved account changed during approval", officialQuotaFixtureUser, officialQuotaFixtureWorkspace, constants.ReloginReasonOwnershipUnverified, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{"PATH": "/fixture/bin", "OPENAI_API_KEY": quotaTokenCanary})
			configureBrowserVerificationFixture(t, app)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			ref := account.SecretRef(constants.ToolCodex, "main", "auth")
			backend := testBackend(t, app)
			before, _, err := backend.Get(t.Context(), ref)
			if err != nil {
				t.Fatal(err)
			}

			const url = "https://auth.openai.com/authorize?state=fixture-url-canary"
			originalQuery := runner.QueryBounded
			t.Cleanup(func() { runner.QueryBounded = originalQuery })
			opened := false
			runner.QueryBounded = func(_ context.Context, name string, args ...string) (string, int) {
				opened = true
				if name != "/usr/bin/open" || !slices.Equal(args, []string{"-gn", "-a", "/Applications/Google Chrome.app", "--args", "--user-data-dir=" + filepath.Join(app.Env.Home, reloginChromeDataRoot), "--profile-directory=Profile 2", url}) {
					t.Fatal("unexpected browser selector or opener")
				}
				return "", 0
			}

			var stage string
			err = app.verifyCodexBrowserRelogin(t.Context(), "main", func(ctx context.Context, binary, workdir string, env []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				stage = workdir
				if binary != "/fixture/bin/codex" || !slices.Contains(env, "HOME="+workdir) ||
					!slices.Contains(env, "CODEX_HOME="+filepath.Join(workdir, "codex")) ||
					strings.Contains(strings.Join(env, " "), quotaTokenCanary) {
					t.Fatal("test browser process did not get an isolated environment")
				}
				auth := filepath.Join(workdir, "codex", "auth.json")
				if _, err := os.Lstat(auth); !os.IsNotExist(err) {
					t.Fatal("test store was not empty")
				}
				if err := open(ctx, url); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(auth, []byte(quotaTokenCanary), 0o600); err != nil {
					t.Fatal(err)
				}
				user, userOK := adapter.NewResidentAccount(tc.user)
				workspace, workspaceOK := adapter.NewResidentAccount(tc.workspace)
				if !userOK || !workspaceOK {
					return codex.OfficialQuotaPrincipal{}, errors.New(quotaTokenCanary)
				}
				if tc.captureChanged {
					captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureOtherUser)
				}
				return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace}, nil
			})
			if !opened || stage == "" {
				t.Fatal("configured browser trial did not run")
			}
			if _, err := os.Lstat(stage); !os.IsNotExist(err) {
				t.Fatal("trial credential was retained")
			}
			if tc.failure == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var dismissed *cmdError
				if !errors.As(err, &dismissed) || dismissed.reason != tc.failure || strings.Contains(err.Error(), quotaTokenCanary) || strings.Contains(err.Error(), url) {
					t.Fatalf("unexpected verification refusal: %v", err)
				}
			}
			after, found, err := backend.Get(t.Context(), ref)
			if err != nil || !found || slices.Equal(before, after) == tc.captureChanged {
				t.Fatal("saved credential changed")
			}
		})
	}
}

func configureBrowserVerificationFixture(t *testing.T, app *App) {
	t.Helper()
	app.Env.GOOS = "darwin"
	app.Env.LookPath = func(string) (string, error) { return "/fixture/bin/codex", nil }
	app.Config.Browser = &config.Browser{
		Profiles: map[string]config.BrowserProfile{"work": {Directory: "Profile 2"}},
		Accounts: map[string]map[string]string{constants.ToolCodex: {"main": "work"}},
	}
	if err := os.MkdirAll(filepath.Join(app.Env.Home, "Library", "Application Support", "Google", "Chrome", "Profile 2"), 0o700); err != nil {
		t.Fatal(err)
	}
}
