package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	pinJSON          = `{"schema_version":1,"bound_directories":[{"directory":"/fixture/side-project","mode":"isolated","profile":"side","accounts":{"claude":"side"},"stores":{"claude":"/fixture/recorded-store"},"current":true,"governing":true}]}`
	kaeJSON          = `{"schema_version":1,"group":"kae","places":[{"group":"kae","kind":"config","path":"/fixture/config-directory","exists":true,"in_effect":true},{"group":"kae","kind":"state","path":"/fixture/state-directory","exists":false,"in_effect":true}]}`
	claudePlacesJSON = `{"schema_version":1,"tool":"claude","places":[{"group":"claude","kind":"user","path":"/fixture/recorded-store","exists":false,"in_effect":true,"source":"pin","mode":"isolated","account":"side"},{"group":"claude","kind":"project","path":"/fixture/side-project/.claude","exists":true,"in_effect":true,"applies":["settings","instructions"]}]}`
	accountJSON      = `{"schema_version":1,"accounts":[{"tool":"claude","account":"main","active":true,"credential":"ok","relogin_by":"2020-01-01T00:00:00Z","live_credential":"stale","identity":"private ignored","usage":{"source":"cache","observed_at":"2026-11-16T08:55:00Z","windows":[{"id":"five_hour","minutes":300,"used_percent":16}]}},{"tool":"claude","account":"side","credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"},{"tool":"codex","account":"main","credential":"stale","relogin_by":"2030-01-01T00:00:00Z"},{"tool":"codex","account":"side"}]}`
)

func TestReaderFixedCommandsAndPartialGroups(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "kae")
	for _, test := range []struct {
		name, project, tool, pin, kae, places string
		warning, fail                         bool
		wantPin, wantKae, wantPlaces          string
	}{
		{"complete", "/fixture/side-project", "claude", pinJSON, kaeJSON, claudePlacesJSON, false, false, "available", "available", "available"},
		{"partial_pin_and_failed_kae", "/fixture/side-project", "claude", pinJSON, `private diagnostic`, claudePlacesJSON, true, false, "partial", "unavailable", "available"},
		{"nonzero_pin", "/fixture/side-project", "claude", pinJSON, kaeJSON, claudePlacesJSON, false, true, "unavailable", "available", "available"},
		{"schema_error_places", "/fixture/side-project", "claude", pinJSON, kaeJSON, `{"schema_version":2,"tool":"claude","places":[]}`, false, false, "available", "available", "unavailable"},
		{"empty_groups", "/fixture/side-project", "claude", `{"schema_version":1,"bound_directories":[]}`, `{"schema_version":1,"group":"kae","places":[]}`, `{"schema_version":1,"tool":"claude","places":[]}`, false, false, "available", "available", "available"},
		{"missing_pin_field", "/fixture/side-project", "claude", `{"schema_version":1}`, kaeJSON, claudePlacesJSON, false, false, "unavailable", "available", "available"},
		{"unknown_pin_mode", "/fixture/side-project", "claude", strings.Replace(pinJSON, `"isolated"`, `"future"`, 1), kaeJSON, claudePlacesJSON, false, false, "unavailable", "available", "available"},
		{"missing_places_field", "/fixture/side-project", "claude", pinJSON, `{"schema_version":1,"group":"kae"}`, claudePlacesJSON, false, false, "available", "unavailable", "available"},
		{"missing_exists", "/fixture/side-project", "claude", pinJSON, kaeJSON, strings.Replace(claudePlacesJSON, `"exists":false,`, "", 1), false, false, "available", "available", "unavailable"},
		{"unknown_place_source", "/fixture/side-project", "claude", pinJSON, kaeJSON, strings.Replace(claudePlacesJSON, `"source":"pin"`, `"source":"future"`, 1), false, false, "available", "available", "unavailable"},
		{"unknown_place_kind", "/fixture/side-project", "claude", pinJSON, kaeJSON, strings.Replace(claudePlacesJSON, `"kind":"user"`, `"kind":"future"`, 1), false, false, "available", "available", "unavailable"},
		{"missing_binding_accounts", "/fixture/side-project", "claude", strings.Replace(pinJSON, `"accounts":{"claude":"side"},`, "", 1), kaeJSON, claudePlacesJSON, false, false, "unavailable", "available", "available"},
		{"no_implicit_project", "", "claude", pinJSON, kaeJSON, "", false, false, "available", "available", "notRead"},
		{"relative_project", "relative", "claude", pinJSON, kaeJSON, "", false, false, "available", "available", "notRead"},
		{"unconnected_tool", "/fixture/side-project", "opencode", pinJSON, kaeJSON, "", false, false, "available", "available", "notRead"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if strings.HasPrefix(test.project, "/fixture/") {
				test.project = filepath.Join(root, strings.TrimPrefix(test.project, "/fixture/"))
			}
			calls := 0
			var firstDeadline time.Time
			reader, err := NewReader(binary, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 20*time.Second {
					t.Error("read has no bounded overall deadline")
				}
				if firstDeadline.IsZero() {
					firstDeadline = deadline
				} else if !deadline.Equal(firstDeadline) {
					t.Error("group received a new timeout rather than the shared deadline")
				}
				expected := []runner.ReadRequest{{Binary: binary, Dir: root, Args: []string{"ls", "pin", "--json"}}, {Binary: binary, Dir: root, Args: []string{"ls", "kae", "--json"}}, {Binary: binary, Dir: test.project, Args: []string{"ls", test.tool, "--places-only", "--json"}}}
				if test.name == "empty_groups" {
					// A project with no record asks what applies for both tools.
					expected = append(expected, runner.ReadRequest{Binary: binary, Dir: test.project, Args: []string{"ls", "codex", "--places-only", "--json"}})
				}
				if calls >= len(expected) || !reflect.DeepEqual(request, expected[calls]) {
					t.Errorf("unexpected request %+v at %d", request, calls)
					return runner.ReadResult{}, errRead
				}
				raw := []string{test.pin, test.kae, test.places, `{"schema_version":1,"tool":"codex","places":[]}`}[calls]
				index := calls
				calls++
				if test.fail && index == 0 {
					return runner.ReadResult{ExitCode: 9, Stdout: []byte("private")}, errors.New("token=private")
				}
				return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root)), Warning: test.warning && index == 0}, nil
			})
			if err != nil || calls != 0 {
				t.Fatal("constructor ran CLI", err)
			}
			result := reader.management(context.Background(), managementScope{Tool: test.tool, Project: test.project})
			wantCalls := 2
			if test.wantPlaces != "notRead" {
				wantCalls = 3
			}
			if test.name == "empty_groups" {
				wantCalls = 4
			}
			if calls != wantCalls || result.PinsState != test.wantPin || result.KaeState != test.wantKae || result.PlacesState != test.wantPlaces {
				t.Fatalf("unexpected states %+v calls=%d", result, calls)
			}
			if test.name == "empty_groups" && (len(result.Pins) != 0 || len(result.Kae) != 0 || len(result.Places) != 0) {
				t.Fatal("empty groups fabricated entries")
			}
			if result.PinsState != "unavailable" && len(result.Pins) > 0 && result.Pins[0].Stores["claude"] != filepath.Join(root, "recorded-store") {
				t.Fatal("binding projection lost CLI store")
			}
			if result.KaeState == "available" && len(result.Kae) > 0 && result.Kae[0].Path != filepath.Join(root, "config-directory") {
				t.Fatal("configuration directory was inferred as a file")
			}
		})
	}
}

