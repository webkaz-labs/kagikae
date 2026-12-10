package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

// Users of the two codex fixture logins; neither may reach any output.
const (
	adoptionUserMain = "fixture-user-1"
	adoptionUserSide = "fixture-user-2"
)

func adoptionUser(accountID string) string {
	if accountID == residentMain {
		return adoptionUserMain
	}
	return adoptionUserSide
}

// adoptionResult is a daemon's account/read result naming the workspace and
// user, as the official server answers it.
func adoptionResult(accountID string) string {
	return `{"account":{"type":"chatgpt","email":"` + probeEmail + `","planType":"plus"},"userId":"` + adoptionUser(accountID) +
		`","requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"` + accountID + `","backendOrigin":"https://chatgpt.com"}}`
}

func adoptionReply(accountID string) string {
	return `{"jsonrpc":"2.0","id":2,"result":` + adoptionResult(accountID) + `}`
}

func adoptionDigest(t *testing.T, accountID string) string {
	t.Helper()
	digest, answered := (codex.Codex{}).DaemonLoginDigest([]byte(adoptionResult(accountID)))
	if !answered || digest == "" {
		t.Fatal("fixture answer has no login digest")
	}
	return digest
}

// newAdoptionFixture is newResidentFixture whose codex logins carry the user
// and workspace claims a login digest needs; side stays live.
func newAdoptionFixture(t *testing.T) *residentFixture {
	t.Helper()
	f := newResidentFixture(t)
	for _, acct := range []struct{ name, id string }{{"main", residentMain}, {"side", residentSide}} {
		data, _ := quotaLiveLogin(adoptionUser(acct.id), adoptionUser(acct.id), acct.id, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
		writeFile(t, filepath.Join(f.app.Env.Home, ".codex", "auth.json"), string(data))
		code, out := captureStdout(t, func() int {
			return runCapture(context.Background(), f.app, commonOpts{Format: formatText}, constants.ToolCodex, acct.name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	return f
}

func storedReceipts(t *testing.T, app *App) state.SessionAdoption {
	t.Helper()
	st, err := app.loadState()
	if err != nil || st.SessionAdoption == nil {
		t.Fatalf("no session adoption receipts: %v", err)
	}
	return *st.SessionAdoption
}

func switchAdoptionOf(t *testing.T, stdout, tool string) (string, bool) {
	t.Helper()
	var report struct {
		Results []map[string]json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("invalid report: %v: %s", err, stdout)
	}
	for _, r := range report.Results {
		var name, adoption string
		_ = json.Unmarshal(r["tool"], &name)
		if name != tool {
			continue
		}
		raw, ok := r["session_adoption"]
		_ = json.Unmarshal(raw, &adoption)
		return adoption, ok
	}
	t.Fatalf("no %s result: %s", tool, stdout)
	return "", false
}

func accountReads(d *fakeDaemon) int {
	n := 0
	for _, msg := range d.received() {
		if strings.Contains(msg, `"method":"account/read"`) {
			n++
		}
	}
	return n
}

func assertNoAdoptionSecrets(t *testing.T, receipts state.SessionAdoption, outputs ...string) {
	t.Helper()
	banned := []string{probeEmail, residentMain, residentSide, adoptionUserMain, adoptionUserSide, "CONTENT-CANARY", "plus"}
	if c := receipts.Codex; c != nil {
		banned = append(banned, c.TargetLogin)
		if c.Probe != nil {
			banned = append(banned, c.Probe.Generation, c.Probe.Login)
		}
	}
	for _, out := range outputs {
		for _, b := range banned {
			if b != "" && strings.Contains(out, b) {
				t.Errorf("output carries %q:\n%s", b, out)
			}
		}
	}
}

// The post-switch check (docs/CLI.md § kae use Semantics, step 4): one more
// credential-probe connection only when step 1 connected and kae did not
// restart the daemon; the restarted daemon is recorded from its PID file
// without a connection; a failed restart or a run that cannot restart reports
// unknown or unverified without connecting.
func TestUseCodexPostSwitchCheck(t *testing.T) {
	for _, tc := range []struct {
		name          string
		holds         string
		restart       func(*testing.T, *residentFixture) func(*restartCall) int
		opts          commonOpts
		want          string
		reads         int
		probe         bool
		pidGeneration bool
	}{
		{name: "matching daemon gets a second probe", holds: residentMain, want: constants.SwitchSessionAdoptionPending, reads: 2, probe: true},
		{
			name: "restarted daemon is not contacted", holds: residentSide, restart: func(t *testing.T, f *residentFixture) func(*restartCall) int { return f.restartTo(t) },
			want: constants.SwitchSessionAdoptionPending, reads: 1, probe: true, pidGeneration: true,
		},
		{name: "failed restart", holds: residentSide, restart: restartExits(3), want: constants.SwitchSessionAdoptionUnknown, reads: 1},
		{name: "unverified restart", holds: residentSide, restart: restartWithoutReport, want: constants.SwitchSessionAdoptionUnknown, reads: 1},
		{name: "no-restart does not connect", holds: residentSide, opts: commonOpts{NoRestart: true}, want: constants.SwitchSessionAdoptionUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAdoptionFixture(t)
			d := f.withDaemon(t, tc.holds)
			d.answers(adoptionReply(tc.holds))
			if tc.restart != nil {
				f.stubRestart(t, tc.restart(t, f))
			}
			opts := tc.opts
			opts.Format = formatJSON
			stdout, stderr := f.use(t, context.Background(), opts, constants.ToolCodex, "main")
			if got, _ := switchAdoptionOf(t, stdout, constants.ToolCodex); got != tc.want {
				t.Fatalf("session_adoption %q, want %q: %s", got, tc.want, stdout)
			}
			if got := accountReads(d); got != tc.reads {
				t.Fatalf("account/read sent %d times, want %d", got, tc.reads)
			}
			receipts := storedReceipts(t, f.app)
			receipt := receipts.Codex
			if receipt == nil || receipt.Account != "main" || receipt.TargetLogin != adoptionDigest(t, residentMain) ||
				receipt.SwitchedAt.IsZero() || receipt.SwitchedAt.After(f.app.Now()) {
				t.Fatalf("receipt %+v", receipt)
			}
			if (receipt.Probe != nil) != tc.probe {
				t.Fatalf("probe %+v, want present %v", receipt.Probe, tc.probe)
			}
			if tc.probe && (receipt.Probe.Login != receipt.TargetLogin || receipt.Probe.Generation == "") {
				t.Fatalf("probe %+v", receipt.Probe)
			}
			if tc.pidGeneration {
				if want := fixtureDaemonGeneration(t, f); receipt.Probe.Generation != want {
					t.Fatalf("restart generation %q, want the PID record's %q", receipt.Probe.Generation, want)
				}
			}
			if receipts.Claude != nil {
				t.Fatal("a codex switch recorded a claude receipt")
			}
			assertNoAdoptionSecrets(t, receipts, stdout, stderr)
			// The receipt keeps digests only.
			assertNoAdoptionSecrets(t, state.SessionAdoption{}, readFile(t, f.app.Paths.StateFile()))
		})
	}
}

// The receipt the switch recorded with its active account cannot take the
// probe: the switch reports unknown and says what that means for the reading.
func TestUseCodexUnrecordedProbeIsUnknown(t *testing.T) {
	f := newAdoptionFixture(t)
	stateDir := f.app.Paths.StateDir
	t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })
	var reads int
	d := f.withDaemonTurns(t, residentMain, func(p *wsrpctest.Peer, msg string) bool {
		if strings.Contains(msg, `"method":"thread/loaded/list"`) {
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
			return true
		}
		if strings.Contains(msg, `"method":"account/read"`) {
			// The second read is the post-switch check, after the switch's
			// own state write.
			if reads++; reads == 2 {
				if err := os.Chmod(stateDir, 0o500); err != nil {
					t.Error(err)
				}
			}
		}
		return false
	})
	d.answers(adoptionReply(residentMain))
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	_ = os.Chmod(stateDir, 0o700)
	if got, _ := switchAdoptionOf(t, stdout, constants.ToolCodex); got != constants.SwitchSessionAdoptionUnknown {
		t.Fatalf("session_adoption %q, want unknown: %s", got, stdout)
	}
	if !strings.Contains(stderr, "could not record the post-switch check of this switch; kae sessions codex reports its sessions unverified") {
		t.Fatalf("missing warning:\n%s", stderr)
	}
	receipt := storedReceipts(t, f.app).Codex
	if receipt == nil || receipt.Account != "main" || receipt.Probe != nil {
		t.Fatalf("receipt %+v", receipt)
	}
}

// A target without a login to compare makes no post-switch connection and
// records no probe.
func TestUseCodexWithoutTargetLoginDoesNotCheck(t *testing.T) {
	f := newResidentFixture(t)
	d := f.withDaemon(t, residentMain)
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	if got, _ := switchAdoptionOf(t, stdout, constants.ToolCodex); got != constants.SwitchSessionAdoptionUnverified {
		t.Fatalf("session_adoption %q, want unverified", got)
	}
	if n := accountReads(d); n != 1 {
		t.Fatalf("account/read sent %d times, want once (step 1 only)", n)
	}
	if receipt := storedReceipts(t, f.app).Codex; receipt == nil || receipt.TargetLogin != "" || receipt.Probe != nil {
		t.Fatalf("receipt %+v", receipt)
	}
}

// The manual reading's second probe says so when it became the daemon's
// first client, as every probe does.
func TestSessionsCodexSecondProbeOriginatorWarns(t *testing.T) {
	f := newResidentFixture(t)
	now := f.app.Now().UTC()
	d := f.withDaemon(t, residentSide)
	d.answers(adoptionReply(residentSide))
	d.initializes(probeOriginatorAgent)
	receipt := &state.CodexAdoptionReceipt{
		SwitchedAt: now.Add(-time.Minute), Account: "side", TargetLogin: adoptionDigest(t, residentSide),
		Probe: &state.CodexAdoptionProbe{At: now.Add(-50 * time.Second), Generation: fixtureDaemonGeneration(t, f), Login: adoptionDigest(t, residentSide)},
	}
	if _, err := f.app.mutateState(func(st *state.State) {
		st.Active[constants.ToolCodex] = "side"
		st.SessionAdoption = &state.SessionAdoption{Codex: receipt}
	}); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := captureBoth(t, func() int { return runSessions(context.Background(), f.app, true) })
	if code != constants.ExitOK || !strings.Contains(stderr, warnOriginator) {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

func TestUseCodexPendingHumanLine(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprint(japanese), func(t *testing.T) {
			if japanese {
				l10ntest.UseJapanese(t)
			}
			f := newAdoptionFixture(t)
			f.withDaemon(t, residentMain).answers(adoptionReply(residentMain))
			stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatText}, constants.ToolCodex, "main")
			want := "  New login in open sessions waits for each session's next request; check with: kae sessions codex\n"
			if japanese {
				want = "  起動中のセッションへの反映は各セッションの次のリクエスト待ちです。確認するには kae sessions codex を実行してください\n"
			}
			if !strings.Contains(stdout, want) {
				t.Fatalf("missing %q:\n%s", want, stdout)
			}
			assertNoAdoptionSecrets(t, storedReceipts(t, f.app), stdout, stderr)
		})
	}
}

