// Copilot adapter tests: config pointer, COPILOT_HOME, detection and broken config.

package adapter_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter/copilot"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const copilotConfigFixture = `// User settings belong in settings.json.
// This file is managed automatically.
{
  "trustedFolders": ["/workspaces"],
  "lastLoggedInUser": {"host":"https://github.com","login":"main"},
  "loggedInUsers": [{"host":"https://github.com","login":"main"}]
}
`

func TestCopilotArtifactsJSONCPointer(t *testing.T) {
	env := testEnv(t, "darwin", nil)
	specs, err := copilotAdapter.Artifacts(context.Background(), env)
	if err != nil || len(specs) != 1 {
		t.Fatalf("unexpected specs: %+v %v", specs, err)
	}
	if specs[0].Kind != constants.KindJSONPointer || specs[0].Pointer != "/lastLoggedInUser" || !specs[0].JSONC {
		t.Fatalf("expected a JSONC json-pointer spec: %+v", specs[0])
	}
	if specs[0].Target != filepath.Join(env.Home, ".copilot", "config.json") {
		t.Fatalf("unexpected target: %+v", specs[0])
	}
}

// COPILOT_HOME replaces ~/.copilot outright — it is the config directory itself,
// not a parent. Re-measured on 1.0.79, where it is also the mechanism copilot's own
// (deprecated) --config-dir flag points users at.
func TestCopilotHonorsCopilotHome(t *testing.T) {
	copilotHome := t.TempDir()
	env := testEnv(t, "darwin", map[string]string{copilot.EnvHome: copilotHome})
	specs, err := copilotAdapter.Artifacts(context.Background(), env)
	if err != nil || len(specs) != 1 {
		t.Fatalf("unexpected specs: %+v %v", specs, err)
	}
	if specs[0].Target != filepath.Join(copilotHome, "config.json") {
		t.Fatalf("COPILOT_HOME not honored: %+v", specs[0])
	}
	// The default location must not be consulted at all: a config.json there is
	// a different account's pointer, so reading it would report the wrong login.
	write(t, filepath.Join(env.Home, ".copilot", "config.json"), copilotConfigFixture)
	info, err := copilotAdapter.Detect(context.Background(), env)
	if err != nil || info.AuthPresent {
		t.Fatalf("$HOME/.copilot must be ignored while COPILOT_HOME is set: %+v %v", info, err)
	}
	write(t, filepath.Join(copilotHome, "config.json"), copilotConfigFixture)
	info, err = copilotAdapter.Detect(context.Background(), env)
	if err != nil || !info.AuthPresent {
		t.Fatalf("COPILOT_HOME config.json not detected: %+v %v", info, err)
	}
	if len(info.Warnings) != 0 {
		t.Fatalf("an absolute COPILOT_HOME must not warn: %+v", info.Warnings)
	}
}

// A relative COPILOT_HOME resolves against the *tool's* working directory, and
// kae is invoked from anywhere in a project — so the file kae writes is the file
// copilot reads only while both run from the same directory. kae keeps following
// the value (there is no default to fall back to while it is set) and warns,
// because the alternative is a silently wrong write with every guard green.
func TestCopilotWarnsOnRelativeCopilotHome(t *testing.T) {
	wantEnvConflictWarning(t, copilotAdapter,
		map[string]string{copilot.EnvHome: ".copilot-local"}, copilot.EnvHome+" is relative")
}

// copilot may keep its token in a plain-text config file, which kae does not
// switch. The warning is read from fixtures only, names no value, and a clean
// config stays silent (docs/ADAPTERS.md § Plain-text token store).
func TestCopilotWarnsOnPlaintextTokenStore(t *testing.T) {
	const secret = "ghp_fixture_not_a_token"
	const (
		setting = copilot.PlaintextSettingWarning
		tokens  = copilot.PlaintextTokensWarning
	)
	keys := func(body string) string {
		return `{"lastLoggedInUser": {"login":"main"}, ` + body + `}`
	}
	cases := []struct {
		name  string
		files map[string]string
		want  []string // the plain-text warnings, in order; nil means none
	}{
		{"clean", map[string]string{"config.json": copilotConfigFixture}, nil},
		{"setting true in settings.json", map[string]string{
			"config.json": copilotConfigFixture, "settings.json": `{"storeTokenPlaintext": true}`,
		}, []string{setting}},
		{"setting true in config.json", map[string]string{
			"config.json": "// c\n" + keys(`"storeTokenPlaintext": true`),
		}, []string{setting}},
		{"snake_case setting in settings.json", map[string]string{
			"config.json": copilotConfigFixture, "settings.json": `{"store_token_plaintext": true}`,
		}, []string{setting}},
		{"snake_case setting in config.json", map[string]string{
			"config.json": keys(`"store_token_plaintext": true`),
		}, []string{setting}},
		{"setting in both files warns once", map[string]string{
			"config.json": keys(`"storeTokenPlaintext": true`), "settings.json": `{"storeTokenPlaintext": true}`,
		}, []string{setting}},
		{"false in settings.json, true in config.json", map[string]string{
			"config.json": keys(`"storeTokenPlaintext": true`), "settings.json": `{"storeTokenPlaintext": false}`,
		}, []string{setting}},
		{"setting false", map[string]string{
			"config.json": copilotConfigFixture, "settings.json": `{"storeTokenPlaintext": false}`,
		}, nil},
		{"setting is a string", map[string]string{
			"config.json": copilotConfigFixture, "settings.json": `{"storeTokenPlaintext": "true"}`,
		}, nil},
		{"authTokens present", map[string]string{
			"config.json": keys(`"authTokens": {"https://github.com:main": "` + secret + `"}`),
		}, []string{tokens}},
		{"copilotTokens present", map[string]string{
			"config.json": keys(`"copilotTokens": ["` + secret + `"]`),
		}, []string{tokens}},
		{"both token keys warn once", map[string]string{
			"config.json": keys(`"authTokens": {"a": "` + secret + `"}, "copilotTokens": ["` + secret + `"]`),
		}, []string{tokens}},
		{"setting and tokens", map[string]string{
			"config.json": keys(`"authTokens": {"a": "` + secret + `"}`), "settings.json": `{"storeTokenPlaintext": true}`,
		}, []string{setting, tokens}},
		{"empty token keys", map[string]string{
			"config.json": keys(`"authTokens": {}, "copilotTokens": null`),
		}, nil},
		{"empty string token key", map[string]string{
			"config.json": keys(`"authTokens": ""`),
		}, nil},
		{"unparseable settings", map[string]string{
			"config.json": copilotConfigFixture, "settings.json": `{not json`,
		}, nil},
	}
	plaintext := func(msgs []string) []string {
		var got []string
		for _, m := range msgs {
			if m == setting || m == tokens {
				got = append(got, m)
			}
		}
		return got
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := testEnv(t, "linux", nil)
			for name, body := range tc.files {
				write(t, filepath.Join(env.Home, ".copilot", name), body)
			}
			info, err := copilotAdapter.Detect(context.Background(), env)
			if err != nil {
				t.Fatalf("detect: %v", err)
			}
			var detect, doctor []string
			for _, w := range info.Warnings {
				detect = append(detect, w.Error())
				if strings.Contains(w.Error(), secret) || strings.Contains(w.Error(), env.Home) {
					t.Fatalf("warning leaks a value or path: %q", w.Error())
				}
			}
			for _, check := range copilotAdapter.Doctor(context.Background(), env) {
				if check.Code == constants.CheckEnvConflict && check.Status == constants.StatusWarn {
					doctor = append(doctor, check.Message.Error())
				}
			}
			if got := plaintext(detect); !slices.Equal(got, tc.want) {
				t.Fatalf("Detect plain-text warnings = %q, want %q", got, tc.want)
			}
			if got := plaintext(doctor); !slices.Equal(got, tc.want) {
				t.Fatalf("Doctor plain-text warnings = %q, want %q", got, tc.want)
			}
		})
	}
}

// A COPILOT_HOME directory is where the setting is read, not the default one.
func TestCopilotPlaintextWarningFollowsCopilotHome(t *testing.T) {
	home := t.TempDir()
	env := testEnv(t, "linux", map[string]string{copilot.EnvHome: home})
	write(t, filepath.Join(env.Home, ".copilot", "settings.json"), `{"storeTokenPlaintext": true}`)
	write(t, filepath.Join(home, "config.json"), copilotConfigFixture)
	info, err := copilotAdapter.Detect(context.Background(), env)
	if err != nil || len(info.Warnings) != 0 {
		t.Fatalf("the default directory must not be read: %+v %v", info.Warnings, err)
	}
	write(t, filepath.Join(home, "settings.json"), `{"storeTokenPlaintext": true}`)
	wantEnvConflictWarningIn(t, env, copilotAdapter, "storeTokenPlaintext")
}

func TestCopilotDetect(t *testing.T) {
	env := testEnv(t, "linux", nil)
	info, err := copilotAdapter.Detect(context.Background(), env)
	if err != nil || info.AuthPresent {
		t.Fatalf("no config.json should mean no auth: %+v %v", info, err)
	}

	cfg := filepath.Join(env.Home, ".copilot", "config.json")
	write(t, cfg, copilotConfigFixture)
	info, err = copilotAdapter.Detect(context.Background(), env)
	if err != nil || !info.AuthPresent || info.Driver != constants.DriverCopilotConfigPointer {
		t.Fatalf("unexpected: %+v %v", info, err)
	}

	// env override is warned about.
	env = testEnv(t, "linux", map[string]string{"GH_TOKEN": "x"})
	write(t, filepath.Join(env.Home, ".copilot", "config.json"), copilotConfigFixture)
	info, _ = copilotAdapter.Detect(context.Background(), env)
	warned := false
	for _, w := range info.Warnings {
		if strings.Contains(w.Error(), "GH_TOKEN") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("expected GH_TOKEN warning: %+v", info.Warnings)
	}
}

func TestCopilotRefusesBrokenConfig(t *testing.T) {
	env := testEnv(t, "linux", nil)
	write(t, filepath.Join(env.Home, ".copilot", "config.json"), `// c`+"\n"+`{not json`)
	checks := copilotAdapter.Doctor(context.Background(), env)
	foundError := false
	for _, check := range checks {
		if check.Code == constants.CheckAuthPresent && check.Status == constants.StatusError {
			foundError = true
		}
	}
	if !foundError {
		t.Fatalf("doctor should flag the unparseable config: %+v", checks)
	}
}