func TestAccountListingIgnoresInvalidGlobalSelection(t *testing.T) {
	for _, test := range []struct{ name, projection, wantMode string }{
		{"known shared", "[]", "shared"},
		{"missing metadata", "null", "unknown"},
		{"invalid type", `{"private":"opaque"}`, "unknown"},
		{"relative home", `[{"tool":"codex","account":"main","home":"relative"}]`, "unknown"},
		{"duplicate tool", `[{"tool":"codex","account":"main","home":"/fixture/main"},{"tool":"codex","account":"side","home":"/fixture/side"}]`, "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := `{"schema_version":1,"accounts":[{"tool":"codex","account":"main","active":true,"credential":"ok"}],"global_isolated":` + test.projection + "}"
			rows, err := decode([]byte(raw))
			if err != nil || len(rows) != 1 || !rows[0].Active || rows[0].Credential != "ok" || rows[0].GlobalMode != test.wantMode {
				t.Fatal("global metadata did not preserve the inventory and distinguish known from unknown", err)
			}
			empty := `{"schema_version":1,"accounts":[],"global_isolated":` + test.projection + "}"
			result, err := decodeAccountInventory([]byte(empty))
			if err != nil || (result.isolatedSelections != nil) != (test.wantMode == "shared") {
				t.Fatal("empty inventory lost the known or unknown selection state", err)
			}
		})
	}
}

