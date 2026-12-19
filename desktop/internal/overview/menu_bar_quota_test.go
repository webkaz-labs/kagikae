package overview

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestMenuBarQuotaSettings(t *testing.T) {
	prefs := MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "settings", "menu-bar-quota.json")}
	a := New(true)
	a.ConfigureMenuBarQuota(prefs)
	a.managementSection = managementSettings
	view := ui.NewTester(a.ManagementView, 820, 650)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
	}
	checkChoice := func(mode, target string) {
		t.Helper()
		choice, ok := view.AccessByRole(ui.RoleRadio, mode)
		if !ok || !choice.Checked || (target != "" && !view.HasText(target)) {
			t.Fatalf("missing selection %q, %q: %v", mode, target, view.Texts())
		}
	}
	checkChoice("ロゴのみ", "")
	if a.MenuBarQuota().Enabled || view.HasText("ツールを選択") || view.HasText("アカウントを選択") {
		t.Fatal("logo only must hide the target picker")
	}
	notifications := 0
	a.MenuBarQuotaChanged = func() { notifications++ }
	click("グローバル")
	checkChoice("グローバル", "ツールを選択")
	if a.MenuBarQuota().Enabled || notifications != 0 {
		t.Fatal("choosing the mode saved a target before the tool was chosen")
	}
	click("ツールを選択")
	if count := strings.Count(strings.Join(view.Texts(), "\n"), "codex/main"); count != 1 {
		t.Fatalf("global picker duplicated a tool: %v", view.Texts())
	}
	if view.HasText("cursor") {
		t.Fatalf("global picker offers cursor: %v", view.Texts())
	}
	click("codex/main")
	checkChoice("グローバル", "codex/main")
	active := a.MenuBarQuota().Periods
	if active != [2]MenuBarQuotaGauge{{true, 34}, {true, 62}} {
		t.Fatalf("global mode did not show the selected account's quota: %v", active)
	}

	click("固定")
	checkChoice("固定", "アカウントを選択")
	if a.menuBarQuotaTarget.Mode != menuBarQuotaActive || notifications != 1 {
		t.Fatal("pending fixed selection replaced the saved global setting")
	}
	click("アカウントを選択")
	click("codex/main")
	checkChoice("固定", "codex/main")
	if a.MenuBarQuota().Periods != active {
		t.Fatal("the same account must have the same gauges in either mode")
	}
	click("グローバル")
	a.HideManagement()
	view.Frame()
	checkChoice("固定", "codex/main")

	for i := range a.Accounts {
		if a.Accounts[i].Tool == "codex" {
			a.Accounts[i].Active = a.Accounts[i].Name == "side"
		}
	}
	view.Frame()
	checkChoice("固定", "codex/main")
	click("グローバル")
	click("ツールを選択")
	click("codex/side")
	checkChoice("グローバル", "codex/side")
	for i := range a.Accounts {
		if a.Accounts[i].Tool == "codex" {
			a.Accounts[i].Active = a.Accounts[i].Name == "main"
		}
	}
	view.Frame()
	checkChoice("グローバル", "codex/main")
	reopened := New(true)
	reopened.ConfigureMenuBarQuota(prefs)
	reopened.managementSection = managementSettings
	restored := ui.NewTester(reopened.ManagementView, 820, 650)
	choice, ok := restored.AccessByRole(ui.RoleRadio, "グローバル")
	if !ok || !choice.Checked || !restored.HasText("codex/main") {
		t.Fatal("saved global choice did not restore")
	}
	reopened.Accounts = nil
	restored.Frame()
	if !restored.HasText("codex") {
		t.Fatal("saved global tool vanished before the account list loaded")
	}

	click("ロゴのみ")
	checkChoice("ロゴのみ", "")
	if notifications != 4 || a.MenuBarQuota().Enabled {
		t.Fatalf("final setting or change notifications incorrect: %+v, %d", a.MenuBarQuota(), notifications)
	}
	for path, want := range map[string]os.FileMode{prefs.Path: 0o600, filepath.Dir(prefs.Path): 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has permissions %o, want %o", path, info.Mode().Perm(), want)
		}
	}
}