// A Claude switch keeps the sessions the bridge saw in the 24 hours before
// it, with their values, and is pending only when there is one.
func TestUseClaudeRecordsSessionReceipt(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		t.Run(fmt.Sprint(recorded), func(t *testing.T) {
			f := newResidentFixture(t)
			now := f.app.Now()
			if recorded {
				for id, at := range map[string]time.Duration{"s-recent": -time.Hour, "s-old": -25 * time.Hour, "s-later": time.Hour} {
					if err := claudeadapter.RecordStatuslineSession(f.app.Paths.StateDir, id,
						claudeadapter.SessionValue{FiveHourResetsAt: now.Unix() + 3600, SevenDayResetsAt: now.Unix() + 86400}, now.Add(at)); err != nil {
						t.Fatal(err)
					}
				}
			}
			stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
			want := constants.SwitchSessionAdoptionUnverified
			if recorded {
				want = constants.SwitchSessionAdoptionPending
			}
			if got, _ := switchAdoptionOf(t, stdout, constants.ToolClaude); got != want {
				t.Fatalf("session_adoption %q, want %q", got, want)
			}
			receipt := storedReceipts(t, f.app).Claude
			if receipt == nil || receipt.Account != "main" || receipt.Sessions == nil {
				t.Fatalf("receipt %+v", receipt)
			}
			if recorded {
				if len(receipt.Sessions) != 1 || receipt.Sessions[0] != (state.ClaudeAdoptionSession{
					SessionID: "s-recent", FiveHourResetsAt: now.Unix() + 3600, SevenDayResetsAt: now.Unix() + 86400,
				}) {
					t.Fatalf("receipt sessions %+v", receipt.Sessions)
				}
			} else if len(receipt.Sessions) != 0 {
				t.Fatalf("receipt sessions %+v", receipt.Sessions)
			}
			if strings.Contains(stdout+stderr, "s-recent") {
				t.Fatal("the switch report names a session")
			}
		})
	}
}