// The listing and the watch both report claude_plaintext_fallback; the latest
// report replaces the paths, and only a non-empty list warns.
func TestClaudePlaintextFallbackWarning(t *testing.T) {
	const path = "/fixture-home/.claude/.credentials.json"
	for _, test := range []struct {
		name, field string
		want        []string
	}{
		{"absent from an older CLI", "", nil},
		{"no plaintext file", "[]", nil},
		{"plaintext file", `["` + path + `"]`, []string{path}},
		{"invalid list dropped", `[".claude/.credentials.json"]`, nil},
	} {
		for _, ingress := range []string{"listing", "watch"} {
			t.Run(test.name+"/"+ingress, func(t *testing.T) {
				a := testApp()
				a.live = true
				a.claudePlaintext = []string{"/fixture-home/stale/.credentials.json"}
				field := ""
				if test.field != "" {
					field = `,"claude_plaintext_fallback":` + test.field
				}
				if ingress == "watch" {
					snapshot, err := decodeQuota(cliJSON(t, []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[]`+field+"}")))
					if err != nil {
						t.Fatal(err)
					}
					a.applyQuota(snapshot)
				} else {
					result, err := decodeAccountInventory([]byte(`{"schema_version":1,"accounts":[]` + field + "}"))
					if err != nil {
						t.Fatal(err)
					}
					a.applyAccountInventory(result, testNow)
				}
				if !slices.Equal(a.claudePlaintext, test.want) {
					t.Fatalf("paths = %q, want %q", a.claudePlaintext, test.want)
				}
				label, want := a.text("claudePlaintextFallback"), ""
				if len(test.want) != 0 {
					want = label
				}
				if got := a.ClaudePlaintextNotice(); got != want {
					t.Fatalf("menu bar notice = %q, want %q", got, want)
				}
				view := ui.NewTester(a.View, 450, 620)
				info, shown := view.AccessByRole(ui.RoleStatus, label)
				if shown != (want != "") || shown && (!strings.Contains(info.Description, path) || !strings.Contains(info.Description, "kae doctor")) {
					t.Fatalf("overview warning shown=%t: %+v", shown, info)
				}
				a.live = false
				if a.ClaudePlaintextNotice() != "" {
					t.Fatal("a disconnected overview kept the warning")
				}
			})
		}
	}
}

func TestClaudePlaintextPathsDropsAnInvalidList(t *testing.T) {
	const path = "/fixture-home/.claude/.credentials.json"
	for _, test := range []struct {
		name  string
		field *[]string
		want  []string
	}{
		{"missing", nil, nil},
		{"valid", &[]string{path, "/fixture-home/store/.credentials.json"}, []string{path, "/fixture-home/store/.credentials.json"}},
		{"relative path", &[]string{".claude/.credentials.json"}, nil},
		{"another file name", &[]string{"/fixture-home/.claude/settings.json"}, nil},
		{"duplicate path", &[]string{path, path}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := claudePlaintextPaths(test.field); !slices.Equal(got, test.want) {
				t.Fatalf("paths = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAccountListingShowsCodexAppServerReceipt(t *testing.T) {
	const observedAt = "2026-11-16T08:58:00Z"
	const receivedAt = "2026-11-16T08:58:00.123Z"
	const usage = `{"source":"app_server","observed_at":"` + observedAt + `","observation":{"delivery":"remote_response","time_basis":"client_response","at":"` + receivedAt + `"},"windows":[{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":"2026-11-20T00:00:00Z"}]}`
	for _, tc := range []struct {
		name, tool, reading string
		valid               bool
	}{
		{"verified Codex receipt", "codex", usage, true},
		{"wrong provider", "claude", usage, false},
		{"cache cannot claim immediate receipt", "codex", strings.Replace(usage, "remote_response", "cache_replay", 1), false},
		{"different observed time", "codex", strings.Replace(usage, observedAt, "2026-11-16T08:57:00Z", 1), false},
		{"future receipt", "codex", strings.ReplaceAll(strings.ReplaceAll(usage, receivedAt, "2099-11-16T08:58:00.123Z"), observedAt, "2099-11-16T08:58:00Z"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `{"schema_version":1,"global_isolated":[],"accounts":[{"tool":%q,"account":"main","active":true,"usage":%s}]}`, tc.tool, tc.reading)
			rows, err := decode(raw)
			if !tc.valid {
				if err == nil {
					t.Fatal("unverified App Server reply was accepted")
				}
				return
			}
			if err != nil || len(rows) != 1 {
				t.Fatalf("loading App Server quota: rows=%d, err=%v", len(rows), err)
			}
			row := rows[0]
			if at := row.quotaResponseAt(testNow); at.Format(time.RFC3339Nano) != receivedAt {
				t.Fatalf("receipt time = %v", at)
			}
			a := testApp()
			a.Accounts = rows
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: "main"}
			tray := a.MenuBarQuota()
			if tray.Periods[0].Known || tray.Periods[1] != (MenuBarQuotaGauge{true, 42}) ||
				!strings.Contains(tray.Description, a.text("quotaAppServerReceived")) {
				t.Fatalf("weekly-only receipt lost its value or source: %+v", tray)
			}
			detail := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 360, 620, ui.TesterOptions{Now: testNow})
			if err := detail.Click(a.text("accountReadingDetails")); err != nil {
				t.Fatal(err)
			}
			if !hasFact(detail, a.text("source"), a.text("sourceAppServer")) {
				t.Fatalf("details lost App Server provenance: %v", detail.Texts())
			}
		})
	}
}

func TestAccountCredentialProjectionUsesCLIState(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "kae")
	reader, _ := NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if !reflect.DeepEqual(request, runner.ReadRequest{Binary: binary, Dir: root, Args: []string{"ls", "account", "--json"}}) {
			t.Errorf("unexpected account read %+v", request)
		}
		return runner.ReadResult{Stdout: []byte(accountJSON), Warning: true}, nil
	})
	result, err := reader.accounts(context.Background())
	if err != nil || !result.partial || len(result.accounts) != 4 {
		t.Fatal(err)
	}
	a := testApp()
	a.live = true
	a.Accounts = result.accounts
	for i, want := range []string{"", a.text("authExpiring"), a.text("authStale"), a.text("authUnknown")} {
		if got := a.authBadge(a.Accounts[i]); got != want {
			t.Fatalf("snapshot badge %d=%q want %q", i, got, want)
		}
	}
	// Deliberately contradictory dates and live_credential above must not override CLI snapshot states.
	if a.Accounts[0].Credential != "ok" || a.Accounts[2].Credential != "stale" || a.Accounts[0].Usage == nil || a.Accounts[0].Usage.Source != "cache" {
		t.Fatal("credential state recomputed")
	}
	for _, test := range []struct{ state, want string }{{"ok", ""}, {"expiring", a.text("authExpiring")}, {"stale", a.text("authStale")}, {"", a.text("authUnknown")}} {
		raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","credential":%q}]}`, test.state)
		rows, err := decode([]byte(raw))
		if err != nil || !rows[0].ReloginBy.IsZero() || a.authBadge(rows[0]) != test.want {
			t.Fatal("missing deadline changed the CLI classification", test.state, err)
		}
	}

	for _, raw := range []string{`{"schema_version":1}`, strings.Replace(accountJSON, `"used_percent":16`, `"used_percent":null`, 1), strings.Replace(accountJSON, `,"used_percent":16`, ``, 1), strings.Replace(accountJSON, `"used_percent":16`, `"used_percent":101`, 1), `{"schema_version":1,"accounts":[{"tool":"claude","account":"main","credential":"future"}]}`, `{"schema_version":2}`, strings.Repeat("x", (1<<20)+1), `{"schema_version":1,"accounts":[{"tool":"claude","account":"main","credential":"token=private"}]}`, `{"schema_version":1,"accounts":[{"tool":"claude","account":"main","relogin_by":"private"}]}`} {
		reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root))}, nil
		}
		if _, err := reader.accounts(context.Background()); err != errRead || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe account error", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("cancelled read reached process")
		return runner.ReadResult{}, nil
	}
	if _, err := reader.accounts(ctx); err != errRead {
		t.Fatal("cancel not preserved")
	}
}

func receiveUpdate(t *testing.T, updates <-chan func()) func() {
	t.Helper()
	select {
	case update := <-updates:
		return update
	case <-time.After(2 * time.Second):
		t.Fatal("read did not publish")
		return nil
	}
}

func TestManagementReadGenerationAndLifetime(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "kae")
	// The management reads use no account: choosing one lets the read finish.
	for _, change := range []string{"project", "invalid project", "account", "section", "hidden", "hidden before callback", "close", "quit", "demo"} {
		t.Run(change, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.ManagementAccount = "claude/main"
			a.Project = filepath.Join(root, "first")
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			updates := make(chan func(), 4)
			a.Publish = func(fn func()) { updates <- fn }
			var calls atomic.Int32
			a.Reader, _ = NewReader(binary, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if calls.Add(1) == 1 {
					started <- ctx
					<-release
				}
				switch strings.Join(request.Args, " ") {
				case "ls pin --json":
					return runner.ReadResult{Stdout: []byte(fixtureJSON(pinJSON, root))}, nil
				case "ls kae --json":
					return runner.ReadResult{Stdout: []byte(fixtureJSON(kaeJSON, root))}, nil
				}
				if !absolutePath(request.Dir) {
					t.Errorf("tool location used invalid cwd %q", request.Dir)
				}
				return runner.ReadResult{Stdout: []byte(fixtureJSON(claudePlacesJSON, root))}, nil
			})
			presented := false
			a.ConfigureManagementPresentation(func() bool { return presented })
			tt := ui.NewTester(a.ManagementView, 820, 650)
			if a.managementLoading {
				t.Fatal("hidden window started a management read")
			}
			presented = true
			tt.Frame()
			var first context.Context
			select {
			case first = <-started:
			case <-time.After(time.Second):
				t.Fatal("read not started")
			}
			switch change {
			case "project", "invalid project":
				project := filepath.Join(root, "second")
				if change == "invalid project" {
					project = "relative/path"
				}
				a.setProject(project)
				tt.Frame()
				if !a.managementLoading {
					t.Fatal("committing the path did not restart the inventory read")
				}
				receiveUpdate(t, updates)()
			case "account":
				a.SetManagementAccount("codex/main")
			case "section":
				openManagementTab(t, tt, a, "managementAccount")
			case "hidden":
				tt.SetWindowHidden(true)
			case "close":
				a.CloseManagement()
			case "quit":
				a.Close()
			case "demo":
				a.refresh(false)
				receiveUpdate(t, updates)()
			}
			if change == "account" {
				pending := first.Err()
				close(release)
				receiveUpdate(t, updates)()
				if pending != nil || a.management == nil || a.managementLoading {
					t.Fatal("choosing an account during a read cancelled it or dropped its result", pending, a.management == nil, a.managementLoading)
				}
				return
			}
			if change != "hidden before callback" && first.Err() != context.Canceled {
				t.Fatalf("%s did not cancel the previous request: %v", change, first.Err())
			}
			close(release)
			completion := receiveUpdate(t, updates)
			if change == "hidden before callback" {
				presented = false
			}
			completion()
			if change == "project" || change == "invalid project" {
				wantProject := filepath.Join(root, "second")
				if change == "invalid project" {
					wantProject = ""
				}
				if a.management == nil || a.management.Scope.Project != wantProject || a.management.PinsState != "available" || a.managementLoading {
					t.Fatal("late old result overwrote newer context")
				}
				return
			}
			if a.management != nil || a.managementLoading {
				t.Fatal("obsolete or hidden read replaced model", change)
			}
			if change == "hidden before callback" {
				if a.managementCancel != nil {
					t.Fatal("hidden completion retained the cancelled request")
				}
				presented = true
				tt.Frame()
				receiveUpdate(t, updates)()
				if a.management == nil || a.managementLoading {
					t.Fatal("reopening the window did not retry the discarded read")
				}
			}
		})
	}
}

