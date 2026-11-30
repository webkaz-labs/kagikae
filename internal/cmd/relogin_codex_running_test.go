package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestRunningManagedCodexRelogin(t *testing.T) {
	for _, tc := range []struct {
		name         string
		code         int
		noDial       bool
		stopAt       int
		persistGrant string
	}{
		{name: "refresh", code: constants.ExitOK, persistGrant: "managed"},
		{name: "unchanged", code: constants.ExitAuthMissing},
		{name: "rpc-error", code: constants.ExitAuthMissing, stopAt: 5},
		{name: "different-grant-after", code: constants.ExitAuthMissing, persistGrant: "replacement"},
		{name: "cached-different-after", code: constants.ExitAuthMissing, persistGrant: "managed"},
		{name: "colliding-token-after", code: constants.ExitAuthMissing, persistGrant: "managed"},
		{name: "wrong-server-account", code: constants.ExitAuthMissing, stopAt: 3},
		{name: "cached-different-grant", code: constants.ExitAuthMissing, stopAt: 4},
		{name: "copied-capture", code: constants.ExitUnsafeRefused, noDial: true},
		{name: "copied-global-grant", code: constants.ExitUnsafeRefused, noDial: true},
		{name: "unknown-server", code: constants.ExitLockBusy, noDial: true},
		{name: "ordinary-shared", code: constants.ExitLockBusy, noDial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			if tc.name == "refresh" {
				captureOfficialQuotaFixture(t, app, "side", officialQuotaFixtureOtherUser)
				if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "side", "auth"), []byte("{}")); err != nil {
					t.Fatal(err)
				}
			}
			home := app.codexSharedRunHome("main")
			before := runningCodexLoginFixture(app.Now().Add(-time.Hour), app.Now().Add(-time.Minute), "managed", "fixture-managed-token")
			capture := runningCodexLoginFixture(app.Now().Add(-2*time.Hour), app.Now().Add(-time.Minute), "saved", "fixture-saved-token")
			if tc.name == "copied-capture" {
				capture = before
			}
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, target, string(before))
			global := filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile)
			if tc.name == "copied-global-grant" {
				writeFile(t, global, string(runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "managed", "fixture-global-token")))
			}
			holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			mode := constants.RunConnectionTerminalLocal
			if tc.name == "ordinary-shared" {
				mode = constants.RunConnectionShared
			}
			var socket string
			var done <-chan error
			if tc.noDial {
				socket, _ = wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
				app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("unverified login or server was dialed")
					return nil, os.ErrPermission
				}
			} else {
				socket, done = wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
					if err := peer.Upgrade(); err != nil {
						return err
					}
					principal := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
					beforeReply := principal
					if tc.name == "wrong-server-account" {
						beforeReply = officialQuotaFixturePrincipal(officialQuotaFixtureOtherUser)
					}
					active := "managed"
					if tc.name == "cached-different-grant" {
						active = "previous"
					}
					refreshReply := `{"id":4,"result":` + principal + `}`
					if tc.name == "rpc-error" {
						refreshReply = `{"id":4,"error":{"code":-32603,"message":"fixture-private-diagnostic"}}`
					}
					observedAfter := "managed"
					if tc.name == "cached-different-after" {
						observedAfter = "replacement"
					}
					for index, step := range []struct{ request, reply string }{
						{`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_relogin","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`, `{"id":1,"result":{}}`},
						{`{"method":"initialized"}`, ""},
						{`{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + beforeReply + `}`},
						{`{"id":3,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`, `{"id":3,"result":{"activeSessionId":"` + active + `","sessions":[]}}`},
						{`{"id":4,"method":"account/read","params":{"refreshToken":true}}`, refreshReply},
						{`{"id":5,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`, `{"id":5,"result":{"activeSessionId":"` + observedAfter + `","sessions":[]}}`},
					} {
						frame, err := peer.ReadFrame()
						if tc.stopAt != 0 && index == tc.stopAt {
							if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
								return fmt.Errorf("unexpected request after account mismatch: %q, %v", frame.Payload, err)
							}
							return nil
						}
						if err != nil || frame.Op != wsrpctest.OpText || string(frame.Payload) != step.request {
							return fmt.Errorf("unexpected refresh request: %q, %v", frame.Payload, err)
						}
						if index == 4 && tc.persistGrant != "" {
							token := "fixture-next-token"
							if tc.name == "colliding-token-after" {
								token = "fixture-saved-token"
							}
							after := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), tc.persistGrant, token)
							if err := os.WriteFile(target, after, 0o600); err != nil {
								return err
							}
						}
						if step.reply != "" {
							if err := peer.Send(wsrpctest.Text(step.reply)); err != nil {
								return err
							}
						}
					}
					frame, err := peer.ReadFrame()
					if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
						return fmt.Errorf("unexpected request after refresh: %q, %v", frame.Payload, err)
					}
					return nil
				})
			}
			route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			generation := runner.CodexAppServerGeneration(route, os.Getpid())
			if tc.name == "unknown-server" {
				generation = "different generation"
			}
			observeOfficialQuotaFixtureTerminal(t, app, mode, generation)
			report, err := app.reloginManagedCodex(t.Context(), "main", func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				t.Fatal("running server took the browser route")
				return codex.OfficialQuotaPrincipal{}, nil
			})
			if done != nil {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			if exitOf(err) != tc.code {
				t.Fatalf("relogin = %v, want exit %d", err, tc.code)
			}
			if err != nil && strings.Contains(err.Error(), "fixture-private-diagnostic") {
				t.Fatal("upstream diagnostic leaked")
			}
			if tc.code == constants.ExitOK && (report.Method != constants.ReloginMethodAppServerRefresh || report.PreservationID != "") {
				t.Fatalf("unexpected live refresh report: %+v", report)
			}
			saved, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			wantChanged := tc.persistGrant != ""
			if changed := !bytes.Equal(saved, before); changed != wantChanged {
				t.Fatalf("managed credential changed = %v, want %v", changed, wantChanged)
			}
		})
	}
}

func runningCodexLoginFixture(at, expires time.Time, grant, refresh string) []byte {
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, expires)
	return bytes.Replace(payload, []byte(`"tokens":{`),
		fmt.Appendf(nil, `"last_refresh":%q,"tokens":{"login_owner_id":%q,"refresh_token":%q,`, at.Format(time.RFC3339Nano), grant, refresh), 1)
}
