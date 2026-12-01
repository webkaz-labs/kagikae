package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

const stockBrowserFixtureOwner = "10000000-0000-4000-8000-000000000001"

func TestNamedCodexReloginAppliesBrowserApprovalOnVerifiedStockServer(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
		exit int
	}{
		{"confirmed adoption", "confirmed", constants.ExitOK},
		{"already loaded skips forced refresh", "already-loaded", constants.ExitOK},
		{"cached owner after rejected refresh", "cached-rejected", constants.ExitOK},
		{"unsupported version stages instead", "unsupported", constants.ExitOK},
		{"absent version neither writes nor stages", "malformed", constants.ExitAuthMissing},
		{"stale cached token stops without staging", "stale", constants.ExitAuthMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			capture := runningCodexLoginFixture(app.Now().Add(-2*time.Hour), app.Now().Add(-time.Minute), "saved", "fixture-saved-token")
			if err := testBackend(t, app).Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			before := runningCodexLoginFixture(app.Now().Add(-time.Hour), app.Now().Add(-time.Minute), stockBrowserFixtureOwner, "fixture-live-token")
			stageExpiry := app.Now().Add(time.Hour)
			staged := runningCodexLoginFixture(app.Now(), stageExpiry, "10000000-0000-4000-8000-000000000002", "fixture-replacement-token")
			_, oldAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, app.Now().Add(-time.Minute))
			_, newAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, stageExpiry)
			expected, _ := (codex.Codex{}).CapturedQuotaPrincipal(capture)
			replacement, ok := (codex.Codex{}).ManagedBrowserReplacement(before, staged, expected, app.Now())
			if !ok {
				t.Fatal("could not construct an eligible stock browser fixture")
			}
			home := app.codexSharedRunHome("main")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, target, string(before))
			holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			verdicts := make(chan error, 2)
			socket, _ := wsrpctest.ServeEach(t, func(peer *wsrpctest.Peer) {
				verdicts <- serveStockBrowserFixture(peer, tc.mode, oldAccess, newAccess, func() error {
					data, err := os.ReadFile(target)
					if err != nil {
						return err
					}
					if !bytes.Equal(data, replacement) {
						return errors.New("reload requested before the owner-preserving replacement was persisted")
					}
					locks, err := app.acquireLocks([]string{constants.ToolCodex})
					if err != nil {
						return fmt.Errorf("tool lock spans acknowledgement: %w", err)
					}
					releaseLocks(locks)
					return nil
				})
			})
			mode := constants.RunConnectionTerminalLocal
			route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(route, os.Getpid()))

			approvals := 0
			report, err := app.reloginManagedCodex(ctx, "main", func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				approvals++
				user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
				workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
				return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace},
					os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), staged, 0o600)
			})
			if exitOf(err) != tc.exit || approvals != 1 {
				t.Fatalf("relogin report = %+v, error = %v, approvals = %d", report, err, approvals)
			}
			for range 2 {
				select {
				case fixtureErr := <-verdicts:
					if fixtureErr != nil {
						t.Fatal(fixtureErr)
					}
				case <-ctx.Done():
					t.Fatal("fixture did not observe both stock exchanges")
				}
			}
			store, storeErr := app.preparedCodexStore("main")
			if storeErr != nil {
				t.Fatal(storeErr)
			}
			_, pendingErr := store.read(ctx)
			if tc.mode == "unsupported" {
				if report.Status != constants.ReloginStatusPrepared || pendingErr != nil || report.PreservationID != "" ||
					readFile(t, target) != string(before) {
					t.Fatalf("unsupported route did not retain the existing login and prepare staged approval: %+v, error = %v", report, pendingErr)
				}
				return
			}
			if tc.mode == "malformed" {
				if !preparedCodexUnavailable(pendingErr) || report.PreservationID != "" || readFile(t, target) != string(before) {
					t.Fatal("ambiguous server performed a write or staged an approval")
				}
				return
			}
			if !preparedCodexUnavailable(pendingErr) || report.PreservationID == "" || readFile(t, target) != string(replacement) {
				t.Fatalf("expected guarded replacement and no automatic retry: %+v, pending error = %v", report, pendingErr)
			}
			_, saved, loadErr := app.preservationStore(testBackend(t, app)).Load(ctx, report.PreservationID)
			if loadErr != nil || !bytes.Equal(saved, before) || !bytes.Equal(app.sharedCodexCapture(ctx, "main"), capture) {
				t.Fatalf("previous login and registered capture must be retained: %v", loadErr)
			}
			exit, stdout, stderr := captureBoth(t, func() int {
				return finishManagedCodexRelogin(commonOpts{Format: formatJSON}, report, err)
			})
			if exit != tc.exit || strings.Contains(stdout+stderr, oldAccess) || strings.Contains(stdout+stderr, newAccess) {
				t.Fatal("result exposed credential data or changed the exit status")
			}
			if tc.exit == constants.ExitOK {
				if report.Method != constants.ReloginMethodAppServerReauth || report.Status != constants.ReloginStatusApplied {
					t.Fatalf("confirmed adoption was not reported: %+v", report)
				}
			} else if !strings.Contains(stdout, `"reason": "managed_reauth_unconfirmed"`) ||
				!strings.Contains(stdout, `"preservation_id": "`+report.PreservationID+`"`) {
				t.Fatalf("missing unconfirmed status or preservation receipt: %s", stdout)
			}
		})
	}
}