func TestLiveManagementUIReadsAutomaticallyInScope(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "kae")
	a := testApp()
	a.live = true
	a.ManagementAccount = "claude/main"
	requests := make(chan runner.ReadRequest, 12)
	a.Reader, _ = NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		raw := pinJSON
		if request.Args[1] == "kae" {
			raw = kaeJSON
		} else if request.Args[1] == "claude" {
			raw = claudePlacesJSON
		}
		return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root)), Warning: request.Args[1] == "pin"}, nil
	})
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	t.Cleanup(a.Close)
	tt := ui.NewTester(a.ManagementView, 820, 650)
	if _, reading := tt.AccessByRole(ui.RoleStatus, a.text("readingManagement")); !reading || tt.HasText(a.text("notRead")) || tt.HasText("~/.config/kagikae/config.toml") {
		t.Fatal("first visible frame did not show the connected reading in progress")
	}
	tt.Frame()
	tt.Frame()
	receiveUpdate(t, updates)()
	tt.Frame()
	checkRequests := func(project string) {
		t.Helper()
		want := []runner.ReadRequest{
			{Binary: binary, Dir: root, Args: []string{"ls", "pin", "--json"}},
			{Binary: binary, Dir: root, Args: []string{"ls", "kae", "--json"}},
		}
		if project != "" {
			want = append(want, runner.ReadRequest{Binary: binary, Dir: project, Args: []string{"ls", "claude", "--places-only", "--json"}})
			if project != filepath.Join(root, "side-project") {
				// A project with no record asks what applies for both tools.
				want = append(want, runner.ReadRequest{Binary: binary, Dir: project, Args: []string{"ls", "codex", "--places-only", "--json"}})
			}
		}
		var got []runner.ReadRequest
		for len(requests) != 0 {
			got = append(got, <-requests)
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("requests = %+v, want %+v", got, want)
		}
	}
	checkRequests("")
	a.SetManagementAccount("claude/side")
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText("side") {
		t.Fatal("inspected account is missing")
	}
	// The details state the tool's recorded global selection beside the
	// inspected account.
	if a.managementLoading || !tt.HasText(a.text("globalRecorded")+": main") || tt.HasText(a.text("scopeExplanation")) {
		t.Fatal("inspection lost the independent global selection, context or fetched CLI")
	}
	help := a.text("scopeHelp")
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, help); !ok || !node.Focusable || node.Expanded {
		t.Fatal("account selection help must start collapsed and focusable", node)
	}
	if err := tt.Click(help); err != nil {
		t.Fatal(err)
	}
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, help); !ok || !node.Expanded || !tt.HasText(a.text("scopeExplanation")) {
		t.Fatal("account selection help did not expose its explanation", node)
	}
	tt.Key(0, ui.KeyEnter)
	if tt.HasText(a.text("scopeExplanation")) {
		t.Fatal("keyboard activation did not collapse account selection help")
	}
	a.setSessionTool("codex")
	tt.Frame()
	if !tt.HasText(a.text("globalRecorded")+": main") || a.managementLoading || a.ManagementAccount != "claude/side" {
		t.Fatal("the session or places tool changed the inspected account or its global selection")
	}
	a.setSessionTool("claude")
	openManagementTab(t, tt, a, "managementProject")
	if err := tt.Click(a.text("project")); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "side-project")
	tt.Type(filepath.Join(root, "side"))
	if a.managementLoading {
		t.Fatal("typing a path prefix started a read before committing the project")
	}
	tt.Type("-project")
	if a.Project != project || a.managementLoading {
		t.Fatal("project entry did not keep the path pending until Enter")
	}
	tt.Key(0, ui.KeyEnter)
	if !a.managementLoading || !tt.Focused(a.text("project")) || a.management.Scope.Project != "" {
		t.Fatal("Enter did not start reading the selected project while preserving focus and the previous inventory")
	}
	generation := a.managementGeneration
	openManagementTab(t, tt, a, "managementSettings")
	openManagementTab(t, tt, a, "managementProject")
	if !a.managementLoading || a.managementGeneration != generation {
		t.Fatal("Project and Settings did not share the pending read for the same scope")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	checkRequests(project)
	if a.management == nil || a.management.Scope.Tool != "claude" || a.management.ObservedAt != testNow {
		t.Fatal("automatic reading lost selected scope or observation time")
	}
	bindingsLabel := fmt.Sprintf(a.text("projectBindingsCount"), len(a.management.Pins))
	before, visible := tt.Access(bindingsLabel)
	if err := tt.Click(a.text("refreshProject")); err != nil {
		t.Fatal(err)
	}
	during, stillVisible := tt.Access(bindingsLabel)
	if !a.managementLoading || !visible || !stillVisible || before.Bounds != during.Bounds {
		t.Fatal("refreshing the same project must preserve the bindings control position", before.Bounds, during.Bounds)
	}
	if link, shown := tt.AccessByRole(ui.RoleButton, a.text("inspectAccount")+" · claude / side"); !shown || !link.Disabled {
		t.Fatal("the remembered binding account should stay visible and disabled during refresh", link)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	checkRequests(project)
	for _, text := range []string{a.text("partial"), filepath.Join(root, "recorded-store"), a.text("storeUninspected")} {
		if !tt.HasText(text) {
			t.Fatalf("live management omitted %q", text)
		}
	}
	// The tool places sit in Settings, below the app's own settings.
	tt.SetSize(820, 1600)
	openManagementTab(t, tt, a, "managementSettings")
	label := a.text("toolReadingDetails")
	placePath := filepath.Join(root, "side-project", ".claude")
	scope := a.text("resultScope") + ": claude / " + a.Project
	at := a.text("observed") + ": " + testNow.Local().Format("01/02 15:04")
	if !tt.HasText(a.text("missing")) || tt.HasText(placePath) || tt.HasText(scope) || tt.HasText(at) {
		t.Fatal("matching results must keep availability visible and exact paths and provenance collapsed")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, label); !ok || !node.Expanded || !tt.HasText(placePath) || !tt.HasText(scope) || !tt.HasText(at) {
		t.Fatal("reading details lost exact paths or original provenance", node)
	}
	if strings.Count(strings.Join(tt.Texts(), "\n"), a.text("missing")) != 1 {
		t.Fatal("reading details must replace the summary without duplicating the missing status")
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasText(placePath) || !tt.Focused(label) {
		t.Fatal("Escape did not collapse reading details and return focus to its disclosure")
	}
	openManagementTab(t, tt, a, "managementSettings")
	if tt.HasText(filepath.Join(root, "config-directory")) {
		t.Fatal("app exposed its configuration directory before disclosure")
	}
	if err := tt.Click(a.text("settingsLocation")); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(filepath.Join(root, "config-directory")) {
		t.Fatal("app omitted its configuration directory")
	}
	// The places do not depend on the selected account: choosing another one
	// keeps the reading current.
	a.SetManagementAccount("claude/main")
	tt.Frame()
	if a.managementLoading || tt.HasText(a.text("oldScope")) {
		t.Fatal("changing the account made the places reading old or read it again")
	}
	a.setProject(filepath.Join(root, "second"))
	tt.Frame()
	if !a.managementLoading || !tt.HasText(a.text("oldScope")) || !tt.HasText(scope) || !tt.HasText(at) {
		t.Fatal("changed project did not keep the previous reading's scope and time visible during refresh")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	checkRequests(a.Project)
	if tt.HasText(a.text("oldScope")) || a.management.Scope.Project != a.Project {
		t.Fatal("replacement reading did not take the selected scope")
	}
	openManagementTab(t, tt, a, "managementProject")
	if err := tt.Click(a.text("project")); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(filepath.Join(root, "third"))
	tt.Key(0, ui.KeyTab)
	if !a.managementLoading || tt.Focused(a.text("project")) {
		t.Fatal("leaving the project field did not commit and read the edited absolute path")
	}
	receiveUpdate(t, updates)()
	checkRequests(filepath.Join(root, "third"))
}

func fixtureJSON(raw, root string) string {
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return raw
	}
	var rewrite func(any) any
	rewrite = func(value any) any {
		switch v := value.(type) {
		case string:
			if strings.HasPrefix(v, "/fixture/") {
				return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(v, "/fixture/")))
			}
		case []any:
			for i := range v {
				v[i] = rewrite(v[i])
			}
		case map[string]any:
			for key, item := range v {
				v[key] = rewrite(item)
			}
		}
		return value
	}
	result, _ := json.Marshal(rewrite(value))
	return string(result)
}

