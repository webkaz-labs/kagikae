package cmd

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestOfficialCodexQuotaRequiresUniqueStableRegistration(t *testing.T) {
	const workspace = "fixture-workspace"
	const primaryUser = "fixture-user-primary"
	const otherUser = "fixture-user-alternative"
	const result = `{"accountId":"fixture-workspace","rateLimits":{"primary":{"usedPercent":47,"windowDurationMins":300,"resetsAt":1800000000}}}`
	principal := func(user string) []byte {
		return []byte(`{"account":{"type":"chatgpt"},"userId":"` + user + `","workspaceRouting":{"chatgptAccountId":"` + workspace + `","backendOrigin":"https://chatgpt.com"}}`)
	}

	for _, tc := range []struct {
		name, secondUser, after, quota string
		wantRequest, wantSuccess       bool
	}{
		{"unique user in shared workspace", otherUser, primaryUser, result, true, true},
		{"duplicate registration", primaryUser, primaryUser, result, false, false},
		{"other backend", otherUser, primaryUser, result, false, false},
		{"changed user in same workspace", otherUser, otherUser, result, true, false},
		{"different response workspace", otherUser, primaryUser, strings.Replace(result, workspace, "foreign-workspace", 1), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			binary := filepath.Join(app.Env.Home, "bin", "codex")
			app.Env.LookPath = func(string) (string, error) { return binary, nil }
			for name, user := range map[string]string{"main": primaryUser, "side": tc.secondUser} {
				ref := account.SecretRef(constants.ToolCodex, name, "auth")
				item := account.Account{
					Tool: constants.ToolCodex, Name: name, CapturedAt: app.Now(),
					Artifacts: map[string]account.Artifact{"auth": {Present: true, SecretRef: ref}},
				}
				if err := account.Save(app.Paths.AccountDir(item.Tool, item.Name), item); err != nil {
					t.Fatal(err)
				}
				payload, _ := quotaLiveLogin(user, user, workspace, app.Now().Add(-time.Hour))
				if err := testBackend(t, app).Set(ctx, ref, payload); err != nil {
					t.Fatal(err)
				}
			}

			var writes officialQuotaTestPipe
			original := runner.RunOwnedStdio
			t.Cleanup(func() { runner.RunOwnedStdio = original })
			runner.RunOwnedStdio = func(_ context.Context, executable, workdir string, _ []string, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				if executable != binary || !filepath.IsAbs(workdir) || len(args) != 7 || args[0] != "app-server" {
					t.Error("launcher did not use the expected stdio app-server command")
				}
				before := principal(primaryUser)
				if tc.name == "other backend" {
					before = []byte(strings.Replace(string(before), "https://chatgpt.com", "https://example.com", 1))
				}
				wire := "{\"id\":1,\"result\":{}}\n" +
					"{\"id\":2,\"result\":" + string(before) + "}\n" +
					"{\"id\":3,\"result\":" + tc.quota + "}\n" +
					"{\"id\":4,\"result\":" + string(principal(tc.after)) + "}\n"
				return exchange(&writes, strings.NewReader(wire))
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runOfficialCodexQuota(ctx, app, commonOpts{Format: formatJSON})
			})
			sent := strings.Contains(writes.String(), `"method":"account/rateLimits/read"`)
			if (code == 0) != tc.wantSuccess || sent != tc.wantRequest {
				t.Fatalf("exit=%d quota requested=%v, want success %v and request %v", code, sent, tc.wantSuccess, tc.wantRequest)
			}
			if tc.wantSuccess && (!strings.Contains(stdout, `"account": "main"`) || !strings.Contains(stdout, `"used_percent": 47`)) {
				t.Fatalf("the verified account and window were not reported: %s", stdout)
			}
			for _, private := range []string{workspace, primaryUser, otherUser, "foreign-workspace"} {
				if strings.Contains(stdout+stderr, private) {
					t.Fatal("official quota reported an identifier")
				}
			}
		})
	}
}

type officialQuotaTestPipe struct{ bytes.Buffer }

func (*officialQuotaTestPipe) Close() error { return nil }
