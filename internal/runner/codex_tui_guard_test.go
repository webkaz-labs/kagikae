//go:build darwin || linux

package runner

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	codexTUIGuardFixturePeer = "KAE_TEST_CODEX_TUI_GUARD_PEER"
	codexTUITestStopGrace    = "KAE_TEST_CODEX_TUI_STOP_GRACE"
)

const codexTUIFixtureBackfill = "state db backfill is running at /private/fixture-state; waiting up to 30s before retrying startup initialization"

func TestCodexTUIGuardRetiresOnlyItsReapedEngineReference(t *testing.T) {
	for _, fixture := range []struct {
		name, reference string
		runtimeGone     bool
		observeExit     bool
		slowStop        bool
		neverStops      bool
	}{
		{name: "renewal in flight", reference: "original", slowStop: true},
		{name: "outlives the stop grace", reference: "original", slowStop: true, neverStops: true},
		{name: "original", reference: "original", observeExit: true},
		{name: "replacement", reference: "replacement"},
		{name: "rewritten", reference: "rewritten"},
		{name: "malformed", reference: "malformed"},
		{name: "home replaced", reference: "home replaced"},
		{name: "runtime gone", reference: "original", runtimeGone: true},
		{name: "replacement and runtime gone", reference: "replacement", runtimeGone: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()
			home := filepath.Join(t.TempDir(), "home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			peerDir, err := os.MkdirTemp("/tmp", "kae-tui-test-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(peerDir) })
			control := filepath.Join(peerDir, "control.sock")
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: control, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			deadline := time.Now().Add(20 * time.Second)
			if err := listener.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}

			socket := filepath.Join(dir, "app.sock")
			reference := filepath.Join(home, CodexTUIReferenceFile)
			value := socket + "\n" + strings.Repeat("ab", 32) + "\nterminal-local"
			if fixture.reference == "malformed" {
				value = socket + "\n"
			}
			if err := os.WriteFile(reference, []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
			ref, err := os.Open(reference)
			if err != nil {
				t.Fatal(err)
			}
			defer ref.Close()
			homeFile, err := os.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			defer homeFile.Close()
			lease, err := lock.Acquire(cwd, "fixture-writer")
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			client, err := lock.AcquireShared(cwd, "fixture-clients")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Release()

			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			env := []string{"HOME=" + home, "CODEX_HOME=" + home, codexTUIGuardFixturePeer + "=" + control, "KAE_TEST_CODEX_TUI_LOCK_DIR=" + cwd}
			if fixture.runtimeGone {
				env = append(env, "KAE_TEST_CODEX_TUI_REMOVE_RUNTIME=1")
			}
			if fixture.slowStop {
				env = append(env, "KAE_TEST_CODEX_TUI_SLOW_STOP=1")
			}
			if fixture.neverStops {
				env = append(env, codexTUITestStopGrace+"=300ms")
			}
			guard, err := StartCodexTUIGuard(t.Context(), env, []*lock.Lock{lease}, homeFile, ref, binary, socket, cwd, "fixture-setup", "fixture-clients", "-c", codexTUIFixtureSetting)
			if err != nil {
				t.Fatal(err)
			}
			defer guard.FinishStartup()
			lease.Close()
			conn, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if !fixture.observeExit {
				guard.FinishStartup()
				select {
				case event, open := <-guard.Startup:
					if open {
						t.Fatalf("startup observation remained active: %+v", event)
					}
				case <-time.After(time.Until(deadline)):
					t.Fatal("startup observation waited for the live guard to exit")
				}
			}
			if fixture.reference == "rewritten" {
				value = socket + "\n" + strings.Repeat("cd", 32) + "\nterminal-local"
				if err := os.WriteFile(reference, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if fixture.reference == "replacement" {
				replacement := filepath.Join(home, "replacement")
				if err := os.WriteFile(replacement, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(replacement, reference); err != nil {
					t.Fatal(err)
				}
			}
			if fixture.reference == "home replaced" {
				original := filepath.Join(cwd, "original-home")
				if err := os.Rename(home, original); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(home, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(reference, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if _, err := os.Lstat(filepath.Join(original, CodexTUIReferenceFile)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("guard did not clear reference through held home: %v", err)
					}
				})
			}
			client.Release()
			if fixture.slowStop {
				var stopping [1]byte
				if _, err := io.ReadFull(conn, stopping[:]); err != nil {
					t.Fatalf("engine did not report SIGTERM: %v", err)
				}
				if !fixture.neverStops {
					time.Sleep(300 * time.Millisecond)
					if !lock.ExistingBusy(cwd, "fixture-setup") {
						t.Fatal("a launch could start while the engine was stopping")
					}
					if _, err := conn.Write([]byte{1}); err != nil {
						t.Fatal(err)
					}
				}
			}

			wantState := "writer protected"
			if fixture.neverStops {
				wantState = ""
			}
			state, err := io.ReadAll(conn)
			if err != nil || string(state) != wantState {
				t.Fatalf("engine's final observation = %q, %v", state, err)
			}
			if fixture.observeExit {
				select {
				case event := <-guard.Startup:
					if event != (CodexTUIStartupEvent{Kind: CodexTUIStartupEngineExited}) {
						t.Fatalf("expected only exit status after listener publication, got %+v", event)
					}
				case <-time.After(time.Until(deadline)):
					t.Fatal("guard did not report exit status after listener publication")
				}
			}
			select {
			case err := <-guard.Done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Until(deadline)):
				t.Fatal("guard did not finish shutdown")
			}
			if !errors.Is(statCodexTUIGuardFixture(dir), fs.ErrNotExist) {
				t.Fatal("socket directory still exists after shutdown")
			}
			if got, err := os.ReadFile(reference); fixture.reference == "original" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("reaped engine's reference remains: %v", err)
				}
			} else if err != nil || string(got) != value {
				t.Fatalf("guard did not preserve %s record: %q, %v", fixture.reference, got, err)
			}
		})
	}
}