func TestOverviewCloseKeepsManagementUsable(t *testing.T) {
	root := t.TempDir()
	a := testApp()
	a.live = true
	a.ManagementAccount = "claude/main"
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	a.Reader, _ = NewReader(filepath.Join(root, "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		raw := pinJSON
		switch request.Args[1] {
		case "account":
			close(started)
			<-release
			raw = accountJSON
		case "kae":
			raw = kaeJSON
		}
		return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root))}, nil
	})
	a.refresh(true)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("overview read not started")
	}
	a.CloseOverview()
	if a.loading || a.closed {
		t.Fatal("closing overview left loading or ended management lifetime")
	}
	a.readManagement()
	receiveUpdate(t, updates)()
	if a.management == nil || a.managementLoading {
		t.Fatal("management could not read after overview closed")
	}
	result := a.management
	close(release)
	receiveUpdate(t, updates)()
	if a.management != result || a.loading {
		t.Fatal("late cancelled overview read changed management")
	}
	a.CloseManagement()
	a.readManagement()
	receiveUpdate(t, updates)()
	if a.managementLoading || a.management == nil {
		t.Fatal("closed management could not be reopened and read")
	}
	a.Close()
	a.readManagement()
	if a.managementLoading || a.loading {
		t.Fatal("app close left pending loading state")
	}
}

