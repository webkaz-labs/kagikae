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
	"time"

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
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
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
				if name != "/usr/bin/open" || !slices.Equal(args, []string{"-gn", "-a", "/Applications/Google Chrome.app", "--args", "--user-data-dir=" + filepath.Join(app.Env.Home, reloginChromeDataRoot), "--profile-directory=Profile 2", "--open-in-background", url}) {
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

func TestStageCodexBrowserReloginReturnsOnlyVerifiedCredential(t *testing.T) {
	const failed = constants.ReloginReasonBrowserVerificationFailed
	for _, tc := range []struct {
		name, reason string
	}{
		{"verified", ""},
		{"canceled after write", failed},
		{"wrong workspace", failed},
		{"no refresh token", failed},
		{"ambiguous refresh token", failed},
		{"expired", failed},
		{"file symlink", failed},
		{"replaced store", failed},
		{"saved capture refreshed", constants.ReloginReasonOwnershipUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			writeFile(t, filepath.Join(app.codexSharedRunHome("main"), codexSharedSeededFile), "")
			saved := app.codexBrowserCapture(t.Context(), "main")
			wantSaved := saved
			workspace := officialQuotaFixtureWorkspace
			if tc.name == "wrong workspace" {
				workspace = "fixture-other-workspace"
			}
			expiry := app.Now().Add(time.Hour)
			if tc.name == "expired" {
				expiry = app.Now()
			}
			staged, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, workspace, expiry)
			switch tc.name {
			case "ambiguous refresh token":
				staged = append(bytes.TrimSuffix(staged, []byte("}}")), []byte(`,"refresh_token":"fixture-refresh-token","REFRESH_TOKEN":"fixture-other-token"}}`)...)
			case "no refresh token":
			default:
				staged = append(bytes.TrimSuffix(staged, []byte("}}")), []byte(`,"refresh_token":"fixture-refresh-token"}}`)...)
			}
			principal, ok := (codex.Codex{}).CapturedQuotaPrincipal(saved)
			if !ok {
				t.Fatal("the fixture capture lacks an owner")
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var root string
			got, err := app.codexBrowserRelogin(ctx, "main", constants.ToolCodex, func(_ context.Context, _ string, workdir string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				root = workdir
				store := filepath.Join(root, "codex")
				path := filepath.Join(store, "auth.json")
				if tc.name == "replaced store" {
					if err := os.Rename(store, store+"-old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(store, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if tc.name == "file symlink" {
					source := filepath.Join(t.TempDir(), "auth.json")
					if err := os.WriteFile(source, staged, 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(source, path); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, staged, 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.name == "saved capture refreshed" {
					wantSaved, _ = quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, workspace, expiry.Add(time.Hour))
					ref := account.SecretRef(constants.ToolCodex, "main", "auth")
					if err := testBackend(t, app).Set(t.Context(), ref, wantSaved); err != nil {
						t.Fatal(err)
					}
				}
				if tc.name == "canceled after write" {
					cancel()
				}
				return principal, nil
			}, codexBrowserLoginOptions{stage: true})
			if root == "" {
				t.Fatal("the staged login did not run")
			}
			if _, statErr := os.Lstat(root); !os.IsNotExist(statErr) {
				t.Fatal("the staged store survived the command")
			}
			if tc.reason == "" {
				if err != nil || !bytes.Equal(got.payload, staged) {
					t.Fatalf("did not return the exact verified credential: %v", err)
				}
			} else {
				var refusal *cmdError
				if got.payload != nil || !errors.As(err, &refusal) || refusal.reason != tc.reason {
					t.Fatalf("unexpected staged refusal: %v", err)
				}
			}
			if after := app.codexBrowserCapture(t.Context(), "main"); !bytes.Equal(after, wantSaved) {
				t.Fatal("the staging command changed the saved capture")
			}
		})
	}
}

const fixtureMappedChromeConfig = `version = 1
[browser.profiles.work]
directory = "Profile 2"
[browser.accounts.codex]
main = "work"
`

func TestReloginRefusesChangedChromeMappingBeforeOpen(t *testing.T) {
	app := testApp(t, nil)
	configureBrowserVerificationFixture(t, app)
	writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
	profile := app.reloginChromeProfile(constants.ToolCodex, "main")
	if profile == nil || !app.reloginProfileStillSelected(profile) {
		t.Fatal("the original profile must be valid")
	}
	writeFile(t, app.ConfigPath, strings.Replace(fixtureMappedChromeConfig, "Profile 2", "Profile 3", 1))
	err := app.openReloginChrome(t.Context(), profile, "https://auth.openai.com/oauth/authorize", true, nil, nil)
	var refusal *cmdError
	if !errors.As(err, &refusal) || refusal.reason != constants.ReloginReasonBrowserProfileChanged {
		t.Fatalf("the stale mapping was not refused: %v", err)
	}
}

func TestBackgroundReloginUsesInitializedDedicatedProfile(t *testing.T) {
	env := map[string]string{}
	app := testApp(t, env)
	const id = "00112233445566778899aabbccddeeff"
	prefs := filepath.Join(dedicatedChromeRoot(app.Paths, id), "Default", "Preferences")
	if app.allowsBackgroundRelogin(id) {
		t.Fatal("an empty profile should open in Chrome for its first sign-in")
	}
	writeFile(t, prefs, "{}")
	if !app.allowsBackgroundRelogin(id) {
		t.Fatal("an initialized profile should be tried in the background")
	}
	env["KAE_RELOGIN_HEADLESS"] = "0"
	if app.allowsBackgroundRelogin(id) {
		t.Fatal("the explicit browser override should open Chrome")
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