func TestMenuBarQuotaDisplayPersistsIndependentlyOfAccount(t *testing.T) {
	a := New(true)
	prefs := MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar-quota.json")}
	legacy := `{"schema_version":1,"mode":"fixed","tool":"codex","account":"main"}`
	if err := os.WriteFile(prefs.Path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ConfigureMenuBarQuota(prefs)
	target := menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: "main"}
	a.managementSection = managementSettings
	view := ui.NewTester(a.ManagementView, 820, 650)
	choice, ok := view.AccessByRole(ui.RoleRadio, "白黒")
	if !ok || !choice.Checked || a.MenuBarQuota().Colored {
		t.Fatal("legacy preference did not default to monochrome")
	}
	choice, ok = view.AccessByRole(ui.RoleRadio, "使用済み")
	if !ok || !choice.Checked || a.MenuBarQuota().Remaining {
		t.Fatal("legacy preference did not default to used quota")
	}
	notifications := 0
	a.MenuBarQuotaChanged = func() { notifications++ }
	if err := view.Click("カラー"); err != nil {
		t.Fatal(err)
	}
	if !a.MenuBarQuota().Colored || a.menuBarQuotaTarget != target || notifications != 1 {
		t.Fatal("changing color changed the target or did not update the tray")
	}
	used := a.MenuBarQuota()
	if !strings.Contains(used.Description, "5h 34% 使用") {
		t.Fatal("default tooltip does not show the amount used:", used.Description)
	}
	if err := view.Click("残り"); err != nil {
		t.Fatal(err)
	}
	left := a.MenuBarQuota()
	if !left.Remaining || !left.Colored || left.Periods != used.Periods || a.menuBarQuotaTarget != target || notifications != 2 {
		t.Fatalf("changing the bar fill changed usage, color or target, or did not refresh the tray: %+v", left)
	}
	if !strings.Contains(left.Description, "5h 66% 残り") {
		t.Fatal("remaining tooltip does not show the amount left:", left.Description)
	}
	a.Accounts[2].Usage.Windows[0].Used = 99.5
	if got := a.MenuBarQuota().Description; !strings.Contains(got, "5h <1% 残り") {
		t.Fatal("tooltip rounded positive remaining capacity to zero:", got)
	}
	var previousVersion struct {
		Version int  `json:"schema_version"`
		Colored bool `json:"colored,omitempty"`
		menuBarQuotaTarget
	}
	data, err := os.ReadFile(prefs.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &previousVersion, json.RejectUnknownMembers(true)); err != nil ||
		previousVersion.menuBarQuotaTarget != target || !previousVersion.Colored {
		t.Fatalf("previous app version lost the account or color: %+v, %v", previousVersion, err)
	}
	a.setMenuBarQuotaTarget(menuBarQuotaTarget{Mode: menuBarQuotaLogo})
	if a.MenuBarQuota().Colored {
		t.Fatal("logo-only mode used the gauge color")
	}
	a.setMenuBarQuotaTarget(menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	a.ConfigureMenuBarQuota(prefs)
	if got := a.MenuBarQuota(); !got.Colored || !got.Remaining || a.menuBarQuotaTarget.Mode != menuBarQuotaActive {
		t.Fatal("changing the target or reloading lost the saved bar settings")
	}
}

func TestMenuBarQuotaPickerKeepsKeyboardChoiceOnRefresh(t *testing.T) {
	a := New(true)
	a.ConfigureMenuBarQuota(MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar-quota.json")})
	a.managementSection = managementSettings
	view := ui.NewTester(a.ManagementView, 560, 500)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
	}
	accounts := a.Accounts
	click("グローバル")
	click("ツールを選択")
	view.Key(0, ui.KeyHome)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyDown) // Codex, after Antigravity and Claude.
	a.Accounts = nil
	view.Frame()
	view.Key(0, ui.KeyEnter)
	if target := a.menuBarQuotaTarget; target.Mode != menuBarQuotaActive || target.Tool != "codex" {
		t.Fatalf("keyboard selection changed after the account data went away: %+v", target)
	}

	a.Accounts = accounts
	view.Frame()
	click("固定")
	click("アカウントを選択")
	view.Key(0, ui.KeyHome)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyDown) // codex/main, after the two Claude accounts.
	a.Accounts = accounts[2:]
	view.Frame()
	view.Key(0, ui.KeyEnter)
	if target := a.menuBarQuotaTarget; target.Mode != menuBarQuotaActive || target.Tool != "codex" {
		t.Fatalf("refreshing the open fixed picker committed a different account: %+v", target)
	}
}

