package cmd

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestCodexStartupCanRenewAnExpiredCaptureBeforeStartingTheServer(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "approved"
		if cancel {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			const selectedCodex = "/fixture/custom/codex"
			ctx := t.Context()
			const user, workspace = officialQuotaFixtureUser, officialQuotaFixtureWorkspace
			expired, _ := quotaLiveLogin(user, user, workspace, app.Now().Add(-time.Hour))
			source := filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile)
			writeFile(t, source, string(expired))
			mustExit(t, constants.ExitOK, runCapture(ctx, app, commonOpts{Format: formatText}, constants.ToolCodex, "main"), "")
			app.Env.LookPath = func(binary string) (string, error) {
				if binary != selectedCodex {
					t.Fatalf("browser login looked up the wrong Codex executable: %q", binary)
				}
				return binary, nil
			}
			held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Release()
			renewed, _ := quotaLiveLogin(user, user, workspace, app.Now().Add(time.Hour))
			next := strings.TrimSuffix(string(renewed), "}}") + `,"refresh_token":"fixture-renewed"}}`
			seen := false
			home, err := app.prepareCodexSharedRun(ctx, "main", codexTUILaunch{
				binary: selectedCodex,
				browserLogin: func(_ context.Context, binary, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
					if binary != selectedCodex {
						t.Fatalf("wrong executable for staged auth: %q", binary)
					}
					seen = true
					if lease, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main")); err == nil {
						lease.Release()
						t.Fatal("the account lease was not held during sign-in")
					}
					if cancel {
						return codex.OfficialQuotaPrincipal{}, context.Canceled
					}
					writeFile(t, filepath.Join(temp, "codex", codexSharedAuthFile), next)
					principal, _ := (codex.Codex{}).CapturedQuotaPrincipal(renewed)
					return principal, nil
				},
			}, nil)
			if !seen || readFile(t, source) != string(expired) {
				t.Fatal("expected a scoped relogin with the global credential unchanged")
			}
			if cancel {
				if err == nil || home != "" {
					t.Fatalf("cancelled browser flow continued launch: %q, %v", home, err)
				}
				if _, err := os.Stat(filepath.Join(app.codexSharedRunHome("main"), codexSharedAuthFile)); !os.IsNotExist(err) {
					t.Fatalf("cancelled browser flow wrote a credential: %v", err)
				}
			} else if err != nil || readFile(t, filepath.Join(home, codexSharedAuthFile)) != next {
				t.Fatalf("preflight did not apply the verified login: %v", err)
			}
		})
	}
}

func TestCodexSharedLaunchRespectsDataRootLeaseAcrossRuntimes(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	home := app.codexSharedRunHome(target.Account)
	_, reference := seedMissingCodexRuntime(t, home)
	other := *app
	other.Paths.RuntimeDir = t.TempDir()
	fence, err := other.lockCodexStoreFence(t.Context(), target.Account)
	if err != nil {
		t.Fatal(err)
	}
	defer fence.lease.Release()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("direct launch reached its child while the data-root lease was held")
		return constants.ExitOK, nil
	})
	code, _ := captureStdout(t, func() int {
		return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON}, target, []string{"sh", "-c", "codex"})
	})
	if code != constants.ExitLockBusy {
		t.Fatalf("direct launch exit = %d, want lock busy", code)
	}
	_, _, client, err := app.connectCodexTUI(t.Context(), target, codexTUILaunch{binary: "codex", terminal: true})
	if client != nil {
		client.Release()
	}
	if exitOf(err) != constants.ExitLockBusy || readFile(t, filepath.Join(home, codexTUIReference)) != reference {
		t.Fatalf("terminal launch did not leave the fenced reference intact: %v", err)
	}
}

func TestCodexSharedLaunchJoinsStartingEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"), codexChatGPTAuth(residentSide, "fixture-token"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
	home, err := app.prepareCodexSharedRun(t.Context(), target.Account, codexTUILaunch{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName(target.Account))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()

	dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "app.sock")
	writeFile(t, filepath.Join(dir, runner.CodexTUIProcessFile), strconv.Itoa(os.Getpid()))
	writeFile(t, filepath.Join(home, codexTUIReference), socket+"\n"+codexTUIHash(codexTUITerminalManifest(socket, "codex", nil))+"\nterminal-local")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type result struct {
		socket string
		err    error
	}
	completed := make(chan result, 1)
	go func() {
		got, _, client, err := app.connectCodexTUI(ctx, target, codexTUILaunch{
			binary: "codex", terminal: true,
			browserLogin: func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				t.Error("joining an existing server must not start browser sign-in")
				return codex.OfficialQuotaPrincipal{}, context.Canceled
			},
		})
		client.Release()
		completed <- result{got, err}
	}()
	lockDir := app.Paths.LocksDir()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for !lock.ExistingBusy(lockDir, "codex-tui-clients-"+target.Account) ||
		lock.ExistingBusy(lockDir, "codex-tui-setup-"+target.Account) {
		select {
		case got := <-completed:
			t.Fatalf("join returned before the listener was published: %+v", got)
		case <-ctx.Done():
			t.Fatal("join did not release the setup lock while waiting for the listener")
		case <-ticker.C:
		}
	}

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	select {
	case got := <-completed:
		if got.err != nil || got.socket != socket {
			t.Fatalf("join did not reuse the starting engine: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("join did not observe the published listener")
	}
}
