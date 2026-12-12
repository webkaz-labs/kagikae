package cmd

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

const cmdHerdrReply = `{"result":{"type":"pane_current","pane":{"pane_id":"w2:p7","agent":"codex","agent_session":{"source":"herdr:codex","agent":"codex","kind":"id","value":"main"},"agent_status":"working","cwd":"/code/side-project","title":"PRIVATE","terminal_title":"PRIVATE"}}}`

func herdrTestApp(t *testing.T) (*App, map[string]string) {
	t.Helper()
	socket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) { t.Error("Herdr socket contacted directly") })
	env := map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1", "HERDR_SOCKET_PATH": socket, "CODEX_SESSION_ID": "main"}
	app := testApp(t, env)
	app.Config = nil
	app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("managed source dialed")
		return nil, nil
	}
	return app, env
}

func stubHerdrQuery(t *testing.T, fn func(context.Context, string, ...string) (string, int)) {
	t.Helper()
	saved := runner.QueryBounded
	runner.QueryBounded = func(ctx context.Context, _, name string, args ...string) (string, int) { return fn(ctx, name, args...) }
	t.Cleanup(func() { runner.QueryBounded = saved })
}

func TestHerdrSessionsFrozenEnvelopeAndNoPersistence(t *testing.T) {
	app, _ := herdrTestApp(t)
	before, err := os.ReadDir(app.Env.Home)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stubHerdrQuery(t, func(ctx context.Context, name string, args ...string) (string, int) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 2*time.Second || name != "herdr" || !reflect.DeepEqual(args, []string{"pane", "current", "--current"}) {
			t.Fatal("query contract", name, args)
		}
		return cmdHerdrReply, 0
	})
	code, out := captureStdout(t, func() int { return runHerdrSessions(t.Context(), app, true) })
	var decoded any
	if json.Unmarshal([]byte(out), &decoded) != nil {
		t.Fatal(out)
	}
	raw, _ := json.Marshal(decoded)
	const want = `{"actual_auth":"unknown","observed_at":"2026-06-11T01:23:45Z","schema_version":1,"scope":"current_caller_pane","sessions":[{"cwd":"/code/side-project","herdr_status":"working","session_ref":{"agent":"codex","kind":"id","source":"herdr:codex","value":"main"}}],"source":"herdr","state":"available","tool":"codex","truncated":false}`
	if code != 0 || string(raw) != want || calls != 1 {
		t.Fatal("frozen Herdr contract changed", out)
	}
	after, err := os.ReadDir(app.Env.Home)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("metadata persisted", err)
	}
	var report herdrSessionsReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	_, human := captureStdout(t, func() int { printHerdrSessions(report); return 0 })
	if strings.Contains(human, "PRIVATE") || !strings.Contains(human, "Herdr-reported status: working") || !strings.Contains(human, "session reference (id): main") {
		t.Fatal("unsafe or conflated human output", human)
	}
}

func TestHerdrSessionsRefuseContextBeforeQuery(t *testing.T) {
	app, env := herdrTestApp(t)
	stubHerdrQuery(t, func(context.Context, string, ...string) (string, int) {
		t.Fatal("invalid context queried")
		return "", 0
	})
	for _, key := range []string{"HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "CODEX_SESSION_ID"} {
		t.Run(key, func(t *testing.T) {
			value := env[key]
			env[key] = ""
			defer func() { env[key] = value }()
			_, out := captureStdout(t, func() int { return runHerdrSessions(t.Context(), app, true) })
			var report herdrSessionsReport
			if json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionUnavailable || report.Sessions == nil || len(report.Sessions) != 0 {
				t.Fatal(out)
			}
		})
	}
}

func TestManagedSessionsNeverFallBackToHerdr(t *testing.T) {
	app, _ := herdrTestApp(t)
	stubHerdrQuery(t, func(context.Context, string, ...string) (string, int) {
		t.Fatal("managed source fell back to Herdr")
		return "", 0
	})
	_, out := captureStdout(t, func() int { return runSessions(t.Context(), app, true) })
	var report sessionsReport
	if json.Unmarshal([]byte(out), &report) != nil || report.Source != constants.SessionSourceManaged || report.State != constants.SessionUnavailable {
		t.Fatal(out)
	}
}

func TestHerdrSessionsRefuseUnavailableOrUnownedSocket(t *testing.T) {
	for _, kind := range []string{"missing", "file", "wrong owner", "broken link"} {
		t.Run(kind, func(t *testing.T) {
			app, env := herdrTestApp(t)
			path := filepath.Join(t.TempDir(), "herdr.sock")
			switch kind {
			case "missing":
				env["HERDR_SOCKET_PATH"] = path
			case "file":
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				env["HERDR_SOCKET_PATH"] = path
			case "wrong owner":
				app.euidForTest = func() int { return os.Geteuid() + 1 }
			case "broken link":
				if err := os.Symlink(path+"-missing", path); err != nil {
					t.Fatal(err)
				}
				env["HERDR_SOCKET_PATH"] = path
			}
			stubHerdrQuery(t, func(context.Context, string, ...string) (string, int) { t.Fatal("unsafe socket queried"); return "", 0 })
			_, out := captureStdout(t, func() int { return runHerdrSessions(t.Context(), app, true) })
			var report herdrSessionsReport
			if json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionUnavailable {
				t.Fatal(out)
			}
		})
	}
}

func TestHerdrSessionsArgumentsAndManagedDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("HERDR_ENV", "0")
	stubHerdrQuery(t, func(context.Context, string, ...string) (string, int) {
		t.Fatal("query without inherited context or from managed source")
		return "", 0
	})
	for _, tc := range []struct {
		args   []string
		source string
	}{
		{[]string{"codex", "--source", "herdr", "--json"}, "herdr"},
		{[]string{"--source=herdr", "codex", "--json"}, "herdr"},
		{[]string{"codex", "--source=managed_server", "--json"}, "managed_server"},
		{[]string{"codex", "--json"}, "managed_server"},
	} {
		args := tc.args
		code, out := captureStdout(t, func() int { return CmdSessions(t.Context(), args) })
		var report struct {
			Source string `json:"source"`
			State  string `json:"state"`
		}
		if code != 0 || json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionUnavailable {
			t.Fatal(args, code, out)
		}
		if report.Source != tc.source {
			t.Fatal(out)
		}
	}
	for _, args := range [][]string{{"codex", "--source"}, {"codex", "--source="}, {"codex", "--source", "other"}, {"claude", "--source=herdr"}, {"codex", "main", "--source=herdr"}, {"codex", "--source=herdr", "--dry-run"}} {
		code, _ := captureStdout(t, func() int { return CmdSessions(t.Context(), args) })
		if code != constants.ExitUsage {
			t.Fatal(args, code)
		}
	}
}

func TestHerdrSessionsHumanJapanese(t *testing.T) {
	l10ntest.UseJapanese(t)
	observation := codex.EmptyHerdrSessions(time.Now())
	report := herdrSessionsReport{State: constants.SessionAvailable, ObservedAt: observation.ObservedAt, Sessions: []codex.HerdrSession{{SessionRef: codex.HerdrSessionReference{Kind: "id", Value: "main"}, HerdrStatus: constants.HerdrBlocked}}}
	_, out := captureStdout(t, func() int { printHerdrSessions(report); return 0 })
	for _, want := range []string{"Herdr の呼び出し元ペイン", "Herdr が示す状態: blocked", "セッション参照（id）: main", "実際のログイン: 不明"} {
		if !strings.Contains(out, want) {
			t.Fatal("missing translation", want, out)
		}
	}
}