func TestMenuBarQuotaPreferenceValidation(t *testing.T) {
	prefs := MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar-quota.json")}
	a := New(false)
	a.ConfigureMenuBarQuota(prefs)
	account := strings.Repeat("a", 128)
	target := menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: account}
	a.setMenuBarQuotaTarget(target)
	a.ConfigureMenuBarQuota(prefs)
	if got := a.MenuBarQuota(); !got.Enabled || !strings.Contains(got.Description, "codex/"+account) {
		t.Fatalf("long missing account did not survive reload: %+v", got)
	}
	for _, raw := range []string{
		`{"mode":"active","tool":"codex"}`,
		`{"schema_version":"1","mode":"active","tool":"codex"}`,
		`{"schema_version":2,"mode":"active","tool":"codex"}`,
		`{"schema_version":1,"mode":"active","mode":"logo","tool":"codex"}`,
		`{"schema_version":1,"mode":"active","tool":"codex","typo":true}`,
		`{"schema_version":1,"mode":"fixed","tool":"codex","account":"../main"}`,
	} {
		if err := os.WriteFile(prefs.Path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		a.ConfigureMenuBarQuota(prefs)
		if a.MenuBarQuota().Enabled || a.menuBarQuotaNotice != "menuBarQuotaReadFailed" {
			t.Errorf("accepted invalid preference %s", raw)
		}
	}

	for _, hidden := range []menuBarQuotaTarget{{Mode: menuBarQuotaActive, Tool: "cursor"}, {Mode: menuBarQuotaFixed, Tool: "cursor", Account: "main"}} {
		if hidden.valid() {
			t.Errorf("a hidden tool is a valid target: %+v", hidden)
		}
	}
	// A saved target naming a hidden tool falls back to the default silently and keeps the other settings.
	if err := os.WriteFile(prefs.Path, []byte(`{"schema_version":1,"mode":"active","tool":"cursor","colored":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ConfigureMenuBarQuota(prefs)
	if a.MenuBarQuota().Enabled || a.menuBarQuotaNotice != "" || !a.menuBarQuotaColored || a.menuBarQuotaTarget.Mode != menuBarQuotaLogo {
		t.Fatalf("a saved cursor target was not dropped silently: %+v notice %q", a.menuBarQuotaTarget, a.menuBarQuotaNotice)
	}

	a.setMenuBarQuotaTarget(target)
	blocked := MenuBarQuotaPreferences{Path: t.TempDir()}
	a.ConfigureMenuBarQuota(blocked)
	a.MenuBarQuotaChanged = func() { t.Error("save failure triggered notification") }
	a.setMenuBarQuotaTarget(target)
	if a.MenuBarQuota().Enabled || a.menuBarQuotaNotice != "menuBarQuotaSaveFailed" {
		t.Fatal("save failure changed the effective target or omitted its warning")
	}
}

func TestMenuBarQuotaEffectiveSelection(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	for _, tc := range []struct {
		name string
		edit func(*App)
		want [2]MenuBarQuotaGauge
		desc string
	}{
		{"shared", func(a *App) {}, [2]MenuBarQuotaGauge{{true, 99.99}, {}}, "codex/main"},
		{"isolated", func(a *App) {
			for i := range a.Accounts {
				a.Accounts[i].setGlobalSelection(map[string]string{"codex": "side"})
			}
			setFixtureSwitchSelection(a.Accounts, "codex", "side", switchIsolated)
		}, [2]MenuBarQuotaGauge{{}, {true, 0}}, "codex/side"},
		{"ambiguous shared", func(a *App) {
			a.Accounts[1].Active = true
			setFixtureSwitchSelection(a.Accounts, "codex", "", switchShared)
		}, [2]MenuBarQuotaGauge{}, "codex · Unknown"},
		{"unknown mode", func(a *App) {
			for i := range a.Accounts {
				a.Accounts[i].setGlobalSelection(nil)
				a.Accounts[i].setCLISelection(nil)
			}
		}, [2]MenuBarQuotaGauge{}, "codex · Unknown"},
		{"failed CLI", func(a *App) { a.failed = true }, [2]MenuBarQuotaGauge{{true, 99.99}, {}}, "codex/main · Previous"},
		{"failed CLI without a confirmed selection", func(a *App) { a.failed, a.accountPartial = true, true }, [2]MenuBarQuotaGauge{}, "codex · Unknown"},
		{"CLI intent", func(a *App) { a.live, a.cliIntent = false, true }, [2]MenuBarQuotaGauge{}, "codex · Unknown"},
		{"connected demo view", func(a *App) { a.live, a.Reader = false, &Reader{} }, [2]MenuBarQuotaGauge{}, "codex · Unknown"},
		{"demo", func(a *App) { a.live = false }, [2]MenuBarQuotaGauge{{true, 99.99}, {}}, "Demo · codex/main"},
		{"unverified pre-switch", func(a *App) { a.switchUsageAfter = now }, [2]MenuBarQuotaGauge{}, "codex/main · Unknown"},
		{"switch target's cached account reading", func(a *App) {
			a.switchUsageAfter = now
			a.Accounts[0].Active, a.Accounts[1].Active = false, true
			setFixtureSwitchSelection(a.Accounts, "codex", "side", switchShared)
			reading := *a.Accounts[1].Usage
			reading.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
			a.Accounts[1].Usage = &reading
		}, [2]MenuBarQuotaGauge{{}, {true, 0}}, "codex/side · Previous · 7d 0% used"},
		{"fixed", func(a *App) {
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: "side"}
		}, [2]MenuBarQuotaGauge{{}, {true, 0}}, "codex/side"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := New(false)
			candidate.Now = a.Now
			candidate.menuBarQuotaPrefs = a.menuBarQuotaPrefs
			candidate.menuBarQuotaTarget = a.menuBarQuotaTarget
			candidate.live = true
			candidate.Accounts = append([]Account(nil), a.Accounts...)
			tc.edit(candidate)
			got := candidate.MenuBarQuota()
			if !got.Enabled || got.Periods != tc.want || !strings.Contains(got.Description, tc.desc) ||
				got.Previous != (tc.name == "switch target's cached account reading" || tc.name == "failed CLI") {
				t.Fatalf("got %+v, want %v and %q", got, tc.want, tc.desc)
			}
			if tc.name == "isolated" || tc.name == "fixed" {
				if got.Omitted != [2]bool{true, false} || got.NeedsRead || !strings.Contains(got.Description, "No 5h data in this reading") {
					t.Fatalf("unreported five-hour window was treated as a missing expected gauge: %+v", got)
				}
			}
		})
	}
}

func TestMenuBarQuotaWindowBoundaries(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	reading := a.Accounts[0].Usage
	short := reading.Windows[0]
	short.ResetsAt = now.Add(time.Minute)
	long := a.Accounts[1].Usage.Windows[0]
	long.Used = 100
	reading.Windows = []Window{short, long}
	a.Collector = &Collector{}
	a.collectionState = "stopped"
	got := a.MenuBarQuota()
	if got.Periods != [2]MenuBarQuotaGauge{{true, 99.99}, {true, 100}} || !got.NextChange.Equal(short.ResetsAt) ||
		!strings.Contains(got.Description, "5h <100% used · 7d 100% used") ||
		!strings.Contains(got.Description, "Collection off") {
		t.Fatalf("stopped collection lost valid readings or reset boundary: %+v", got)
	}
	for _, tc := range []struct {
		name    string
		windows []Window
	}{
		{"duplicate", []Window{short, short, long}},
		{"duplicate with an elapsed window", []Window{{ID: "five_hour", Used: 50, ResetsAt: now}, short, long}},
		{"elapsed", []Window{{ID: "five_hour", Used: 50, ResetsAt: now}, long}},
		{"invalid percent", []Window{{ID: "five_hour", Used: math.NaN(), ResetsAt: short.ResetsAt}, long}},
		{"generic window", []Window{{ID: "window_300", Used: 50, Minutes: 300, ResetsAt: short.ResetsAt}, long}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reading.Windows = tc.windows
			got := a.MenuBarQuota()
			if got.Periods != [2]MenuBarQuotaGauge{{}, {true, 100}} || !got.NextChange.Equal(now.Add(9*time.Minute)) {
				t.Fatalf("bad 5h window affected 7d: %+v", got)
			}
		})
	}
	reading.Windows = []Window{{ID: "five_hour", Used: 100}, long}
	if got := a.MenuBarQuota(); got.Periods != [2]MenuBarQuotaGauge{{true, 100}, {true, 100}} ||
		!got.NextChange.Equal(now.Add(9*time.Minute)) {
		t.Fatalf("exhausted window with unknown reset lost its freshness deadline: %+v", got)
	}
	staleTime := func(want time.Time) {
		t.Helper()
		got := a.MenuBarQuota()
		if got.Periods != [2]MenuBarQuotaGauge{} || !got.NextChange.IsZero() ||
			!strings.Contains(got.Description, "Stale reading") ||
			!strings.Contains(got.Description, want.Local().Format("2006-01-02 15:04:05")) {
			t.Fatalf("stale reading lost its time or retained a gauge: %+v", got)
		}
	}
	reading.Windows = []Window{short, long}
	reading.Windows[0].ResetsAt, reading.Windows[1].ResetsAt = now, now
	staleTime(reading.ObservedAt)
	reading.Windows[0] = short
	reading.ObservedAt = now.Add(-10 * time.Minute)
	cached := a.MenuBarQuota()
	if cached.Previous || !cached.NeedsRead || cached.Periods != [2]MenuBarQuotaGauge{{true, 99.99}, {}} ||
		!cached.NextChange.Equal(now.Add(time.Minute)) || strings.Contains(cached.Description, " · Previous · ") {
		t.Fatalf("expected the unreset window to stay visible while the tray requests a read: %+v", cached)
	}
	for _, at := range []time.Time{{}, now.Add(time.Second)} {
		reading.ObservedAt = at
		if got := a.MenuBarQuota(); got.Periods != [2]MenuBarQuotaGauge{} || !got.NextChange.IsZero() {
			t.Errorf("usable gauges with invalid observation time %v: %+v", at, got)
		}
	}
	reading.ObservedAt = now.Add(-time.Minute)
	reading.Source = "local"
	reading.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown", RecordedAt: quotaRecordTime{now.Add(-10 * time.Minute)}}
	if got := a.MenuBarQuota(); got.Previous || !got.NeedsRead || !got.NextChange.Equal(now.Add(time.Minute)) {
		t.Fatalf("recent file timestamp deferred the recheck of an older quota record: %+v", got)
	}

	reading.ObservedAt = now.Add(-time.Minute)
	reading.Observation.RecordedAt = quotaRecordTime{reading.ObservedAt.Add(900 * time.Millisecond)}
	reading.Windows = []Window{{ID: "five_hour", Used: 50, ResetsAt: now.Add(time.Hour)}}
	if got := a.MenuBarQuota(); !got.NextChange.Equal(now.Add(9 * time.Minute)) {
		t.Fatalf("an exact record must not extend its file's freshness: %+v", got)
	}
	a.Now = func() time.Time { return now.Add(9 * time.Minute) }
	if got := a.MenuBarQuota(); !got.NextChange.Equal(now.Add(59 * time.Minute)) {
		t.Fatalf("an exact record must not extend the file's display deadline: %+v", got)
	}
}

func TestMenuBarQuotaUpdatesFromManagedCodexWatch(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	a.Collector = &Collector{enabled: true, process: &refreshableFakeWatch{fakeWatch: newFakeWatch()}}
	a.collectionState = "collecting"
	a.Accounts = a.Accounts[:1]
	row := &a.Accounts[0]
	reset := now.Add(5 * 24 * time.Hour)
	row.Usage = &Reading{
		Source: "cache", ObservedAt: now.Add(-8 * time.Minute), Observation: &Observation{Delivery: "cache_replay", TimeBasis: "unknown"},
		Windows: []Window{{ID: "seven_day", Minutes: 10080, Used: 48, ResetsAt: reset}},
	}
	a.accountObservedAt = now
	if !a.overviewNeedsRead(now) {
		t.Fatal("opening a recent cached Codex row skipped the owned watch refresh")
	}
	raw := fmt.Sprintf(`{"schema_version":1,"event":"snapshot","phase":"complete","refresh_projection":true,"observed_at":%q,"selection_state":"known","global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"main"}],"accounts":[{"tool":"codex","account":"main","active":true,"state":"sampled","forecasts":[],"usage":{"source":"app_server","observed_at":%q,"observation":{"delivery":"remote_response","time_basis":"client_response","at":%q},"windows":[{"id":"seven_day","minutes":10080,"used_percent":51,"resets_at":%q}]}}]}`, now.Format(time.RFC3339), now.Format(time.RFC3339), now.Format(time.RFC3339), reset.Format(time.RFC3339))
	snapshot, err := decodeQuota(cliJSON(t, []byte(raw)))
	if err != nil || snapshot.validLocalOnly() {
		t.Fatalf("watch decode %v, local-only %v", err, snapshot.validLocalOnly())
	}
	a.applyQuota(snapshot)
	status := a.MenuBarQuota()
	if a.overviewNeedsRead(now) || status.Periods != [2]MenuBarQuotaGauge{{}, {true, 51}} || !status.Omitted[0] ||
		!strings.Contains(status.Description, a.text("quotaAppServerReceived")) || !strings.Contains(status.Description, now.Local().Format(localDateTimeSeconds)) ||
		!a.quotaAuthenticationAt(a.Accounts[0], now).IsZero() {
		t.Fatalf("resident overview: %+v", status)
	}
}

func TestMenuBarQuotaDisplayAgeAndRecheck(t *testing.T) {
	a, observed := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	reading := a.Accounts[0].Usage
	reading.ObservedAt = observed
	reading.Windows[0].ResetsAt = observed.Add(90 * time.Minute)
	reading.Windows = append(reading.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 62})
	withCLIDeadlines(reading, observed)
	for _, tc := range []struct {
		name                               string
		age, next                          time.Duration
		periods                            [2]MenuBarQuotaGauge
		needsRead, prior, appServerReceipt bool
	}{
		// The weekly window has no reset; once due it stays as a previous value.
		{"before recheck", 9 * time.Minute, 10 * time.Minute, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, false, false, false},
		{"recheck due", 10 * time.Minute, time.Hour, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, true, false, false},
		{"50-minute-old cache", 50 * time.Minute, time.Hour, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, true, false, false},
		{"display deadline", time.Hour, 90 * time.Minute, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, true, true, false},
		{"reset deadline", 90 * time.Minute, 0, [2]MenuBarQuotaGauge{{}, {true, 62}}, true, true, false},
		{"App Server receipt before recheck", 9 * time.Minute, 10 * time.Minute, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, false, false, true},
		{"App Server receipt after recheck", 10 * time.Minute, 90 * time.Minute, [2]MenuBarQuotaGauge{{true, 99.99}, {true, 62}}, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.appServerReceipt {
				reading.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown", AppServerReceivedAt: quotaRecordTime{observed}}
				withCLIDeadlines(reading, observed)
			}
			a.Now = func() time.Time { return observed.Add(tc.age) }
			var next time.Time
			if tc.next != 0 {
				next = observed.Add(tc.next)
			}
			got := a.MenuBarQuota()
			if got.Periods != tc.periods || got.Previous != tc.prior || got.NeedsRead != tc.needsRead || !got.NextChange.Equal(next) ||
				got.PeriodPrevious != [2]bool{false, tc.needsRead} {
				t.Fatalf("wrong gauges, read state, or next deadline %v: %+v", next, got)
			}
			if strings.Contains(got.Description, " · Previous · ") != tc.prior ||
				strings.Contains(got.Description, a.text("quotaAppServerReceived")) != tc.appServerReceipt ||
				!strings.Contains(got.Description, observed.Local().Format(localDateTimeSeconds)) {
				t.Fatalf("wrong evidence label or observation time: %q", got.Description)
			}
		})
	}
}

func TestMenuBarQuotaRefreshTransitions(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	a.Collector = &Collector{}
	known := func() bool { return a.MenuBarQuota().Periods[0].Known }
	for _, state := range []string{"starting", "unavailable"} {
		a.collectionState = state
		if !known() {
			t.Fatalf("watch in state %q must allow the fresh cached fallback reading", state)
		}
	}
	fallback := a.Accounts
	a.Collector.codexSharedFile = "side"
	active := true
	a.collectionState = "collecting"
	a.applyQuota(quotaSnapshot{
		SelectionState: "known", Isolated: &[]isolatedSelection{}, ObservedAt: now,
		Selection: &[]globalSelection{{Tool: "codex", Mode: "shared", Account: "main"}},
		Accounts:  []quotaAccount{{Tool: "codex", Name: "main", Active: &active, State: "unavailable", Usage: fallback[0].Usage}},
	})
	if a.Accounts[0].QuotaState != "" || !known() {
		t.Fatal("expected a reading whose row state was cleared outside the shared observation target")
	}
	a.collectionState = "unavailable"
	if known() {
		t.Fatal("a stopped watch's old reading must not appear as a cached fallback")
	}
	a.Accounts = fallback
	updates := 0
	a.MenuBarQuotaChanged = func() {
		updates++
		if updates == 1 && known() {
			t.Error("withdrew the reading without updating the gauge")
		}
	}
	a.suspendCollection("clearing")
	if updates != 1 {
		t.Fatalf("clearing must notify before any worker result, got %d updates", updates)
	}
	a.collectionState = "unavailable"
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	a.LiveSource = func(context.Context) ([]Account, error) { return nil, errRead }
	a.refresh(true)
	if updates != 2 || !known() {
		t.Fatalf("replacement read must keep the known gauge, got %d updates", updates)
	}
	select {
	case finish := <-published:
		finish()
	case <-time.After(3 * time.Second):
		t.Fatal("replacement read did not finish")
	}
	if got := a.MenuBarQuota(); !got.Periods[0].Known || !got.Previous || !got.NeedsRead ||
		!strings.Contains(got.Description, fallback[0].Usage.ObservedAt.Local().Format(localDateTimeSeconds)) {
		t.Fatalf("failed replacement read lost the known gauge or prevented recovery: %+v", got)
	}
	recovered := append([]Account(nil), fallback...)
	recovered[0].Usage = cloneReading(fallback[0].Usage)
	recovered[0].Usage.ObservedAt = now
	recovered[0].Usage.Windows[0].Used = 58
	a.LiveSource = func(context.Context) ([]Account, error) { return recovered, nil }
	a.refresh(true)
	if got := a.MenuBarQuota(); !got.Periods[0].Known || !got.Previous {
		t.Fatalf("retry treated the retained gauge as current before the read completed: %+v", got)
	}
	receiveUpdate(t, published)()
	if got := a.MenuBarQuota(); got.Periods[0] != (MenuBarQuotaGauge{Known: true, Used: 58}) || got.Previous {
		t.Fatalf("successful retry did not replace the prior gauge: %+v", got)
	}
}

func TestMenuBarQuotaBackgroundReadRetainsExistingValue(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	reading := a.Accounts[0].Usage
	reading.Windows = append(reading.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 62, ResetsAt: now})
	before := a.MenuBarQuota()
	if !before.NeedsRead || !before.Periods[0].Known || before.Omitted[1] {
		t.Fatalf("an elapsed reported window needs refresh and keeps its slot: %+v", before)
	}
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if strings.Join(request.Args, " ") != "ls account --cached-only --json" {
			t.Errorf("unexpected quota read: %v", request.Args)
		}
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.RefreshMenuBarQuota()
	if !a.trayQuotaPending || a.MenuBarQuota() != before {
		t.Fatal("background read hid the available gauge")
	}
	receiveUpdate(t, updates)()
	if a.loading || a.failed || a.MenuBarQuota() != before {
		t.Fatal("a transient error hid the existing gauge or prevented another read")
	}
}