func serveStockBrowserFixture(peer *wsrpctest.Peer, mode, oldAccess, newAccess string, checkCommit func() error) error {
	if err := peer.Upgrade(); err != nil {
		return err
	}
	read := func() (string, error) {
		frame, err := peer.ReadFrame()
		if err != nil || frame.Op != wsrpctest.OpText {
			return "", fmt.Errorf("expected a text request: %v", err)
		}
		return string(frame.Payload), nil
	}
	expect := func(request string) error {
		got, err := read()
		if err != nil || !strings.Contains(got, request) {
			return fmt.Errorf("expected stock request %s: %v", request, err)
		}
		return nil
	}
	send := func(reply string) error { return peer.Send(wsrpctest.Text(reply)) }
	init, err := read()
	if err != nil || !strings.Contains(init, `"method":"initialize"`) {
		return errors.New("expected initialization")
	}
	hot := strings.Contains(init, `"name":"codex-backend"`)
	version := "0.172.0"
	if mode == "unsupported" {
		version = "0.171.0"
	}
	hello := `{"id":1,"result":{"userAgent":"kagikae-terminal/` + version + ` (fixture)"}}`
	if hot && mode == "malformed" {
		hello = `{"id":1,"result":{}}`
	}
	if err := send(hello); err != nil {
		return err
	}
	first, err := peer.ReadFrame()
	if hot && (mode == "unsupported" || mode == "malformed") && (errors.Is(err, io.EOF) || err == nil && first.Op == wsrpctest.OpClose) {
		return nil
	}
	if err != nil || first.Op != wsrpctest.OpText || !strings.Contains(string(first.Payload), `"method":"initialized"`) {
		return errors.New("expected initialized before stock request")
	}
	firstRequest, err := read()
	if err != nil {
		return err
	}
	principal := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
	ownerReply := fmt.Sprintf(`{"activeSessionId":%q,"sessions":[{"sessionId":%q,"isActive":true,"userId":%q,"selectedWorkspaceAccountId":%q}]}`,
		stockBrowserFixtureOwner, stockBrowserFixtureOwner, officialQuotaFixtureUser, officialQuotaFixtureWorkspace)
	if strings.Contains(firstRequest, `"id":2,"method":"account/read","params":{"refreshToken":false}`) {
		if err := send(`{"id":2,"result":` + principal + `}`); err != nil {
			return err
		}
		if err := expect(`"id":3,"method":"accountSession/list"`); err != nil {
			return err
		}
		if err := send(`{"id":3,"result":` + ownerReply + `}`); err != nil {
			return err
		}
		if err := expect(`"id":4,"method":"account/read","params":{"refreshToken":true}`); err != nil {
			return err
		}
		if mode == "cached-rejected" {
			return send(`{"id":4,"result":{"account":null,"requiresOpenaiAuth":true,"workspaceRouting":null}}`)
		}
		if err := send(`{"id":4,"result":` + principal + `}`); err != nil {
			return err
		}
		if err := expect(`"id":5,"method":"accountSession/list"`); err != nil {
			return err
		}
		if err := send(`{"id":5,"result":` + ownerReply + `}`); err != nil {
			return err
		}
		return nil
	}
	if mode == "unsupported" || !strings.Contains(firstRequest, `"id":2,"method":"accountSession/list"`) {
		return errors.New("unexpected stock browser-apply request")
	}
	if err := send(`{"id":2,"result":` + ownerReply + `}`); err != nil {
		return err
	}
	if err := expect(`"id":3,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":false}`); err != nil {
		return err
	}
	if err := checkCommit(); err != nil {
		return err
	}
	authStatus := func(id int, token string) string {
		return fmt.Sprintf(`{"id":%d,"result":{"authMethod":"chatgpt","authToken":%q,"requiresOpenaiAuth":true}}`, id, token)
	}
	if mode == "already-loaded" {
		if err := send(authStatus(3, newAccess)); err != nil {
			return err
		}
	} else {
		if err := send(authStatus(3, oldAccess)); err != nil {
			return err
		}
		if err := expect(`"id":4,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":true}`); err != nil {
			return err
		}
		token := newAccess
		if mode == "stale" {
			token = oldAccess
		}
		if err := send(authStatus(4, token)); err != nil {
			return err
		}
	}
	if mode == "stale" {
		frame, err := peer.ReadFrame()
		if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
			return errors.New("stale cached token did not stop the exchange")
		}
		return nil
	}
	if err := expect(`"id":5,"method":"accountSession/list"`); err != nil {
		return err
	}
	return send(`{"id":5,"result":` + ownerReply + `}`)
}