// A server handles SIGTERM only just after its listener appears, so the guard
// leaves it one more tick.
func TestCodexTUIListenerHandlesSignalsAfterItWasSeen(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "kae-tui-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "app.sock")
	var listener codexTUIListener
	for range 2 {
		if listener.handlesSignals(socket) {
			t.Fatal("a server without a listener was ready to stop")
		}
	}
	server, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if listener.handlesSignals(socket) {
		t.Fatal("the server was ready to stop as soon as its listener appeared")
	}
	if !listener.handlesSignals(socket) {
		t.Fatal("the server was not ready to stop after its listener was seen")
	}
}

func TestCodexTUIGuardReportsStartupFailures(t *testing.T) {
	for _, fixture := range []struct {
		name       string
		exit       CodexTUIStartupEvent
		indexing   bool
		failBefore bool
	}{
		{name: "backfill timeout", indexing: true, exit: CodexTUIStartupEvent{Kind: CodexTUIStartupEngineExited, ExitCode: 23, Diagnostic: CodexTUIStartupDiagnosticBackfillTimeout}},
		{name: "clean early exit", exit: CodexTUIStartupEvent{Kind: CodexTUIStartupEngineExited}},
		{name: "signal", exit: CodexTUIStartupEvent{Kind: CodexTUIStartupEngineExited, ExitCode: -1, Signal: syscall.SIGKILL}},
		{name: "guard refused to start engine", failBefore: true, exit: CodexTUIStartupEvent{Kind: CodexTUIStartupGuardFailed}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			socket := filepath.Join(dir, "app.sock")
			reference := filepath.Join(home, CodexTUIReferenceFile)
			if err := os.WriteFile(reference, []byte(socket+"\n"+strings.Repeat("ab", 32)+"\nterminal-local"), 0o600); err != nil {
				t.Fatal(err)
			}
			ref, err := os.Open(reference)
			if err != nil {
				t.Fatal(err)
			}
			defer ref.Close()
			homeFile, err := os.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			defer homeFile.Close()
			lease, err := lock.Acquire(cwd, "fixture-writer")
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			codexHome := home
			if fixture.failBefore {
				codexHome = filepath.Join(home, "missing")
			}
			env := []string{"HOME=" + home, "CODEX_HOME=" + codexHome, codexTUIGuardFixturePeer + "=" + fixture.name}
			guard, err := StartCodexTUIGuard(t.Context(), env, []*lock.Lock{lease}, homeFile, ref, binary, socket, cwd, "fixture-setup", "fixture-clients", "-c", codexTUIFixtureSetting)
			if err != nil {
				t.Fatal(err)
			}
			defer guard.FinishStartup()
			lease.Close()

			deadline := time.After(10 * time.Second)
			want := []CodexTUIStartupEvent{fixture.exit}
			if fixture.indexing {
				want = append([]CodexTUIStartupEvent{{Kind: CodexTUIStartupIndexing}}, want...)
			}
			for _, expected := range want {
				select {
				case event, open := <-guard.Startup:
					if !open || event != expected {
						t.Fatalf("startup event = %+v (open: %v), want %+v", event, open, expected)
					}
				case <-deadline:
					t.Fatal("startup event did not arrive")
				}
			}
			select {
			case event, open := <-guard.Startup:
				if open {
					t.Fatalf("unexpected startup event: %+v", event)
				}
			case <-deadline:
				t.Fatal("startup events did not close")
			}
			select {
			case <-guard.Done:
			case <-deadline:
				t.Fatal("guard did not finish cleanup")
			}
			if lock.ExistingBusy(cwd, "fixture-writer") || !errors.Is(statCodexTUIGuardFixture(dir), fs.ErrNotExist) ||
				!errors.Is(statCodexTUIGuardFixture(reference), fs.ErrNotExist) {
				t.Fatal("guard did not release the lease and retire its startup artifacts")
			}
		})
	}
}

