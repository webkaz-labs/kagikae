package cmd

// Where kae cannot enroll a managed Claude login (any platform but macOS), a claude
// switch and a claude kae run -s copy the saved login, as every other tool does, and
// never name a login in the user settings (docs/CLI.md § kae use Semantics). These
// tests use testApp's linux platform as it is: no managed login fixture.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func TestClaudeManagedLoginPlatformIsMacOS(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "linux": false, "windows": false} {
		app := &App{}
		app.Env.GOOS = goos
		if got := app.claudeManagedLoginPlatform(); got != want {
			t.Errorf("%s: claudeManagedLoginPlatform = %v, want %v", goos, got, want)
		}
	}
}

// prepareClaudeUserSettingsDir gives the real home user settings that name no login,
// which a reference switch would write.
func prepareClaudeUserSettingsDir(t *testing.T, app *App) {
	t.Helper()
	writeFile(t, app.claudeUserSettingsPath(), `{"theme":"dark"}`)
}

// wantNoClaudeReference fails t if the user settings name a login or the state
// records the real home's reference.
func wantNoClaudeReference(t *testing.T, app *App, settingsBefore string) {
	t.Helper()
	if got := readFile(t, app.claudeUserSettingsPath()); got != settingsBefore {
		t.Errorf("the user settings changed: %s, was %s", got, settingsBefore)
	}
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{}, "a copying switch")
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; ok {
		t.Errorf("the state records a real-home reference: %+v", record)
	}
}

func TestUseClaudeCopiesTheSavedLoginWithoutManagedLogins(t *testing.T) {
	app := claudeCapturedApp(t) // no managed login
	prepareClaudeUserSettingsDir(t, app)
	if app.claudeManagedLoginPlatform() {
		t.Fatal("the fixture must run on a platform without managed logins")
	}
	ctx := context.Background()
	creds := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	identityFile := filepath.Join(app.Env.Home, ".claude.json")
	settings := readFile(t, app.claudeUserSettingsPath())
	credsBefore, identityBefore := readFile(t, creds), readFile(t, identityFile)

	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatJSON, DryRun: true}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var report switchReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Results) != 1 {
		t.Fatalf("not a one-result switch report: %v: %s", err, out)
	}
	res := report.Results[0]
	if res.Driver != constants.DriverClaudeFilePatch {
		t.Errorf("driver = %q, want %s", res.Driver, constants.DriverClaudeFilePatch)
	}
	pointers := []string{}
	for _, a := range res.Actions {
		pointers = append(pointers, a.Target+"#"+a.Pointer)
	}
	joined := strings.Join(pointers, " ")
	for _, want := range []string{".credentials.json#/claudeAiOauth", ".claude.json#/oauthAccount"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the preview does not write %s: %s", want, joined)
		}
	}
	if strings.Contains(joined, "settings.json") {
		t.Errorf("the preview writes the user settings: %s", joined)
	}
	if readFile(t, creds) != credsBefore || readFile(t, identityFile) != identityBefore {
		t.Error("a dry-run wrote the global login")
	}

	code, out, stderr = captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if got := readFile(t, creds); !strings.Contains(got, "mainToken") {
		t.Errorf("the switch did not copy main's login: %s", got)
	}
	if got := readFile(t, identityFile); !strings.Contains(got, "main-uuid") || !strings.Contains(got, `"projects"`) {
		t.Errorf("the switch did not patch main's /oauthAccount alone: %s", got)
	}
	wantNoClaudeReference(t, app, settings)
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != "main" {
		t.Fatalf("main is not active: %+v %v", st, err)
	}
}

func TestRunSharedClaudeCopiesTheSavedLoginWithoutManagedLogins(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env) // side is live; no managed login
		if f.app.claudeManagedLoginPlatform() {
			t.Fatal("the fixture must run on a platform without managed logins")
		}
		prepareClaudeUserSettingsDir(t, f.app)
		settings := readFile(t, f.app.claudeUserSettingsPath())
		before := env.readLive()

		code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, nil)
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !got.started {
			t.Fatal("the child did not start")
		}
		if !strings.Contains(got.during, mainToken) {
			t.Errorf("the child did not run on main's copied login:\n%s", got.during)
		}
		for _, arg := range got.args {
			if arg == "--settings" {
				t.Errorf("the child got --settings: %q", got.args)
			}
		}
		if v, ok := envValue(got.env, claudeadapter.EnvSecureStorageDir); ok {
			t.Errorf("the child's %s = %q, want it unset", claudeadapter.EnvSecureStorageDir, v)
		}
		if after := env.readLive(); after != before {
			t.Errorf("the run did not put the live login back:\n%s\nwas\n%s", after, before)
		}
		wantNoClaudeReference(t, f.app, settings)
	})
}
