package cmd

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestCodexSharedLaunchJoinsStartingEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"), codexChatGPTAuth(residentSide, "fixture-token"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
	home, err := app.prepareCodexSharedRun(t.Context(), target.Account)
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
		got, _, client, err := app.connectCodexTUI(ctx, target, "codex", true, nil)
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