func TestOverviewRefreshKeepsOnlyApplicableManagedLogin(t *testing.T) {
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	for _, route := range []string{
		"menu bar", "foreground", "Cmd+R", "account inventory", "watch background", "watch foreground",
		"changed credential", "changed deadline", "changed registration", "missing registration", "changed selection", "ambiguous selection", "missing isolated account",
		"unverified scheduled report", "stopped", "expired", "future report",
	} {
		t.Run(route, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.Japanese = true
			now := testNow
			a.Now = func() time.Time { return now }
			queue := make(chan func(), 4)
			a.Publish = func(fn func()) { queue <- fn }
			reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[{"tool":"codex","account":"main","active":true,"credential":"ok","quota_generation":"2026-11-16T08:00:00Z","usage":{"source":"cache","observed_at":"2026-11-16T09:01:00Z","windows":[{"id":"seven_day","used_percent":100}]}}],"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"main"}]}`)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.Collector, a.collectionState = &Collector{}, "collecting"
			a.overviewStarted = true
			report := quotaSnapshot{
				Phase: "complete", ObservedAt: now, SelectionState: "known", Isolated: &[]isolatedSelection{},
				Selection: &[]globalSelection{{Tool: "codex", Mode: "shared", Account: "main"}},
				Accounts: []quotaAccount{{
					Tool: "codex", Name: "main", Active: new(true), State: "unavailable",
					Credential: "ok", QuotaGeneration: generation, ManagedLogin: codexLoginSignedIn,
				}},
			}
			if route == "missing isolated account" {
				report.Isolated = &[]isolatedSelection{{Tool: "codex", Account: "side"}}
				report.Selection = &[]globalSelection{{Tool: "codex", Mode: "unknown"}}
			}
			a.applyQuota(report)
			report.Accounts[0].ManagedLogin = ""
			now = now.Add(time.Minute)
			report.RefreshProjection, report.ObservedAt = true, now
			want := "ログイン済み"
			switch route {
			case "menu bar", "foreground", "Cmd+R", "account inventory":
				switch route {
				case "menu bar":
					a.RefreshMenuBarQuota()
				case "foreground":
					a.ActivateOverview()
				case "Cmd+R":
					view := ui.NewTester(a.View, 450, 500)
					view.Key(ui.Cmd, ui.KeyR)
				case "account inventory":
					a.readAccountInventory(true)
				}
				receiveUpdate(t, queue)()
			case "watch foreground":
				a.Collector = &Collector{enabled: true, process: &refreshableFakeWatch{fakeWatch: newFakeWatch()}}
				a.ActivateOverview()
				// A scheduled response can arrive before the requested projection.
				report.RefreshProjection = false
				report.Accounts[0].ManagedLogin = codexLoginRequired
				a.applyQuota(report)
				report.RefreshProjection = true
				report.Accounts[0].ManagedLogin = ""
				a.applyQuota(report)
				want = "再ログインが必要"
			case "watch background":
				a.applyQuota(report)
			case "expired", "future report":
				a.applyQuota(report)
				now = testNow.Add(15 * time.Minute)
				if route == "future report" {
					now = testNow.Add(-time.Second)
				}
				want = "状態未確認"
			case "stopped":
				a.suspendCollection("stopped")
				want = "状態未確認"
			default:
				switch route {
				case "changed credential":
					report.Accounts[0].State = "credential_changed"
				case "changed deadline":
					report.Accounts[0].ReloginBy = now.Add(time.Hour)
				case "missing registration":
					report.Accounts[0].QuotaGeneration = quotaRecordTime{}
				case "changed registration":
					report.Accounts[0].QuotaGeneration = quotaRecordTime{Time: now}
				case "changed selection":
					report.Accounts[0].Active = new(false)
					report.Accounts = append(report.Accounts, quotaAccount{Tool: "codex", Name: "side", Active: new(true)})
					report.Selection = &[]globalSelection{{Tool: "codex", Mode: "shared", Account: "side"}}
				case "ambiguous selection":
					report.Accounts[0].Active = new(false)
					report.Selection = &[]globalSelection{{Tool: "codex", Mode: "unknown"}}
				case "unverified scheduled report":
					report.RefreshProjection = false
				}
				a.applyQuota(report)
				want = "状態未確認"
			}
			view := ui.NewTester(a.View, 450, 500)
			if description := accountDisclosure(t, a.Japanese, view, "codex / main").Description; !strings.Contains(description, a.text("codexManagedLogin")+testSeparator(a.Japanese)+want) {
				t.Fatalf("wrong login shown after %s: %s", route, description)
			}
		})
	}
}

