package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestQuotaHandoffProcess(t *testing.T) {
	action := os.Getenv("KAE_TEST_QUOTA_HANDOFF_ACTION")
	if action == "" {
		return
	}
	if target, ok := strings.CutPrefix(action, "switch-"); ok {
		os.Exit(cmdUse(t.Context(), []string{"-s", "--json", "--no-restart", "codex", target}, testNewApp))
	}
	switch action {
	case "delegate-parent-check":
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestQuotaHandoffProcess$")
		cmd.Env = append(os.Environ(), "KAE_TEST_QUOTA_HANDOFF_ACTION=check-unrelated-parent")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("parent check: %v\n%s", err, output)
		}
	case "check-unrelated-parent":
		if conn := connectQuotaHandoff(os.Getenv(quotaHandoffEnv)); conn != nil {
			_ = conn.Close()
			t.Fatal("CLI accepted a socket owned by a process other than its parent")
		}
	case "watch":
		os.Exit(cmdQuota(t.Context(), []string{"watch", "--include-local-usage", "--json", "--refresh-stdin"}, testNewApp))
	case "local":
		os.Exit(cmdQuota(t.Context(), []string{"watch", "--local-only", "--json", "--refresh-stdin"}, testNewApp))
	case "fallback":
		os.Exit(cmdLs(t.Context(), []string{"account", "--cached-only", "--json"}, testNewApp))
	default:
		t.Fatalf("unexpected synthetic action %q", action)
	}
}

