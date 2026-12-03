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

const codexTUIGuardFixturePeer = "KAE_TEST_CODEX_TUI_GUARD_PEER"

func TestCodexTUIGuardRetiresOnlyItsReapedEngineReference(t *testing.T) {
	for _, fixture := range []string{"original", "replacement", "rewritten", "malformed", "home replaced"} {
		t.Run(fixture, func(t *testing.T) {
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
			deadline := time.Now().Add(10 * time.Second)
			if err := listener.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}

			socket := filepath.Join(dir, "app.sock")
			reference := filepath.Join(home, CodexTUIReferenceFile)
			value := socket + "\n" + strings.Repeat("ab", 32) + "\nterminal-local"
			if fixture == "malformed" {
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
			done, err := StartCodexTUIGuard(t.Context(), env, []*lock.Lock{lease}, homeFile, ref, binary, socket, cwd, "fixture-setup", "fixture-clients")
			if err != nil {
				t.Fatal(err)
			}
			lease.Close()
			conn, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if fixture == "rewritten" {
				value = socket + "\n" + strings.Repeat("cd", 32) + "\nterminal-local"
				if err := os.WriteFile(reference, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if fixture == "replacement" {
				replacement := filepath.Join(home, "replacement")
				if err := os.WriteFile(replacement, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(replacement, reference); err != nil {
					t.Fatal(err)
				}
			}
			if fixture == "home replaced" {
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

			state, err := io.ReadAll(conn)
			if err != nil || string(state) != "writer protected" {
				t.Fatalf("engine's final observation = %q, %v", state, err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Until(deadline)):
				t.Fatal("guard did not finish shutdown")
			}
			if !errors.Is(statCodexTUIGuardFixture(dir), fs.ErrNotExist) {
				t.Fatal("socket directory still exists after shutdown")
			}
			if got, err := os.ReadFile(reference); fixture == "original" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("reaped engine's reference remains: %v", err)
				}
			} else if err != nil || string(got) != value {
				t.Fatalf("guard did not preserve %s record: %q, %v", fixture, got, err)
			}
		})
	}
}

func runCodexTUIGuardFixture(args []string) int {
	if len(args) != 3 || args[1] != "--listen" {
		return 1
	}
	path, found := strings.CutPrefix(args[2], "unix://")
	if !found {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	server, err := net.Listen("unix", path)
	if err != nil {
		return 1
	}
	defer server.Close()
	conn, err := net.Dial("unix", os.Getenv(codexTUIGuardFixturePeer))
	if err != nil {
		return 1
	}
	defer conn.Close()
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		return 1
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
