package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

func TestCodexTerminalVersionReason(t *testing.T) {
	for _, tc := range []struct {
		version string
		reason  string
	}{
		{"codex-cli 0.171.9\n", "codex_version_too_old"},
		{"codex-cli 0.172.0\n", ""},
		{"codex-cli 0.172.0-alpha.1\n", "codex_version_too_old"},
		{"codex-cli 0.172.0+build\n", ""},
		{"codex-cli unexpected 0.172.0\n", "codex_version_unknown"},
		{"different output\n", "codex_version_unknown"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var err error
			withRunWithEnv(t, func(_ context.Context, env []string, name string, args ...string) (string, string, int) {
				if name != "codex" || !slices.Equal(args, []string{"--version"}) || !slices.Equal(env, []string{"TASK_CONTEXT"}) {
					t.Fatalf("version probe with task context unset: %s %v, %v", name, args, env)
				}
				return tc.version, "", 0
			}, func() { err = codexTerminalVersionError(t.Context(), "codex", []string{"TASK_CONTEXT"}) })
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			requireCodexConnectionReason(t, err, constants.ExitUnsupported, tc.reason)
		})
	}
}

func TestCodexSharedConnectionReasons(t *testing.T) {
	home := t.TempDir()
	ref := filepath.Join(home, codexTUIReference)
	for _, tc := range []struct {
		mode   string
		reason string
	}{
		{"shared", "connection_mode_mismatch"},
		{"terminal-local", "launch_environment_mismatch"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			writeFile(t, ref, "/fixture/app.sock\nother-environment\n"+tc.mode)
			err := checkCodexTUIConnection(home, "/fixture/app.sock", "codex", true, nil)
			requireCodexConnectionReason(t, err, constants.ExitLockBusy, tc.reason)
		})
	}
}

func TestRunCodexSharedConfigLockBusyReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		lock string
	}{
		{"account", codexSharedRunLockName("side")},
		{"lifecycle", isolationLifecycleLockName(constants.ToolCodex)},
		{"previous server cleanup", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			if tc.lock != "" {
				held, err := lock.Acquire(app.Paths.LocksDir(), tc.lock)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(held.Release)
			} else {
				writeFile(t, filepath.Join(app.codexSharedRunHome("side"), codexTUIReference), "invalid reference")
			}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("child started despite a busy lock")
				return constants.ExitOK, nil
			})
			code, raw := captureStdout(t, func() int {
				return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON},
					runTarget{Tool: constants.ToolCodex, Account: "side"}, []string{"sh", "-c", "codex"})
			})
			mustExit(t, constants.ExitLockBusy, code, raw)
			var report errorReport
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.SchemaVersion != 1 ||
				report.ErrorCode != "lock_busy" || report.Reason != "lock_busy" {
				t.Fatalf("schema-version-1 lock_busy error and reason: %s (%v)", raw, err)
			}
		})
	}
}

func requireCodexConnectionReason(t *testing.T, err error, exit int, reason string) {
	t.Helper()
	var classified *cmdError
	if !errors.As(err, &classified) || classified.exit != exit {
		t.Fatalf("classified exit %d: %v", exit, err)
	}
	opts := commonOpts{Format: formatJSON, lockBusyReason: constants.RunReasonLockBusy}
	_, raw := captureStdout(t, func() int { return finish(opts, err) })
	var report errorReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.SchemaVersion != 1 || report.Reason != reason {
		t.Fatalf("schema-version-1 reason %q: %s (%v)", reason, raw, err)
	}
}
