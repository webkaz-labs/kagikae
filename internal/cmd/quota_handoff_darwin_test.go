package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestQuotaHandoffProcess(t *testing.T) {
	action := os.Getenv("KAE_TEST_QUOTA_HANDOFF_ACTION")
	if action == "" {
		return
	}
	home := os.Getenv("KAE_TEST_QUOTA_HANDOFF_HOME")
	app := testApp(t, nil)
	app.Env.Home = home
	app.Paths = paths.Resolve(app.Env.Getenv, home)
	app.ConfigPath = app.Paths.ConfigFile()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected provider call")
		return nil, nil
	})}
	if target, ok := strings.CutPrefix(action, "switch-"); ok {
		opts := commonOpts{Format: formatJSON, NoRestart: true}
		code, _ := captureStdout(t, func() int { return runSwitch(t.Context(), app, opts, constants.ToolCodex, target) })
		if target == "missing" {
			if code == 0 {
				t.Fatal("uncaptured target unexpectedly switched")
			}
		} else if code != 0 {
			t.Fatalf("switch exit %d", code)
		}
		return
	}
	app.quotaHandoff = readQuotaHandoff()
	var report quotaSnapshot
	var err error
	switch action {
	case "watch":
		c := newQuotaCollector(app)
		c.owners = new(sharedUsageOwners)
		var samples []quotaHistorySample
		report, samples, err = c.tickWithUsage(t.Context(), true, nil)
		if len(samples) != 0 {
			t.Fatal("passive reading produced a sample")
		}
	case "local":
		report, err = app.localQuotaSnapshot(t.Context(), new(sharedUsageOwners))
	case "fallback":
		_, captured, stateReport, err := app.quotaInventory(t.Context(), app.Now())
		if err != nil {
			t.Fatal(err)
		}
		loaded, _ := loadUsageCache(app.Paths.UsageCacheFile())
		rows := app.cachedAccountUsages(t.Context(), captured, stateReport, app.Now(), &loaded, &sharedUsageOwners{matchRecords: true})
		for _, name := range []string{"main", "side", "alt"} {
			if view, ok := rows[toolAccount{constants.ToolCodex, name}]; ok {
				fmt.Printf("row %s source=%s\n", name, view.Source)
			}
		}
		return
	default:
		t.Fatalf("unexpected synthetic action %q", action)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range report.Accounts {
		if row.Usage != nil {
			fmt.Printf("row %s source=%s\n", row.Account, row.Usage.Source)
		}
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
			_, st := seedVetoCodex(t, app, vetoMainID, vetoMainID)
			st.Active[constants.ToolCodex] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(sharedCodexHome(app), "auth.json"), codexChatGPTAuth(vetoMainID, "codex-main-token"))
			path := writeRollout(t, sharedCodexHome(app), vetoMainID)
			modified := app.Now().Add(-2 * time.Minute)
			if err := os.Chtimes(path, modified, modified); err != nil {
				t.Fatal(err)
			}
			launch := func(action string, payload []byte, output bool) ([]byte, []byte) {
				t.Helper()
				inputR, inputW, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer inputR.Close()
				defer inputW.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuotaHandoffProcess$")
				cmd.Env = append(os.Environ(), "KAE_TEST_QUOTA_HANDOFF_ACTION="+action, "KAE_TEST_QUOTA_HANDOFF_HOME="+app.Env.Home, quotaHandoffEnv+"=1", "GORACE=atexit_sleep_ms=0")
				cmd.ExtraFiles = []*os.File{inputR}
				var receipt []byte
				var pipeRead chan error
				var outputW *os.File
				if output {
					receiptR, receiptW, err := os.Pipe()
					if err != nil {
						t.Fatal(err)
					}
					defer receiptR.Close()
					outputW = receiptW
					cmd.ExtraFiles = append(cmd.ExtraFiles, receiptW)
					pipeRead = make(chan error, 1)
					go func() {
						var e error
						receipt, e = io.ReadAll(io.LimitReader(receiptR, quotaHandoffLimit+1))
						pipeRead <- e
					}()
				}
				inDone := make(chan error, 1)
				go func() { _, e := inputW.Write(payload); _ = inputW.Close(); inDone <- e }()
				var combined strings.Builder
				cmd.Stdout = &combined
				cmd.Stderr = &combined
				if err := cmd.Start(); err != nil {
					if outputW != nil {
						_ = outputW.Close()
					}
					t.Fatal(err)
				}
				if outputW != nil {
					_ = outputW.Close()
				}
				if err := cmd.Wait(); err != nil {
					t.Fatalf("%s: %v\n%s", action, err, combined.String())
				}
				if err := <-inDone; err != nil {
					t.Fatal(err)
				}
				if pipeRead != nil {
					if err := <-pipeRead; err != nil {
						t.Fatal(err)
					}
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
				_, continued := launch("switch-alt", receipt, true)
				if len(continued) < 64 {
					t.Fatal("second successful switch dropped the receipt")
				}
				receipt = continued
			}
			for _, action := range []string{"fallback", "local", "watch"} {
				raw, _ := launch(action, receipt, false)
				t.Logf("%s: %s", action, strings.TrimSpace(string(raw)))
				if !strings.Contains(string(raw), "row "+tc.wantOwner+" source=local") {
					t.Errorf("expected local owner %s from %s", tc.wantOwner, action)
				}
				if tc.wantOwner == "main" && (strings.Contains(string(raw), "row side source=") || strings.Contains(string(raw), "row alt source=")) {
					t.Errorf("wrong account had duplicate usage from %s", action)
				}
			}
		})
	}
}