func listenQuotaHandoffTest(t *testing.T) *net.UnixListener {
	t.Helper()
	dir, err := os.MkdirTemp("/private/tmp", "kae-handoff-test.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func TestQuotaHandoffRejectsUnrelatedListener(t *testing.T) {
	listener := listenQuotaHandoffTest(t)
	home := t.TempDir()
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuotaHandoffProcess$")
	cmd.Env = []string{
		"HOME=" + home, "PATH=/usr/bin:/bin", "GORACE=atexit_sleep_ms=0",
		"KAE_TEST_QUOTA_HANDOFF_ACTION=delegate-parent-check", quotaHandoffEnv + "=" + listener.Addr().String(),
	}
	var output []byte
	helperDone := make(chan error, 1)
	go func() {
		var err error
		output, err = cmd.CombinedOutput()
		if err != nil {
			_ = listener.Close()
		}
		helperDone <- err
	}()
	conn, acceptErr := listener.AcceptUnix()
	if conn != nil {
		defer conn.Close()
	}
	if err := <-helperDone; err != nil {
		t.Fatalf("unrelated listener helper: %v\n%s", err, output)
	}
	if acceptErr != nil {
		t.Fatalf("unrelated listener helper exited without connecting: %v\n%s", acceptErr, output)
	}
}

func TestQuotaHandoffSurvivesSwitchAndProcessReplacement(t *testing.T) {
	cases := []struct {
		name                string
		change              func(*testing.T, string, time.Time)
		wantOwner           string
		lateListing, repeat bool
	}{
		{"unrelated append", func(t *testing.T, p string, modified time.Time) {
			writeFile(t, p, readFile(t, p)+`{"type":"response_item"}`+"\n")
			if err := os.Chtimes(p, modified.Add(time.Minute), modified.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}, "main", true, true},
		{"identical quota bytes at new position with same mtime", func(t *testing.T, p string, modified time.Time) {
			_, quota, _ := strings.Cut(readFile(t, p), "\n")
			writeFile(t, p, readFile(t, p)+quota)
			if err := os.Chtimes(p, modified, modified); err != nil {
				t.Fatal(err)
			}
		}, "side", false, false},
		{"same path bytes and mtime in replacement inode", func(t *testing.T, p string, modified time.Time) {
			alternative := p + ".replacement"
			writeFile(t, alternative, readFile(t, p))
			if err := os.Chtimes(alternative, modified, modified); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(alternative, p); err != nil {
				t.Fatal(err)
			}
		}, "side", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			captured, st := seedVetoCodex(t, app, vetoMainID, vetoMainID)
			now := time.Now().UTC()
			app.Now = func() time.Time { return now }
			for _, acc := range captured {
				acc.CapturedAt = now.Add(-time.Hour)
				if err := account.Save(app.Paths.AccountDir(acc.Tool, acc.Name), acc); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
			st.Active[constants.ToolCodex] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(sharedCodexHome(app), "auth.json"), codexChatGPTAuth(vetoMainID, "codex-main-token"))
			path := writeRollout(t, sharedCodexHome(app), vetoMainID)
			future := strconv.FormatInt(now.Add(5*time.Hour).Unix(), 10)
			weekly := strconv.FormatInt(now.Add(7*24*time.Hour).Unix(), 10)
			rollout := strings.ReplaceAll(readFile(t, path), "1800000000", future)
			writeFile(t, path, strings.ReplaceAll(rollout, "1800003600", weekly))
			modified := now.Add(-3 * time.Minute)
			if err := os.Chtimes(path, modified, modified); err != nil {
				t.Fatal(err)
			}
			launch := func(action string, payload []byte, output bool) ([]byte, []byte) {
				t.Helper()
				listener := listenQuotaHandoffTest(t)
				defer listener.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuotaHandoffProcess$")
				cmd.Env = []string{
					"HOME=" + app.Env.Home, "PATH=/usr/bin:/bin",
					"XDG_CONFIG_HOME=" + filepath.Dir(app.Paths.ConfigDir),
					"XDG_DATA_HOME=" + filepath.Dir(app.Paths.DataDir),
					"XDG_STATE_HOME=" + filepath.Dir(app.Paths.StateDir),
					"KAE_TEST_QUOTA_HANDOFF_ACTION=" + action, quotaHandoffEnv + "=" + listener.Addr().String(), "GORACE=atexit_sleep_ms=0",
				}
				cmd.Stdin = strings.NewReader("")
				var combined strings.Builder
				cmd.Stdout = &combined
				cmd.Stderr = &combined
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if cmd.ProcessState == nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
					}
				}()
				if err := listener.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				conn, err := listener.AcceptUnix()
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if pid, err := quotaHandoffPeerPID(conn); err != nil || pid != cmd.Process.Pid {
					t.Fatalf("%s: unexpected kernel socket peer: %v", action, err)
				}
				if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Write(payload); err != nil {
					t.Fatal(err)
				}
				if err := conn.CloseWrite(); err != nil {
					t.Fatal(err)
				}
				var receipt []byte
				if output {
					receipt, err = io.ReadAll(io.LimitReader(conn, quotaHandoffLimit+1))
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := cmd.Wait(); (err != nil) != (action == "switch-missing") {
					t.Fatalf("%s: %v\n%s", action, err, combined.String())
				}
				return []byte(combined.String()), receipt
			}
			raw, receipt := launch("switch-side", nil, true)
			if len(receipt) < 64 || len(receipt) > quotaHandoffLimit || strings.Contains(string(raw), string(receipt)) {
				t.Fatal("handoff missing, too large, or exposed on stdout")
			}
			for _, excluded := range []string{vetoMainID, "codex-main-token", path, "token_count"} {
				if strings.Contains(string(receipt), excluded) {
					t.Fatal("handoff exposed data outside its metadata contract")
				}
			}
			tc.change(t, path, modified)
			if tc.lateListing {
				// Recreate an ordinary legacy writer for the same version under side.
				current, err := state.Load(app.Paths.StateFile())
				if err != nil {
					t.Fatal(err)
				}
				captured, err := account.List(app.Paths.AccountsDir())
				if err != nil {
					t.Fatal(err)
				}
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				app.localAccountUsages(t.Context(), captured, current, app.Now(), &cache, nil)
				saveUsageCache(app.Paths.UsageCacheFile(), cache)
				tc.change(t, path, modified.Add(time.Minute))
				// The legacy replay now refers to the intervening version.
				checkHandoffCommand(t, launch, "fallback", receipt, "main")
			}
			if tc.repeat {
				accs, err := account.List(app.Paths.AccountsDir())
				if err != nil || len(accs) != 2 {
					t.Fatal("expected 2 synthetic captured accounts")
				}
				acc := accs[0]
				acc.Name = "alt"
				ref := account.SecretRef(constants.ToolCodex, "alt", "auth")
				acc.Artifacts = map[string]account.Artifact{"auth": {Kind: "file", SecretRef: ref, Present: true}}
				be, err := app.secretBackend()
				if err != nil {
					t.Fatal(err)
				}
				if err := be.Set(t.Context(), ref, []byte(codexChatGPTAuth(vetoMainID, "codex-alt-token"))); err != nil {
					t.Fatal(err)
				}
				if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, "alt"), acc); err != nil {
					t.Fatal(err)
				}
				_, failed := launch("switch-missing", receipt, true)
				if len(failed) != 0 {
					t.Fatal("unsuccessful switch wrote a private receipt")
				}
				_, reapplied := launch("switch-side", receipt, true)
				if len(reapplied) < 64 {
					t.Fatal("reapplying the selected account lost the receipt")
				}
				_, continued := launch("switch-alt", reapplied, true)
				if len(continued) < 64 {
					t.Fatal("second successful switch dropped the receipt")
				}
				receipt = continued
			}
			for _, action := range []string{"fallback", "local", "watch"} {
				checkHandoffCommand(t, launch, action, receipt, tc.wantOwner)
			}
		})
	}
}

func checkHandoffCommand(t *testing.T, launch func(string, []byte, bool) ([]byte, []byte), action string, receipt []byte, owner string) {
	t.Helper()
	raw, _ := launch(action, receipt, false)
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	reports := 0
	for dec.More() {
		var report quotaSnapshot
		if err := dec.Decode(&report); err != nil {
			t.Fatalf("%s report: %v; %s", action, err, raw)
		}
		reports++
		localOwner := ""
		for _, row := range report.Accounts {
			if row.Usage != nil && row.Usage.Source == constants.UsageSourceLocal {
				localOwner = row.Account
			}
			if len(row.Forecasts) > 0 {
				t.Errorf("%s: handoff supplied a forecast", action)
			}
			if owner == "main" && row.Account != "main" && row.Usage != nil {
				t.Errorf("%s %s: duplicate usage on %s", action, report.Phase, row.Account)
			}
		}
		if localOwner != owner {
			t.Errorf("%s %s: local owner %q, want %q", action, report.Phase, localOwner, owner)
		}
	}
	if reports == 0 {
		t.Fatalf("%s emitted no reports", action)
	}
}