func TestMenuBarQuotaRestoresWhenPreviewIsDismissed(t *testing.T) {
	a, _ := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.browserRelogin = &browserRelogin{mode: "preview", cancel: cancel}
	if a.MenuBarQuota().Periods[0].Known {
		t.Fatal("pending preview did not withdraw the reading")
	}
	restored := false
	a.MenuBarQuotaChanged = func() { restored = a.MenuBarQuota().Periods[0].Known }
	a.discardBrowserReloginReview(false)
	if ctx.Err() == nil || !restored {
		t.Fatal("dismissing the preview must cancel the worker and restore the gauge immediately")
	}
}

// A row held for the watch after an account change shows its listing reading
// as a previous one in the menu bar, as in the overview (desktop/DESIGN.md).
func TestMenuBarQuotaShowsHeldRowAsPrevious(t *testing.T) {
	a, _ := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
	a.Collector = &Collector{localOnly: true}
	a.collectionState = "collecting"
	if got := a.MenuBarQuota(); !got.Periods[0].Known || got.Previous {
		t.Fatalf("a current row is not shown as current: %+v", got)
	}
	a.Accounts[0].awaitingWatch = true
	if got := a.MenuBarQuota(); !got.Periods[0].Known || !got.Previous || !strings.Contains(got.Description, " · Previous · ") {
		t.Fatalf("a held row is shown as current usage: %+v", got)
	}
}