func TestUseClaudePreviewOmitsAdoptionAndWritesNoReceipt(t *testing.T) {
	f := newResidentFixture(t)
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON, DryRun: true}, constants.ToolClaude, "main")
	if _, present := switchAdoptionOf(t, stdout, constants.ToolClaude); present {
		t.Fatalf("preview carries session_adoption: %s", stdout)
	}
	if st, err := f.app.loadState(); err != nil || st.SessionAdoption != nil {
		t.Fatalf("preview wrote a receipt: %v", err)
	}
}

// A manual kae sessions codex with a Codex receipt reads turns on the
// observation connection and then makes a second account probe on its own
// connection, reading no credential.
func TestSessionsCodexAdoptionRows(t *testing.T) {
	const thread = "fixture-thread"
	for _, tc := range []struct {
		name                 string
		target, first, now   string
		generation           string
		turns                string
		want, reason, report string
		noProbe              bool
	}{
		{
			name: "adopted", target: residentSide, first: residentSide, now: residentSide, generation: livePeer,
			turns: `[{"id":"t2","status":"completed","startedAt":%[1]d,"completedAt":%[2]d,"items":[],"preview":"CONTENT-CANARY"}]`,
			want:  constants.AdoptionAdopted, report: constants.AdoptionAdopted,
		},
		{
			name: "not adopted", target: residentSide, first: residentMain, now: residentMain, generation: livePeer,
			turns: `[{"status":"completed","startedAt":%[1]d,"completedAt":%[2]d}]`,
			want:  constants.AdoptionNotAdopted, report: constants.AdoptionNotAdopted,
		},
		{
			name: "pending without a turn", target: residentSide, first: residentSide, now: residentSide, generation: livePeer,
			turns: `[]`, want: constants.AdoptionPending, report: constants.AdoptionPending,
		},
		{
			name: "failed turn stays pending", target: residentSide, first: residentSide, now: residentSide, generation: livePeer,
			turns: `[{"status":"failed","startedAt":%[1]d,"completedAt":%[2]d,"error":{"message":"CONTENT-CANARY"}}]`,
			want:  constants.AdoptionPending, report: constants.AdoptionPending,
		},
		{
			name: "server replaced", target: residentSide, first: residentSide, now: residentSide, generation: "g0",
			turns: `[{"status":"completed","startedAt":%[1]d,"completedAt":%[2]d}]`,
			want:  constants.AdoptionUnknown, reason: constants.AdoptionReasonServerReplaced, report: constants.AdoptionUnknown,
		},
		{
			name: "login moved", target: residentSide, first: residentSide, now: residentMain, generation: livePeer,
			turns: `[{"status":"completed","startedAt":%[1]d,"completedAt":%[2]d}]`,
			want:  constants.AdoptionUnknown, reason: constants.AdoptionReasonLoginMoved, report: constants.AdoptionUnknown,
		},
		{name: "receipt without a probe", target: residentSide, noProbe: true, report: constants.SwitchSessionAdoptionUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			now := f.app.Now().UTC()
			var mu sync.Mutex
			byPeer := map[*wsrpctest.Peer][]string{}
			reply := func(p *wsrpctest.Peer, msg, result string) {
				var req struct{ ID int }
				_ = json.Unmarshal([]byte(msg), &req)
				_ = p.Send(wsrpctest.Text(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)))
			}
			d := f.withDaemonTurns(t, tc.now, func(p *wsrpctest.Peer, msg string) bool {
				mu.Lock()
				byPeer[p] = append(byPeer[p], msg)
				mu.Unlock()
				switch {
				case strings.Contains(msg, `"method":"thread/loaded/list"`):
					reply(p, msg, `{"data":["`+thread+`"]}`)
				case strings.Contains(msg, `"method":"thread/read"`):
					reply(p, msg, `{"thread":{"id":"`+thread+`","status":{"type":"idle"},"preview":"CONTENT-CANARY"}}`)
				case strings.Contains(msg, `"method":"thread/turns/list"`):
					turns := tc.turns
					if strings.Contains(turns, "%") {
						turns = fmt.Sprintf(turns, now.Unix()-50, now.Unix()-40)
					}
					reply(p, msg, `{"data":`+turns+`,"nextCursor":null}`)
				default:
					return false
				}
				return true
			})
			d.answers(adoptionReply(tc.now))
			backend := &accountOperationBackend{Backend: mustBackend(t, f.app)}
			f.app.backendForTest = backend
			receipt := &state.CodexAdoptionReceipt{SwitchedAt: now.Add(-100 * time.Second), Account: "side", TargetLogin: adoptionDigest(t, tc.target)}
			if !tc.noProbe {
				generation := tc.generation
				if generation == livePeer {
					generation = fixtureDaemonGeneration(t, f)
				}
				receipt.Probe = &state.CodexAdoptionProbe{At: now.Add(-90 * time.Second), Generation: generation, Login: adoptionDigest(t, tc.first)}
			}
			if _, err := f.app.mutateState(func(st *state.State) {
				st.Active[constants.ToolCodex] = "side"
				st.SessionAdoption = &state.SessionAdoption{Codex: receipt}
			}); err != nil {
				t.Fatal(err)
			}
			code, out := captureStdout(t, func() int { return runSessions(context.Background(), f.app, true) })
			mustExit(t, constants.ExitOK, code, out)
			var report struct {
				State    string `json:"state"`
				Adoption *struct {
					Account    string    `json:"account"`
					SwitchedAt time.Time `json:"switched_at"`
					State      string    `json:"state"`
				} `json:"adoption"`
				Sessions []struct {
					ThreadID string `json:"thread_id"`
					Adoption *struct {
						State      string     `json:"state"`
						Reason     string     `json:"reason"`
						EvidenceAt *time.Time `json:"evidence_at"`
					} `json:"adoption"`
				} `json:"sessions"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Sessions) != 1 || report.Adoption == nil {
				t.Fatalf("report %s", out)
			}
			if report.Adoption.Account != "side" || !report.Adoption.SwitchedAt.Equal(receipt.SwitchedAt) || report.Adoption.State != tc.report {
				t.Fatalf("report adoption %+v", report.Adoption)
			}
			row := report.Sessions[0].Adoption
			if tc.noProbe {
				if row != nil {
					t.Fatalf("a receipt without a probe covered a row: %s", out)
				}
			} else if row == nil || row.State != tc.want || row.Reason != tc.reason ||
				(tc.want == constants.AdoptionAdopted || tc.want == constants.AdoptionNotAdopted) != (row.EvidenceAt != nil) {
				t.Fatalf("row adoption %s", out)
			}
			if tc.want == constants.AdoptionAdopted && !row.EvidenceAt.Equal(time.Unix(now.Unix()-40, 0)) {
				t.Fatalf("evidence_at %v", row.EvidenceAt)
			}
			mu.Lock()
			peers := map[*wsrpctest.Peer][]string{}
			for p, msgs := range byPeer {
				peers[p] = msgs
			}
			mu.Unlock()
			var observer, probes []string
			for _, msgs := range peers {
				joined := strings.Join(msgs, "\n")
				if strings.Contains(joined, "thread/loaded/list") {
					observer = msgs
				} else if strings.Contains(joined, "account/read") {
					probes = append(probes, joined)
				}
			}
			turnsRequests := 0
			for _, msg := range observer {
				if strings.Contains(msg, "account/read") {
					t.Fatal("the observation connection read the account")
				}
				if strings.Contains(msg, "thread/turns/list") {
					turnsRequests++
					if !strings.Contains(msg, `"params":{"threadId":"`+thread+`","itemsView":"notLoaded","sortDirection":"desc","limit":4}`) {
						t.Fatalf("turns request %s", msg)
					}
				}
			}
			wantProbes, wantTurns := 1, 1
			if tc.noProbe {
				wantProbes, wantTurns = 0, 0
			}
			if len(probes) != wantProbes || turnsRequests != wantTurns {
				t.Fatalf("%d probe connections, %d turn requests", len(probes), turnsRequests)
			}
			if len(backend.ops) != 0 {
				t.Fatalf("read credentials: %v", backend.ops)
			}
			assertNoAdoptionSecrets(t, state.SessionAdoption{Codex: receipt}, out)
			_, human := captureStdout(t, func() int { return runSessions(context.Background(), f.app, false) })
			assertNoAdoptionSecrets(t, state.SessionAdoption{Codex: receipt}, human)
		})
	}
}

// livePeer stands for the fixture daemon's own process generation.
const livePeer = "live"

// fixtureDaemonGeneration is the generation the fixture daemon's connections
// report: the test process behind the resolved socket.
func fixtureDaemonGeneration(t *testing.T, f *residentFixture) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(f.holder.ResidentDaemon(f.app.Env).Socket)
	if err != nil {
		t.Fatal(err)
	}
	generation := runner.CodexAppServerGeneration(resolved, os.Getpid())
	if generation == "" {
		t.Fatal("cannot determine the fixture daemon generation")
	}
	return generation
}

func mustBackend(t *testing.T, app *App) secret.Backend {
	t.Helper()
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	return be
}
