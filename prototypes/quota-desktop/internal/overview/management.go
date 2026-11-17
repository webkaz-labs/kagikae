package overview

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

type fixtureAuth struct {
	state string
	by    time.Time
}
type fixturePin struct {
	directory, mode, account, store string
	missing                         bool
}
type managementFixture struct {
	auth     map[string]fixtureAuth
	global   map[string]string
	pins     []fixturePin
	settings string
}

func demoManagement(now time.Time) managementFixture {
	return managementFixture{
		auth:   map[string]fixtureAuth{"claude/main": {state: "ok", by: now.Add(14 * 24 * time.Hour)}, "claude/side": {state: "expiring", by: now.Add(2 * 24 * time.Hour)}, "codex/side": {state: "stale", by: now.Add(-time.Hour)}},
		global: map[string]string{"claude": "main", "codex": "main", "cursor": "main"},
		pins: []fixturePin{
			{directory: "~/code/side-project", mode: "shared", account: "side", store: "~/.local/share/kagikae/isolation/demo-side/claude/shared"},
			{directory: "~/code/main-app", mode: "isolated", account: "main", store: "~/.local/share/kagikae/isolation/demo-main/claude/isolated/main/config", missing: true},
		}, settings: "~/.config/kagikae/config.toml",
	}
}

func (a *App) authBadge(row Account) string {
	if a.live {
		switch row.Credential {
		case "ok":
			return ""
		case "expiring":
			return a.text("authExpiring")
		case "stale":
			return a.text("authStale")
		default:
			return a.text("authUnknown")
		}
	}
	credential := a.fixture.auth[row.key()]
	switch credential.state {
	case "ok":
		return ""
	case "expiring":
		return fmt.Sprintf("%s %dd", a.text("authSoon"), max(0, int((credential.by.Sub(a.Now())+24*time.Hour-1)/(24*time.Hour))))
	case "stale":
		return a.text("authStale")
	default:
		return a.text("authUnknown")
	}
}

func (a *App) requestManagement() {
	if !a.managementEnabled() {
		return
	}
	a.SetManagementAccount(a.selected)
	if a.Manage != nil {
		a.Manage(a.selected)
	}
}

func (a *App) ManagementView(c *ui.Context) {
	c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
	t := c.Theme()
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	key := a.ManagementAccount
	if key == "" {
		key = a.selected
	}
	var selected Account
	for _, row := range a.Accounts {
		if row.key() == key {
			selected = row
			break
		}
	}
	ui.Column(c).Fill().Lang(lang).Font(font).Background(t.Background).TextColor(t.Text).Children(func() {
		ui.Row(c).FillWidth().Wrap().Padding(t.Space(4)).Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text("management")).Bold().FontSize(t.Rem(1.3)).Grow(1)
			if a.Reader != nil && !a.managementIsCLI() {
				actionButton(c.Key("management-start-read"), "refresh", a.text("readManagement"), true).Disabled(a.switchApplying || a.collectionBusy).OnClick(a.readManagement)
			}
			actionButton(c.Key("management-settings"), "settings", a.text("settingsAction"), false).Menu(a.settingsMenu)
		})
		status := "managementDemo"
		if a.managementIsCLI() {
			status = "managementCLI"
		} else if a.switchApplying || a.switchResult != nil {
			status = "managementOperation"
		}
		ui.Text(c, a.text(status)).FillWidth().Padding(0, t.Space(4), t.Space(3)).TextColor(t.Warning).FontSize(t.Rem(.85))
		if a.Collector != nil {
			role, color := ui.RoleStatus, t.TextMuted
			if a.collectionWarning || a.collectionState == "clearFailed" || a.collectionState == "prefsFailed" || a.collectionState == "unavailable" {
				role, color = ui.RoleAlert, t.Warning
			}
			ui.Text(c, a.collectionStatus()).FillWidth().Padding(0, t.Space(4), t.Space(2)).FontSize(t.Rem(.8)).TextColor(color).Role(role)
		}
		if a.managementIsCLI() {
			a.liveManagementView(c, selected)
			return
		}
		ui.Scroll(c.Key("management-content")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(t.Space(4)).Gap(t.Space(4)).Children(func() {
				if a.switchApplying || a.switchResult != nil {
					a.switchView(c)
				}
				ui.Row(c).Gap(t.Space(3)).Children(func() {
					toolIdentity(c, selected.Tool)
					ui.Text(c, selected.Name).Bold().FontSize(t.Rem(1.15))
					ui.Text(c, a.authBadge(selected)).TextColor(t.Warning)
				})
				ui.Text(c, a.text("globalRecorded")+": "+a.fixture.global[selected.Tool]).Bold()
				ui.Text(c, a.text("scopeExplanation")).TextColor(t.TextMuted).FontSize(t.Rem(.85))
				ui.Divider(c)
				ui.Text(c, a.text("projectBindings")).Bold()
				if selected.Tool != "claude" {
					ui.Text(c, a.text("noFixturePins")).TextColor(t.TextMuted)
				} else {
					for _, pin := range a.fixture.pins {
						ui.Column(c).FillWidth().Gap(t.Space(2)).Padding(t.Space(3)).Radius(t.Radius).Background(t.Surface).Children(func() {
							ui.Row(c).Gap(t.Space(2)).Children(func() {
								ui.Icon(c, actionIcons["folder"]).Size(16, 16)
								ui.Text(c, pin.directory).Bold().Grow(1)
								ui.Text(c, pin.mode).TextColor(t.TextMuted)
							})
							ui.Text(c, "claude / "+pin.account).TextColor(t.Accent)
							ui.Text(c, pin.store).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
							status := "pathFixture"
							if pin.missing {
								status = "missingFixture"
							}
							ui.Text(c, a.text(status)).FontSize(t.Rem(.8)).TextColor(t.Warning)
						})
					}
				}
				ui.Divider(c)
				ui.Text(c, a.text("directories")).Bold()
				if selected.Tool == "claude" {
					ui.Text(c, a.text("toolUser")+": ~/.claude")
					ui.Text(c, a.text("toolProject")+": ~/code/side-project/.claude")
					ui.Text(c, a.text("toolSession")+": ~/.claude/projects/-code-side-project")
				} else {
					ui.Text(c, a.text("directoryUnconnected")).TextColor(t.TextMuted)
				}
				ui.Text(c, a.text("definitionUnconnected")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				ui.Divider(c)
				ui.Text(c, a.text("settingsLocation")).Bold()
				ui.Text(c, a.fixture.settings).FontSize(t.Rem(.85))
				ui.Text(c, a.text("settingsReadOnly")).TextColor(t.TextMuted).FontSize(t.Rem(.8))
			})
		})
	})
}

func (a *App) managementEnabled() bool { return !a.live || a.Reader != nil }

func (a *App) credentialSummary(row Account) string {
	if a.live && row.Credential == "ok" {
		return a.text("authOK")
	}
	return a.authBadge(row)
}

func (a *App) recordedReloginDeadline(row Account) string {
	if !a.live || row.Credential == "" || row.ReloginBy.IsZero() {
		return ""
	}
	return a.text("authSnapshot") + " / " + a.text("reloginBy") + ": " + row.ReloginBy.In(time.Local).Format("2006-01-02 15:04:05 -07:00")
}