func TestManagementReadDoesNotRequireAccountRead(t *testing.T) {
	root := t.TempDir()
	a := testApp()
	a.ManagementAccount = "claude/main"
	a.Project = filepath.Join(root, "side-project")
	commands := []string{}
	a.Reader, _ = NewReader(filepath.Join(root, "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		command := strings.Join(request.Args, " ")
		commands = append(commands, command)
		raw := pinJSON
		switch command {
		case "ls kae --json":
			raw = kaeJSON
		case "ls claude --places-only --json":
			raw = claudePlacesJSON
		case "ls account --json":
			raw = strings.Replace(accountJSON, `{"schema_version":1,`, `{"schema_version":1,"claude_plaintext_fallback":["/fixture/home/.claude/.credentials.json"],`, 1)
		}
		return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root))}, nil
	})
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	tt := ui.NewTester(a.ManagementView, 820, 650)
	if len(commands) != 0 || !tt.HasText(a.text("managementDemo")) {
		t.Fatal("opening management read CLI")
	}
	if err := tt.Click(a.text("readManagement")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	want := []string{"ls pin --json", "ls kae --json", "ls claude --places-only --json"}
	if !reflect.DeepEqual(commands, want) || a.live || !a.managementCLI || a.management.Scope.Tool != "claude" {
		t.Fatal("management read required or invented an account", commands)
	}
	for _, text := range []string{a.text("managementDemo"), a.text("globalRecorded") + ": main", a.text("authSoon") + " 2d"} {
		if tt.HasText(text) {
			t.Fatal("tool-only CLI view exposed synthetic account details", text)
		}
	}
	if !tt.HasText("claude / side") {
		t.Fatal("tool-only view lost unknown attribution or CLI binding")
	}
	openManagementTab(t, tt, a, "managementSettings")
	if !tt.HasText(a.text("sourceChoiceDemo")) || !tt.HasText(a.text("liveCompact")) {
		t.Fatal("App settings should distinguish demo quota from CLI configuration locations")
	}
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText(a.text("accountNotRead")) {
		t.Fatal("tool-only view lost unknown account attribution")
	}
	openManagementTab(t, tt, a, "managementSessions")
	if tt.HasText(a.text("globalRecorded") + ": main") {
		t.Fatal("tool-only management inferred a global account before inventory was read")
	}
	openManagementTab(t, tt, a, "managementAccount")
	a.refresh(true)
	receiveUpdate(t, updates)()
	tt.Frame()
	if len(commands) != 4 || commands[3] != "ls account --json" || !a.live || a.Accounts[0].Credential != "ok" || a.management != nil {
		t.Fatal("explicit account read was not independent", commands)
	}
	if want := []string{filepath.Join(root, "home", ".claude", ".credentials.json")}; !slices.Equal(a.claudePlaintext, want) {
		t.Fatalf("account read left the plaintext paths %q, want %q", a.claudePlaintext, want)
	}
	a.Reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errors.New("private credential diagnostic")
	}
	a.refresh(true)
	receiveUpdate(t, updates)()
	tt.Frame()
	if !a.failed || !a.live || a.Accounts[0].Credential != "ok" || a.accountObservedAt != testNow {
		t.Fatal("failed account refresh changed source or credential observation")
	}
	a.setSessionTool("codex")
	if a.managementScope().Tool != "codex" {
		t.Fatal("the places scope kept the previous tool or took an account")
	}
}

