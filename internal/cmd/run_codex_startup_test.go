package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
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
			var notes []message
			home, err := prepareCodexSharedRunFixture(t, app, "main", codexTUILaunch{
				binary:      selectedCodex,
				startupNote: func(note message) { notes = append(notes, note) },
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
			})
			if !seen || readFile(t, source) != string(expired) {
				t.Fatal("expected a scoped relogin with the global credential unchanged")
			}
			if cancel {
				if err == nil || home != "" || len(notes) != 0 {
					t.Fatalf("cancelled browser flow continued launch: %q, %v", home, err)
				}
				if _, err := os.Stat(filepath.Join(app.codexSharedRunHome("main"), codexSharedAuthFile)); !os.IsNotExist(err) {
					t.Fatalf("cancelled browser flow wrote a credential: %v", err)
				}
			} else if err != nil || readFile(t, filepath.Join(home, codexSharedAuthFile)) != next {
				t.Fatalf("preflight did not apply the verified login: %v", err)
			} else if len(notes) != 1 || notes[0].Error() != "Login complete. Starting Codex." {
				t.Fatalf("post-login wait was not announced: %v", notes)
			}
		})
	}
}

func TestCodexStartupReportAfterPublishedEngineDisappears(t *testing.T) {
	for _, tc := range []struct {
		name, reason, diagnostic string
		event                    runner.CodexTUIStartupEvent
	}{
		{"clean premature exit", constants.RunReasonCodexStartupExited, "", runner.CodexTUIStartupEvent{
			Kind: runner.CodexTUIStartupEngineExited, ExitCode: 0,
		}},
		{"signal", constants.RunReasonCodexStartupExited, "", runner.CodexTUIStartupEvent{
			Kind: runner.CodexTUIStartupEngineExited, Signal: syscall.SIGKILL,
		}},
		{"index timeout", constants.RunReasonCodexStartupTimeout, constants.CodexStartupDiagnosticBackfillTimeout, runner.CodexTUIStartupEvent{
			Kind: runner.CodexTUIStartupEngineExited, ExitCode: 11, Diagnostic: runner.CodexTUIStartupDiagnosticBackfillTimeout,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := make(chan runner.CodexTUIStartupEvent, 2)
			ch <- runner.CodexTUIStartupEvent{Kind: runner.CodexTUIStartupIndexing}
			ch <- tc.event
			close(ch)
			captures := []string{}
			progress := newCodexStartupProgress(func(note message) { captures = append(captures, note.Error()) })
			progress.tick(progress.started.Add(62 * time.Second))
			socket := retiredCodexTUITestSocket(t)
			err := waitCodexTUIReady(t.Context(), socket, ch, progress)
			code, output := captureStdout(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
			var report errorReport
			if code != constants.ExitUnsupported || json.Unmarshal([]byte(output), &report) != nil ||
				report.Reason != tc.reason || report.CodexStartup == nil {
				t.Fatalf("startup exit = %d, %s", code, output)
			}
			failure := *report.CodexStartup
			if failure.Stage != constants.CodexStartupReady || failure.Diagnostic != tc.diagnostic ||
				failure.Signal != int(tc.event.Signal) ||
				(tc.event.Signal == 0 && (failure.ExitCode == nil || *failure.ExitCode != tc.event.ExitCode)) ||
				(tc.event.Signal != 0 && failure.ExitCode != nil) {
				t.Fatalf("wrong startup details: %s", output)
			}
			if len(captures) != 3 || !strings.Contains(captures[1], "62 seconds elapsed") ||
				captures[2] != "Codex is indexing conversation history." {
				t.Fatalf("wrong progress: %v", captures)
			}
		})
	}
}

func TestCodexStartupCancellationAndTimeoutStayDistinct(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	timedOut, done := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer done()
	for _, tc := range []struct {
		ctx    context.Context
		reason string
		exit   int
	}{
		{canceled, constants.RunReasonCodexStartupCanceled, constants.ExitCancelled},
		{timedOut, constants.RunReasonCodexStartupTimeout, constants.ExitUnsupported},
	} {
		err := waitCodexTUIReady(tc.ctx, retiredCodexTUITestSocket(t), make(chan runner.CodexTUIStartupEvent), newCodexStartupProgress(nil))
		var detail *cmdError
		if !errors.As(err, &detail) || detail.exit != tc.exit || detail.reason != tc.reason ||
			detail.codexStartup == nil || detail.codexStartup.Stage != constants.CodexStartupReady {
			t.Fatalf("wrong outcome for %v: %v", tc.ctx.Err(), err)
		}
	}
}

func retiredCodexTUITestSocket(t *testing.T) string {
	t.Helper()
	return filepath.Join("/tmp", "kae-codex-tui-"+filepath.Base(filepath.Dir(t.TempDir())), "app.sock")
}

func TestCodexStartupDoesNotLaunchAfterAttachReceivesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stop := func() error {
		cancel(errf(128+int(syscall.SIGTERM), "relogin cancelled"))
		return ctx.Err()
	}
	err := codexStartupBeforeClient(ctx, stop)
	var detail *cmdError
	if !errors.As(err, &detail) || detail.exit != 128+int(syscall.SIGTERM) ||
		detail.reason != constants.RunReasonCodexStartupCanceled ||
		detail.codexStartup == nil || detail.codexStartup.Stage != constants.CodexStartupAttach {
		t.Fatalf("cancellation at client launch was lost: %v", err)
	}
	if !errors.Is(codexLaunchFenceError(ctx), context.Canceled) {
		t.Fatal("a canceled startup was reported as a changed store")
	}
}