// codexTUIFixtureSetting is a setting that the guard passes on to its server.
const codexTUIFixtureSetting = `sqlite_home = "/a b"`

func runCodexTUIGuardFixture(args []string) int {
	if len(args) != 5 || args[1] != "--listen" || args[3] != "-c" || args[4] != codexTUIFixtureSetting {
		return 1
	}
	path, found := strings.CutPrefix(args[2], "unix://")
	if !found {
		return 1
	}
	peer := os.Getenv(codexTUIGuardFixturePeer)
	switch peer {
	case "backfill timeout":
		_, _ = io.WriteString(os.Stderr, "warning encrypted fixture token\n")
		_, _ = io.WriteString(os.Stderr, codexTUIFixtureBackfill[:40])
		_, _ = io.WriteString(os.Stderr, codexTUIFixtureBackfill[40:]+"\n"+codexTUIFixtureBackfill+"\n")
		_, _ = io.WriteString(os.Stderr, "Error: failed to initialize sqlite state runtime under /private/fixture-state: timed out waiting for state db backfill at /private/fixture-state after 30s (status: running)")
		return 23
	case "clean early exit":
		_, _ = io.WriteString(os.Stderr, strings.Repeat("x", 8000)+"\nwarning mentions state db backfill\n")
		return 0
	case "signal":
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	server, err := net.Listen("unix", path)
	if err != nil {
		return 1
	}
	defer server.Close()
	conn, err := net.Dial("unix", peer)
	if err != nil {
		return 1
	}
	defer conn.Close()
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Second):
		return 1
	}
	if os.Getenv("KAE_TEST_CODEX_TUI_SLOW_STOP") == "1" {
		var release [1]byte
		if _, err := conn.Write([]byte{1}); err != nil {
			return 1
		}
		if _, err := io.ReadFull(conn, release[:]); err != nil {
			return 1
		}
	}
	if _, err := io.WriteString(os.Stderr, codexTUIFixtureBackfill+"\n"); err != nil {
		return 1
	}
	if os.Getenv("KAE_TEST_CODEX_TUI_REMOVE_RUNTIME") == "1" {
		if err := os.RemoveAll(filepath.Dir(path)); err != nil {
			return 1
		}
	}
	if statCodexTUIGuardFixture(CodexTUIReferenceFile) != nil ||
		!lock.ExistingBusy(os.Getenv("KAE_TEST_CODEX_TUI_LOCK_DIR"), "fixture-writer") {
		return 1
	}
	if _, err := io.WriteString(conn, "writer protected"); err != nil {
		return 1
	}
	return 0
}

func statCodexTUIGuardFixture(path string) error {
	_, err := os.Lstat(path)
	return err
}