func TestCLIAccountRowsAndCacheHelp(t *testing.T) {
	const panelHeight = 550
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			a := testApp()
			a.Japanese = japanese
			a.live = true
			a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("layout triggered CLI")
				return runner.ReadResult{}, errRead
			})
			// Density covers ordinary rows; reached-limit layout is checked separately.
			a.Accounts[3].Usage.Windows[0].Used = 99
			a.Accounts[0].Credential = "ok"
			a.Accounts[1].Credential = "expiring"
			a.Accounts[2].Credential = "stale"
			tt := ui.NewTesterWith(a.View, 450, panelHeight, ui.TesterOptions{Dark: dark})
			refreshName := a.text("refreshLive")
			refresh, _ := tt.AccessByRole(ui.RoleButton, refreshName)
			for i := 0; i < 20 && !refresh.Focused; i++ {
				tt.Key(0, ui.KeyTab)
				refresh, _ = tt.AccessByRole(ui.RoleButton, refreshName)
			}
			tt.Advance(time.Second)
			help := a.overviewSourceLabel() + testItemSlash(a.Japanese) + a.text("usedCompact") + "\n" + a.text("cacheHint") + "\n" + a.text("cacheCompact")
			if !refresh.Focused || refresh.Description != help || !tt.HasText(help) {
				t.Fatal("keyboard refresh help must retain policy and attribution", refresh)
			}
			for _, name := range []string{"claude / main", "claude / side", "codex / main", "codex / side", "opencode / main"} {
				row := accountDisclosure(t, a.Japanese, tt, name)
				if row.Offscreen || row.Bounds.H <= 0 || row.Bounds.Y+row.Bounds.H > panelHeight {
					t.Fatalf("CLI row outside account viewport (ja=%v dark=%v) %s row=%+v", japanese, dark, name, row.Bounds)
				}
			}
		}
	}
}