func TestCodexStartupAttachErrorRetainsPhase(t *testing.T) {
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{context.DeadlineExceeded, constants.RunReasonCodexStartupTimeout},
		{os.ErrDeadlineExceeded, constants.RunReasonCodexStartupTimeout},
		{errf(constants.ExitUnsupported, "could not start the terminal-local Codex connection"), constants.RunReasonCodexStartupFailed},
	} {
		err := codexStartupAttachError(t.Context(), tc.err)
		var detail *cmdError
		if !errors.As(err, &detail) || detail.reason != tc.reason ||
			detail.codexStartup == nil || detail.codexStartup.Stage != constants.CodexStartupAttach {
			t.Fatalf("wrong attach error for %v: %v", tc.err, err)
		}
	}
}

func TestCodexSharedLaunchRespectsDataRootLeaseAcrossRuntimes(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile), codexChatGPTAuth(residentSide, "fixture-token"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
	home, err := prepareCodexSharedRunFixture(t, app, target.Account, codexTUILaunch{})
	if err != nil {
		t.Fatal(err)
	}
	other := *app
	other.Paths.RuntimeDir = t.TempDir()
	other.Paths.DataDir = filepath.Join(t.TempDir(), "data-alias")
	if err := os.Symlink(app.Paths.DataDir, other.Paths.DataDir); err != nil {
		t.Fatal(err)
	}
	fence, err := other.lockCodexStoreFence(t.Context(), target.Account)
	if err != nil {
		t.Fatal(err)
	}
	defer fence.lease.Release()
	defer fence.close()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("direct launch reached its child while another runtime held the lease")
		return constants.ExitOK, nil
	})
	code, _ := captureStdout(t, func() int {
		return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON}, target, []string{"sh", "-c", "codex"})
	})
	if code != constants.ExitLockBusy {
		t.Fatalf("direct launch exit = %d, want lock busy", code)
	}
	binary := filepath.Join(t.TempDir(), "missing-codex")
	_, _, client, err := app.connectCodexTUI(t.Context(), target, codexTUILaunch{binary: binary, terminal: true})
	client.Release()
	if exitOf(err) != constants.ExitLockBusy {
		t.Fatalf("terminal launch error = %v, want lock busy", err)
	}
	if _, err := os.Lstat(filepath.Join(home, codexTUIReference)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lease contention left a server reference: %v", err)
	}
}

func TestCodexStartupRecoversMissingRuntime(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, platform := range []string{"darwin", "linux"} {
		for _, mode := range []string{constants.RunConnectionShared, constants.RunConnectionTerminalLocal} {
			for _, route := range []string{constants.RunConnectionDirect, constants.RunConnectionShared, constants.RunConnectionTerminalLocal} {
				t.Run(platform+"/"+mode+"/"+route, func(t *testing.T) {
					testCodexStartupRecovery(t, platform, mode, route)
				})
			}
		}
	}
}