func menuBarQuotaFixture(t *testing.T, target menuBarQuotaTarget) (*App, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := New(false)
	a.Now = func() time.Time { return now }
	a.ConfigureMenuBarQuota(MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar-quota.json")})
	a.setMenuBarQuotaTarget(target)
	a.live = true
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared", Usage: &Reading{
			Source: "cache", ObservedAt: now.Add(-time.Minute),
			Windows: []Window{{ID: "five_hour", Used: 99.99, Minutes: 300, ResetsAt: now.Add(time.Hour)}},
		}},
		{Tool: "codex", Name: "side", GlobalMode: "shared", Usage: &Reading{
			Source: "cache", ObservedAt: now.Add(-time.Minute),
			Windows: []Window{{ID: "seven_day", Used: 0, Minutes: 10080, ResetsAt: now.Add(24 * time.Hour)}},
		}},
	}
	withAccountDeadlines(a.Accounts, now)
	setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
	return a, now
}

// A Claude reading can report a measured zero without a reset. Once due for a
// recheck it stays a previous value, as the CLI keeps listing it; only a known
// elapsed reset removes it.
func TestMenuBarQuotaKeepsMeasuredZeroWithoutReset(t *testing.T) {
	a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "side"})
	observed := now.Add(-time.Minute)
	weekly := Window{ID: "seven_day", Used: 40, Minutes: 10080, ResetsAt: now.Add(50 * time.Hour)}
	a.Accounts = []Account{{Tool: "claude", Name: "side", GlobalMode: "shared", Usage: &Reading{
		Source: "cache", ObservedAt: observed,
		Observation: &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: observed},
		Windows:     []Window{{ID: "five_hour", Used: 0, Minutes: 300}, weekly},
	}}}
	withAccountDeadlines(a.Accounts, now)
	setFixtureSwitchSelection(a.Accounts, "claude", "side", switchShared)
	for _, tc := range []struct {
		name     string
		age      time.Duration
		reset    time.Duration
		periods  [2]MenuBarQuotaGauge
		previous [2]bool
		usage    string
	}{
		{"fresh zero", 9 * time.Minute, 0, [2]MenuBarQuotaGauge{{true, 0}, {true, 40}}, [2]bool{}, "5h 0% used · 7d 40% used"},
		{"zero due for a recheck", 12 * time.Minute, 0, [2]MenuBarQuotaGauge{{true, 0}, {true, 40}}, [2]bool{true, false}, "5h 0% used · Previous · 7d 40% used"},
		{"elapsed reset", 12 * time.Minute, 5 * time.Minute, [2]MenuBarQuotaGauge{{}, {true, 40}}, [2]bool{}, "7d 40% used"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			five := &a.Accounts[0].Usage.Windows[0]
			five.ResetsAt = time.Time{}
			if tc.reset != 0 {
				five.ResetsAt = observed.Add(tc.reset)
			}
			a.Now = func() time.Time { return observed.Add(tc.age) }
			got := a.MenuBarQuota()
			if got.Periods != tc.periods || got.PeriodPrevious != tc.previous || !got.NeedsRead == (tc.age >= readingFreshness) ||
				!strings.Contains(got.Description, "claude/side · "+tc.usage+"\n") {
				t.Fatalf("menu bar diverged from the listed reading: %+v", got)
			}
		})
	}
}