func TestConnectedDemoKeepsCacheHelpOnCLIRead(t *testing.T) {
	a := testApp()
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("focusing help invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	tt := ui.NewTester(a.View, 450, 500)
	demo, _ := tt.AccessByRole(ui.RoleButton, a.text("refresh"))
	name := a.text("readCompact")
	cli, _ := tt.AccessByRole(ui.RoleButton, name)
	help := a.text("cacheHint") + "\n" + a.text("cacheCompact")
	tt.Move(demo.Bounds.X+demo.Bounds.W/2, demo.Bounds.Y+demo.Bounds.H/2)
	tt.Advance(time.Second)
	if tt.HasText(help) {
		t.Fatal("synthetic refresh showed CLI cache help on hover")
	}
	tt.Move(cli.Bounds.X+cli.Bounds.W/2, cli.Bounds.Y+cli.Bounds.H/2)
	tt.Advance(time.Second)
	if !tt.HasText(help) {
		t.Fatal("CLI read omitted its cache help on hover")
	}
	tt.Move(0, 0)
	tt.Advance(time.Second)
	for i := 0; i < 20 && !cli.Focused; i++ {
		tt.Key(0, ui.KeyTab)
		cli, _ = tt.AccessByRole(ui.RoleButton, name)
	}
	tt.Advance(time.Second)
	if demo.Description != a.overviewSourceLabel()+testItemSlash(a.Japanese)+a.text("usedCompact")+"\n"+a.text("refresh") ||
		!cli.Focused || cli.Description != help || !tt.HasText(help) {
		t.Fatal("connected demo showed cache help on the wrong action", demo, cli)
	}
}
