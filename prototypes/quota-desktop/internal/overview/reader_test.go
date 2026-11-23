package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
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
		{"unconnected_tool", "/fixture/side-project", "cursor", pinJSON, kaeJSON, "", false, false, "available", "available", "notRead"},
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
				if calls >= len(expected) || !reflect.DeepEqual(request, expected[calls]) {
					t.Errorf("unexpected request %+v at %d", request, calls)
					return runner.ReadResult{}, errRead
				}
				raw := []string{test.pin, test.kae, test.places}[calls]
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
			result := reader.management(context.Background(), managementScope{Account: test.tool + "/main", Tool: test.tool, Project: test.project})
			wantCalls := 2
			if test.wantPlaces != "notRead" {
				wantCalls = 3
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
	for _, change := range []string{"project", "account", "hide", "close", "demo"} {
		t.Run(change, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.ManagementAccount = "claude/main"
			a.Project = filepath.Join(root, "first")
			started := make(chan struct{})
			release := make(chan struct{})
			updates := make(chan func(), 4)
			a.Publish = func(fn func()) { updates <- fn }
			calls := 0
			a.Reader, _ = NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				if calls == 1 {
					close(started)
					<-release
				}
				switch strings.Join(request.Args, " ") {
				case "ls pin --json":
					return runner.ReadResult{Stdout: []byte(fixtureJSON(pinJSON, root))}, nil
				case "ls kae --json":
					return runner.ReadResult{Stdout: []byte(fixtureJSON(kaeJSON, root))}, nil
				}
				return runner.ReadResult{Stdout: []byte(fixtureJSON(claudePlacesJSON, root))}, nil
			})
			a.readManagement()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("read not started")
			}
			switch change {
			case "project":
				a.setProject(filepath.Join(root, "second"))
				a.readManagement()
				receiveUpdate(t, updates)()
			case "account":
				a.SetManagementAccount("codex/main")
			case "hide":
				a.CloseManagement()
			case "close":
				a.Close()
			case "demo":
				a.refresh(false)
				receiveUpdate(t, updates)()
			}
			close(release)
			receiveUpdate(t, updates)()
			if change == "project" {
				if a.management == nil || a.management.Scope.Project != filepath.Join(root, "second") || a.managementLoading {
					t.Fatal("late old result overwrote newer context")
				}
				return
			}
			if a.management != nil || a.managementLoading {
				t.Fatal("obsolete or hidden read replaced model", change)
			}
		})
	}
}