func testCodexStartupRecovery(t *testing.T, platform, mode, route string) {
	t.Helper()
	app := testApp(t, nil)
	app.Env.GOOS = platform
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile), codexChatGPTAuth(residentSide, "fixture-token"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
	home, err := prepareCodexSharedRunFixture(t, app, target.Account, codexTUILaunch{})
	if err != nil {
		t.Fatal(err)
	}
	socket, reference := seedMissingCodexRuntime(t, home)
	ref := filepath.Join(home, codexTUIReference)
	writeFile(t, ref, strings.TrimSuffix(reference, constants.RunConnectionTerminalLocal)+mode)
	probed := false
	app.codexSocketUnusedForTest = func(_ context.Context, gotSocket, gotHome string) bool {
		if gotSocket != socket || gotHome != home {
			t.Fatalf("probe scope = %q, %q, want %q, %q", gotSocket, gotHome, socket, home)
		}
		probed = true
		return true
	}
	if route == constants.RunConnectionDirect {
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			return constants.ExitOK, nil
		})
		code, _ := captureStdout(t, func() int {
			return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON}, target, []string{"sh", "-c", "codex"})
		})
		if code != constants.ExitOK {
			t.Fatalf("direct launch exit = %d", code)
		}
	} else {
		binary := filepath.Join(t.TempDir(), "missing-codex")
		_, _, client, err := app.connectCodexTUI(t.Context(), target, codexTUILaunch{binary: binary, terminal: route == constants.RunConnectionTerminalLocal})
		client.Release()
		var startup *cmdError
		if !errors.As(err, &startup) || startup.codexStartup == nil ||
			startup.codexStartup.Diagnostic != constants.CodexStartupDiagnosticExecutable {
			t.Fatalf("app-server launch did not reach executable lookup: %v", err)
		}
	}
	if _, err := os.Lstat(ref); !probed || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reference was not retired after the probe: probed = %t, stat = %v", probed, err)
	}
}

func TestCodexStartupPreservesUnresolvedReference(t *testing.T) {
	for _, situation := range []string{"process absence unproven", "reference rewritten", "runtime reappeared", "malformed reference"} {
		t.Run(situation, func(t *testing.T) {
			app := testApp(t, nil)
			home := app.codexSharedRunHome("side")
			socket, reference := seedMissingCodexRuntime(t, home)
			ref := filepath.Join(home, codexTUIReference)
			if situation == "malformed reference" {
				reference = socket + "\n"
				writeFile(t, ref, reference)
			}
			probed := false
			app.codexSocketUnusedForTest = func(context.Context, string, string) bool {
				probed = true
				switch situation {
				case "reference rewritten":
					reference = strings.Replace(reference, strings.Repeat("a", 64), strings.Repeat("b", 64), 1)
					writeFile(t, ref, reference)
				case "runtime reappeared":
					dir := filepath.Dir(socket)
					if err := os.Mkdir(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Remove(dir) })
				}
				return situation != "process absence unproven"
			}
			_, err := prepareCodexSharedRunFixture(t, app, "side", codexTUILaunch{})
			if exitOf(err) != constants.ExitLockBusy || readFile(t, ref) != reference {
				t.Fatalf("launch did not preserve the unresolved reference: %v", err)
			}
			if probed != (situation != "malformed reference") {
				t.Fatalf("unexpected process probe state: %t", probed)
			}
		})
	}
}

func TestCodexSharedLaunchJoinsStartingEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	target := runTarget{Tool: constants.ToolCodex, Account: "side"}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"), codexChatGPTAuth(residentSide, "fixture-token"))
	mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
	socket := startingCodexEngine(t, app, target.Account)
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

// startingCodexEngine makes this test process the terminal-local server of account, which
// holds the login and does not listen yet on the socket it returns.
func startingCodexEngine(t *testing.T, app *App, account string) (socket string) {
	t.Helper()
	home, err := prepareCodexSharedRunFixture(t, app, account, codexTUILaunch{})
	if err != nil {
		t.Fatal(err)
	}
	holdLock(t, app, codexSharedRunLockName(account))
	dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket = filepath.Join(dir, "app.sock")
	writeFile(t, filepath.Join(dir, runner.CodexTUIProcessFile), strconv.Itoa(os.Getpid()))
	writeFile(t, filepath.Join(home, codexTUIReference), socket+"\n"+codexTUIHash(codexTUITerminalManifest(socket, "codex", nil))+"\nterminal-local")
	return socket
}

