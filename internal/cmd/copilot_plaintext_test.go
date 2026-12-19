package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A copilot switch warns, before it writes, that a token copilot may keep in
// plain text is not switched, and still succeeds with exit 0 (docs/ADAPTERS.md
// § Plain-text token store). The fixture holds no real token.
func TestCopilotSwitchWarnsOfPlaintextTokenStore(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings string
		config   string // extra members of config.json
		wantWarn bool
	}{
		{"setting off", `{"storeTokenPlaintext": false}`, "", false},
		{"setting on", `{"storeTokenPlaintext": true}`, "", true},
		{"authTokens present", `{}`, `,"authTokens": {"https://github.com:main": "fixture"}`, true},
		{"authTokens empty", `{}`, `,"authTokens": {}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatText}
			cfg := filepath.Join(app.Env.Home, ".copilot", "config.json")
			pointer := func(login string) string {
				return "// managed automatically\n{\n  \"lastLoggedInUser\": {\"host\":\"https://github.com\",\"login\":\"" + login + "\"}" + tc.config + "\n}\n"
			}
			for _, login := range []string{"main", "side"} {
				writeFile(t, cfg, pointer(login))
				code, out := captureStdout(t, func() int {
					return runCapture(ctx, app, opts, constants.ToolCopilot, login)
				})
				mustExit(t, constants.ExitOK, code, out)
			}
			writeFile(t, filepath.Join(app.Env.Home, ".copilot", "settings.json"), tc.settings)

			code, _, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, app, opts, constants.ToolCopilot, "main")
			})
			mustExit(t, constants.ExitOK, code, stderr)
			got := strings.Contains(stderr, "kae: warning: copilot: ") && strings.Contains(stderr, "kae repoints only /lastLoggedInUser")
			if got != tc.wantWarn {
				t.Fatalf("plain-text warning = %v, want %v; stderr:\n%s", got, tc.wantWarn, stderr)
			}
			data, err := os.ReadFile(cfg)
			if err != nil || !strings.Contains(string(data), `"login":"main"`) {
				t.Fatalf("the switch must still write the pointer: %v\n%s", err, data)
			}
		})
	}
}