func TestLiveManagementUIIsManualAndScoped(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "kae")
	a := testApp()
	a.live = true
	a.ManagementAccount = "claude/main"
	calls := 0
	a.Reader, _ = NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls++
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
	tt := ui.NewTester(a.ManagementView, 820, 650)
	if calls != 0 || !tt.HasText(a.text("notRead")) || tt.HasText("~/.config/kagikae/config.toml") {
		t.Fatal("view auto-read or mixed fixture data")
	}
	a.SetManagementAccount("claude/side")
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText("side") {
		t.Fatal("inspected account is missing")
	}
	openManagementTab(t, tt, a, "managementTool")
	if calls != 0 || !tt.HasText(a.text("globalRecorded")+": main") || !tt.HasText(a.text("scopeExplanation")) {
		t.Fatal("inspection lost the independent global selection, context or fetched CLI")
	}
	a.setManagementTool("codex")
	tt.Frame()
	if !tt.HasText(a.text("globalRecorded")+": main") || calls != 0 {
		t.Fatal("global selection depended on the inspected account's tool")
	}
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText(a.text("accountNotRead")) {
		t.Fatal("another tool inherited the original account")
	}
	a.setManagementTool("claude")
	openManagementTab(t, tt, a, "managementProject")
	if err := tt.Click(a.text("project")); err != nil {
		t.Fatal(err)
	}
	tt.Type(filepath.Join(root, "side-project"))
	if a.Project != filepath.Join(root, "side-project") || calls != 0 {
		t.Fatal("project entry fetched CLI")
	}
	if err := tt.Click(a.text("readManagement")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if calls != 3 || a.management == nil || a.management.Scope.Account != "claude/side" || a.management.ObservedAt != testNow {
		t.Fatal("manual read scope lost")
	}
	if err := tt.Click(fmt.Sprintf(a.text("projectBindingsCount"), len(a.management.Pins))); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{a.text("partial"), filepath.Join(root, "recorded-store"), a.text("storeUninspected")} {
		if !tt.HasText(text) {
			t.Fatalf("live management omitted %q", text)
		}
	}
	openManagementTab(t, tt, a, "managementTool")
	for _, text := range []string{filepath.Join(root, "side-project", ".claude"), a.text("missing")} {
		if !tt.HasText(text) {
			t.Fatalf("tool places omitted %q", text)
		}
	}
	label := a.text("toolReadingDetails")
	scope := a.text("resultScope") + ": claude/side / " + a.Project
	at := a.text("observed") + ": " + testNow.Format(time.RFC3339)
	if tt.HasText(scope) || tt.HasText(at) {
		t.Fatal("matching results expanded provenance by default")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, label); !ok || !node.Expanded || !tt.HasText(scope) || !tt.HasText(at) {
		t.Fatal("reading details lost the original provenance", node)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	openManagementTab(t, tt, a, "managementApp")
	if !tt.HasText(filepath.Join(root, "config-directory")) || !tt.HasText(a.text("readOnlyLimits")) {
		t.Fatal("app omitted its configuration directory or feature limits")
	}
	openManagementTab(t, tt, a, "managementTool")
	a.setProject(filepath.Join(root, "second"))
	tt.Frame()
	if calls != 3 || !tt.HasText(a.text("oldScope")) || !tt.HasText(scope) || tt.HasText(at) {
		t.Fatal("changed project silently reused previous scope")
	}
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
			raw = accountJSON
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
	if !reflect.DeepEqual(commands, want) || a.live || !a.managementCLI || a.management.Scope.Account != "" {
		t.Fatal("management read required or invented an account", commands)
	}
	for _, text := range []string{a.text("managementDemo"), a.text("globalRecorded") + ": main", a.text("authSoon") + " 2d"} {
		if tt.HasText(text) {
			t.Fatal("tool-only CLI view exposed synthetic account details", text)
		}
	}
	if err := tt.Click(fmt.Sprintf(a.text("projectBindingsCount"), len(a.management.Pins))); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("claude / side") {
		t.Fatal("tool-only view lost unknown attribution or CLI binding")
	}
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText(a.text("accountNotRead")) {
		t.Fatal("tool-only view lost unknown account attribution")
	}
	openManagementTab(t, tt, a, "managementTool")
	if !tt.HasText(a.text("globalRecorded") + ": " + a.text("globalUnknown")) {
		t.Fatal("tool-only management inferred a global account before inventory was read")
	}
	a.refresh(true)
	receiveUpdate(t, updates)()
	tt.Frame()
	if len(commands) != 4 || commands[3] != "ls account --json" || !a.live || a.Accounts[0].Credential != "ok" || a.management != nil {
		t.Fatal("explicit account read was not independent", commands)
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
	a.setManagementTool("codex")
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText(a.text("accountNotRead")) || a.managementScope().Account != "" {
		t.Fatal("different tool was paired with selected account")
	}
}

func TestCLIAccountRowsAndCacheHelp(t *testing.T) {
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
			tt := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Dark: dark})
			status := a.text("liveCompact") + " / " + a.text("usedCompact")
			source, ok := tt.Access(status)
			if !ok || source.Description != a.text("cacheCompact") || tt.HasText(a.text("cacheCompact")) {
				t.Fatal("source help or initial row layout lost", source)
			}
			tt.Move(source.Bounds.X+source.Bounds.W/2, source.Bounds.Y+source.Bounds.H/2)
			tt.Advance(time.Second)
			if !tt.HasText(a.text("cacheCompact")) {
				t.Fatal("source hover omitted original attribution")
			}
			tt.Move(0, 0)
			tt.Advance(time.Second)
			refreshName := a.text("refreshLive")
			refresh, _ := tt.AccessByRole(ui.RoleButton, refreshName)
			for i := 0; i < 20 && !refresh.Focused; i++ {
				tt.Key(0, ui.KeyTab)
				refresh, _ = tt.AccessByRole(ui.RoleButton, refreshName)
			}
			tt.Advance(time.Second)
			help := a.text("cacheHint") + "\n" + a.text("cacheCompact")
			if !refresh.Focused || refresh.Description != help || !tt.HasText(help) {
				t.Fatal("keyboard refresh help must retain policy and attribution", refresh)
			}
			for _, name := range []string{"claude / main", "claude / side", "codex / main", "codex / side", "cursor / main"} {
				row := accountDisclosure(t, tt, name)
				if row.Offscreen || row.Bounds.H <= 0 || row.Bounds.Y+row.Bounds.H > 500 {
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
	if demo.Description != a.text("refresh") || !cli.Focused || cli.Description != help || !tt.HasText(help) {
		t.Fatal("connected demo showed cache help on the wrong action", demo, cli)
	}
}