func prepareCodexSharedRunFixture(t *testing.T, app *App, name string, launch codexTUILaunch) (string, error) {
	t.Helper()
	fence, err := app.lockCodexStoreFence(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	defer fence.lease.Release()
	defer fence.close()
	return app.prepareCodexSharedRun(t.Context(), name, launch, fence)
}

func TestCodexStartupDoesNotWriteToReplacementHome(t *testing.T) {
	for _, route := range []string{"before links", "direct bootstrap", "terminal-local manifest"} {
		t.Run(route, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			target := runTarget{Tool: constants.ToolCodex, Account: "main"}
			now := app.Now()
			payload := runningCodexLoginFixture(now, now.Add(time.Hour), "fixture-grant", "fixture-token")
			writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile), string(payload))
			mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, target.Tool, target.Account), "")
			home := app.codexSharedRunHome(target.Account)
			original := home + "-original"
			replaced := false
			replace := func() {
				t.Helper()
				if replaced {
					return
				}
				if err := os.Rename(home, original); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(home, "fixture"), "keep")
				replaced = true
			}
			switch route {
			case "before links":
				writeFile(t, filepath.Join(home, "original"), "keep")
				getenv := app.Env.Getenv
				app.Env.Getenv = func(name string) string {
					if name == "CODEX_HOME" {
						replace()
					}
					return getenv(name)
				}
				_, err := prepareCodexSharedRunFixture(t, app, target.Account, codexTUILaunch{})
				if exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("preparation error = %v, want unsafe refusal", err)
				}
			case "direct bootstrap":
				app.Now = func() time.Time {
					replace()
					return now
				}
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					t.Fatal("dispatched with a replacement home")
					return 0, nil
				})
				code, _ := captureStdout(t, func() int {
					return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON}, target, []string{"sh", "-c", "codex"})
				})
				if code != constants.ExitUnsafeRefused {
					t.Fatalf("exit = %d, want unsafe refusal", code)
				}
			case "terminal-local manifest":
				if _, err := prepareCodexSharedRunFixture(t, app, target.Account, codexTUILaunch{}); err != nil {
					t.Fatal(err)
				}
				sync := patch.SyncFile
				t.Cleanup(func() { patch.SyncFile = sync })
				patch.SyncFile = func(f *os.File) error {
					replace()
					return sync(f)
				}
				_, _, client, err := app.connectCodexTUI(t.Context(), target, codexTUILaunch{binary: "codex", terminal: true})
				client.Release()
				if exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("startup error = %v, want unsafe refusal", err)
				}
				if _, err := os.Stat(filepath.Join(original, codexTUIEnvReference)); err != nil {
					t.Fatalf("manifest was not published through the held home: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(original, codexTUIReference)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("refused startup left a reference: %v", err)
				}
			}
			entries, err := os.ReadDir(home)
			if !replaced || err != nil || len(entries) != 1 || entries[0].Name() != "fixture" ||
				readFile(t, filepath.Join(home, "fixture")) != "keep" {
				t.Fatalf("replacement entries = %v, %v", entries, err)
			}
		})
	}
}

// A launch that meets a previous server still stopping says so and goes on
// once the setup lock is free. The server has time to save a renewal.
func TestCodexSetupWaitReportsAStoppingServer(t *testing.T) {
	if runner.CodexTUIStopGrace <= codex.RenewalAnswerTimeout {
		t.Fatal("a stopping server is killed before the provider has to answer its renewal")
	}
	dir := t.TempDir()
	stopping, err := lock.Acquire(dir, "fixture-setup")
	if err != nil {
		t.Fatal(err)
	}
	defer stopping.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var notes []string
	progress := newCodexSetupProgress(func(note message) {
		notes = append(notes, note.Error())
		stopping.Release()
	})
	progress.next = 0
	gate, err := waitCodexTUISetup(ctx, dir, "fixture-setup", progress)
	if err != nil {
		t.Fatal(err)
	}
	gate.Release()
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Waiting for another Codex launch or the previous app-server to finish") {
		t.Fatalf("notes = %q", notes)
	}
}
