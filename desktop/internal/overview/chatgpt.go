package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// chatGPTInterval is how often a visible overview reads the ChatGPT apps. Each
// read starts kae and one osascript (desktop/DESIGN.md, ChatGPT apps in the
// overview).
const chatGPTInterval = 30 * time.Second

const (
	// chatGPTSharedKey is the shared app's key; an account's app has its row's.
	chatGPTSharedKey   = "shared"
	chatGPTFocusPrefix = "chatgpt:"
	// chatGPTGlyph is the bubble's size and the height it takes in a row's name
	// line. The control around it is chatGPTHit high and keeps that height out of
	// the layout, so a row is as high as without it.
	chatGPTGlyph = 14
	chatGPTHit   = 24
)

// chatGPTApps is what the overview knows about the ChatGPT apps that kae app
// opens, and the one open it may be running.
type chatGPTApps struct {
	presented func() bool // nil where the overview does not offer them
	after     func(time.Duration, func()) (stop func())

	report *chatGPTReport // nil until a read succeeded
	cancel context.CancelFunc
	again  bool // asked for a read while one ran
	stop   func()

	opening string // the key of the app an open runs for
	notice  string
}

type chatGPTReport struct {
	sharedOpen, beforeSwitch bool
	// account is whose login the shared app uses, or "" when kae cannot confirm it.
	account string
	open    map[string]bool // by row key
}

// ConfigureChatGPT offers the ChatGPT apps. presented reports whether the
// overview is on the screen; without it nothing is read.
func (a *App) ConfigureChatGPT(presented func() bool) {
	a.chatGPT.presented = presented
	a.chatGPT.after = func(d time.Duration, fn func()) func() {
		timer := time.AfterFunc(d, fn)
		return func() { timer.Stop() }
	}
}

// chatGPTOffered reports whether the overview shows the ChatGPT apps: for
// accounts the CLI reported, once it has answered about the apps.
func (a *App) chatGPTOffered() bool {
	return a.live && a.Switcher != nil && a.chatGPT.report != nil
}

func (r *Reader) chatGPTApps(ctx context.Context) (*chatGPTReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := r.read(ctx, r.dir, "app", "list", "--no-size", "--json")
	if err != nil {
		return nil, err
	}
	return decodeChatGPTReport(result.Stdout)
}

func decodeChatGPTReport(raw []byte) (*chatGPTReport, error) {
	var report struct {
		Schema int `json:"schema_version"`
		Apps   []struct {
			Tool    string `json:"tool"`
			Account string `json:"account"`
			Running bool   `json:"running"`
		} `json:"apps"`
		Shared *struct {
			Tool         string `json:"tool"`
			Running      bool   `json:"running"`
			Account      string `json:"account"`
			BeforeSwitch bool   `json:"started_before_switch"`
		} `json:"shared"`
	}
	if json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Apps == nil || report.Shared == nil ||
		report.Shared.Tool != "codex" || report.Shared.Account != "" && !safeName.MatchString(report.Shared.Account) {
		return nil, errRead
	}
	out := &chatGPTReport{
		sharedOpen: report.Shared.Running, beforeSwitch: report.Shared.BeforeSwitch, account: report.Shared.Account,
		open: make(map[string]bool),
	}
	for _, app := range report.Apps {
		if app.Tool != "codex" || !safeName.MatchString(app.Account) {
			return nil, errRead
		}
		if app.Running {
			out.open[app.Tool+"/"+app.Account] = true
		}
	}
	return out, nil
}

// readChatGPT reads the apps now and again every chatGPTInterval while the
// overview is on the screen. During an account operation it only waits for the
// next turn, so it never competes with one.
func (a *App) readChatGPT() {
	apps := &a.chatGPT
	if apps.presented == nil || a.closed || a.Reader == nil || a.Publish == nil || !apps.presented() {
		a.stopChatGPT()
		return
	}
	if apps.cancel != nil {
		apps.again = true
		return
	}
	if apps.stop != nil {
		apps.stop()
	}
	publish := a.Publish
	apps.stop = apps.after(chatGPTInterval, func() { publish(a.readChatGPT) })
	if a.mutationRunning() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	apps.cancel = cancel
	reader := a.Reader
	go func() {
		report, err := reader.chatGPTApps(ctx)
		publish(func() {
			defer cancel()
			if ctx.Err() != nil || a.closed {
				return
			}
			apps.cancel = nil
			if apps.again || a.mutationRunning() {
				apps.again = false
				a.readChatGPT()
				return
			}
			switch {
			case a.Reader != reader:
			case err == nil:
				apps.report = report
			case apps.report != nil:
				apps.report = &chatGPTReport{}
			}
		})
	}()
}

// stopChatGPT ends the reads. An open that runs goes on.
func (a *App) stopChatGPT() {
	apps := &a.chatGPT
	if apps.stop != nil {
		apps.stop()
		apps.stop = nil
	}
	if apps.cancel != nil {
		apps.cancel()
		apps.cancel = nil
	}
	apps.again = false
}

// chatGPTSwitched forgets the shared app's account after a codex switch, whose
// new one the next read confirms, and reads.
func (a *App) chatGPTSwitched(target switchTarget) {
	if target.Tool == "codex" && a.chatGPT.report != nil {
		report := *a.chatGPT.report
		report.account = ""
		a.chatGPT.report = &report
	}
	if a.chatGPT.cancel != nil {
		// It began before the switch ended.
		a.chatGPT.again = true
	}
	a.readChatGPT()
}

// chatGPTOpenResult is how kae app open ended.
type chatGPTOpenResult int

const (
	chatGPTFailed chatGPTOpenResult = iota
	chatGPTOpened
	chatGPTBehind // the shared app is open, and kae could not bring it to the front
	chatGPTLoginNeeded
	chatGPTBusy
)

// openChatGPT runs kae app open for codex/name, or for the shared app when name
// is empty.
func (s *Switcher) openChatGPT(ctx context.Context, name string) chatGPTOpenResult {
	args := []string{"app", "open", "codex"}
	if name != "" {
		if !(switchTarget{Tool: "codex", Account: name}).eligible() {
			return chatGPTFailed
		}
		args = append(args, name)
	}
	raw, err := s.run(ctx, runner.ReadRequest{Binary: s.binary, Dir: filepath.Dir(s.binary), Args: append(args, "--json")})
	switch {
	case err != nil:
		return chatGPTFailed
	case raw.ExitCode == 3 && name != "":
		return chatGPTLoginNeeded
	case raw.ExitCode == 4:
		return chatGPTBusy
	}
	var report struct {
		Schema  int    `json:"schema_version"`
		Tool    string `json:"tool"`
		Account string `json:"account"`
		Running bool   `json:"already_running"`
		Opened  bool   `json:"opened"`
	}
	if raw.ExitCode != 0 || json.Unmarshal(raw.Stdout, &report) != nil || report.Schema != 1 || report.Tool != "codex" || report.Account != name {
		return chatGPTFailed
	}
	switch {
	case report.Opened:
		return chatGPTOpened
	case report.Running:
		return chatGPTBehind
	}
	return chatGPTFailed
}

func (a *App) chatGPTBlocked() bool {
	return a.chatGPT.opening != "" || a.mutationRunning()
}

// openChatGPT opens the app of key, or brings it to the front. anchor is the
// pressed control, next to which the re-login panel opens.
func (a *App) openChatGPT(key string, anchor ui.Rect) {
	apps := &a.chatGPT
	if a.closed || !a.chatGPTOffered() || a.Publish == nil || a.chatGPTBlocked() {
		return
	}
	name := ""
	if key != chatGPTSharedKey {
		name = strings.TrimPrefix(key, "codex/")
	}
	apps.opening, apps.notice = key, ""
	switcher, publish := a.Switcher, a.Publish
	go func() {
		// Closing the overview does not stop an open that began.
		result := switcher.openChatGPT(context.Background(), name)
		publish(func() {
			if a.closed {
				return
			}
			apps.opening = ""
			subject, command := a.text("chatGPTShared"), "kae app open codex"
			if name != "" {
				subject, command = fmt.Sprintf(a.text("chatGPTOwn"), name), command+" "+name
			}
			switch result {
			case chatGPTBehind:
				apps.notice = a.text("chatGPTBehind")
			case chatGPTBusy:
				apps.notice = a.text("chatGPTBusy")
			case chatGPTLoginNeeded:
				apps.notice = fmt.Sprintf(a.text("chatGPTLoginNeeded"), subject)
				a.openReloginGuide(key, anchor)
			case chatGPTFailed:
				apps.notice = fmt.Sprintf(a.text("chatGPTFailed"), subject, command)
			}
			a.readChatGPT()
		})
	}()
}

func (a *App) chatGPTNotes() (notes []string) {
	if !a.chatGPTOffered() {
		return nil
	}
	report := a.chatGPT.report
	if a.chatGPT.notice != "" {
		notes = append(notes, a.chatGPT.notice)
	}
	if report.beforeSwitch {
		notes = append(notes, a.text("chatGPTBeforeSwitch"))
	}
	count := len(report.open)
	if report.sharedOpen {
		count++
	}
	if count > 1 {
		notes = append(notes, a.text("chatGPTOneControl"), a.text("chatGPTQuitBoth"))
	}
	return notes
}

func (a *App) chatGPTColor(c *ui.Context, open bool) ui.Color {
	switch t := c.Theme(); {
	case c.Preferences().HighContrast:
		return t.Text
	case open:
		return t.Success
	default:
		return t.TextMuted
	}
}

func chatGPTText(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).SingleLine().FontSize(c.Theme().Rem(.75)).TextColor(color)
}

// chatGPTMark is the bubble and, for an open app, the word.
func (a *App) chatGPTMark(c *ui.Context, open bool) {
	color := a.chatGPTColor(c, open)
	ui.Icon(c, actionIcons["chat"]).Size(chatGPTGlyph, chatGPTGlyph).Shrink(0).TextColor(color).AccessHidden(true)
	if open {
		chatGPTText(c, a.text("chatGPTOpen"), color).Shrink(0)
	}
}

func (a *App) chatGPTButton(c *ui.Context, key, label, help string) ui.Element {
	t := c.Theme()
	focus := chatGPTFocusPrefix + key
	button := ui.ButtonBase(c.Key(focus)).Label(label).Tooltip(label).Radius(t.Radius).
		FocusBind(&a.focusTarget, focus).
		HandleInput(ignoreRepeatedActivation).Disabled(a.chatGPTBlocked())
	if help != "" {
		button.Description(help).Tooltip(label + "\n" + help)
	}
	if button.Hovered() {
		button.Background(t.SurfaceHover)
	}
	return button.OnClick(func() { a.openChatGPT(key, button.Bounds()) })
}

// chatGPTInLine gives a control its height without adding to the line it is in.
func chatGPTInLine(c *ui.Context, button ui.Element) ui.Element {
	height := max(chatGPTHit, c.Theme().Rem(1))
	return button.Height(height).Margin((chatGPTGlyph-height)/2, 0)
}

// chatGPTRowMark takes the bubble's place after the name in a row. The details
// button's copy of the name line leaves the place empty, and the copy over it
// (accountHeadingOverlay) has the control there, in the same layout.
func (a *App) chatGPTRowMark(c *ui.Context, row Account, control bool) {
	t := c.Theme()
	open := a.chatGPT.report.open[row.key()]
	build := func() { a.chatGPTMark(c, open) }
	style := func(box ui.Element) ui.Element {
		return box.Shrink(0).Padding(0, t.Space(3), 0, t.Space(1))
	}
	if !control {
		style(ui.Row(c)).Height(chatGPTGlyph).AlignItems(ui.Center).Gap(t.Space(1)).Opacity(0).AccessHidden(true).Children(build)
		return
	}
	verb := "chatGPTOpenOwn"
	if open {
		verb = "chatGPTFrontOwn"
	}
	style(chatGPTInLine(c, a.chatGPTButton(c, row.key(), fmt.Sprintf(a.text(verb), row.Name), ""))).Children(func() {
		ui.Row(c).FillHeight().AlignItems(ui.Center).Gap(t.Space(1)).Children(build)
	})
}

// chatGPTHeading is the shared app, at the right of the codex heading or, for
// large text, on lines of its own, where the account is not cut.
func (a *App) chatGPTHeading(c *ui.Context, ownLine bool) {
	t := c.Theme()
	report := a.chatGPT.report
	who, color := a.text("chatGPTUnconfirmed"), t.Warning
	if report.account != "" && !(a.switchApplying && a.switchRunningTarget.Tool == "codex") {
		who, color = fmt.Sprintf(a.text("chatGPTNow"), report.account), t.TextMuted
	}
	verb := "chatGPTOpenShared"
	if report.sharedOpen {
		verb = "chatGPTFrontShared"
	}
	name := a.text("chatGPTShared") + who
	button := a.chatGPTButton(c, chatGPTSharedKey, fmt.Sprintf(a.text(verb), name), a.text("chatGPTSharedHelp")).
		MinWidth(0).Shrink(1).Padding(0, t.Space(1))
	if ownLine {
		button.MinHeight(chatGPTHit)
	} else {
		chatGPTInLine(c, button)
	}
	button.Children(func() {
		line := ui.Row(c).FillWidth().MinWidth(0).Shrink(1).AlignItems(ui.Center).Gap(t.Space(1))
		if ownLine {
			line.Wrap()
		} else {
			line.FillHeight()
		}
		line.Children(func() {
			ui.Icon(c, actionIcons["chat"]).Size(chatGPTGlyph, chatGPTGlyph).Shrink(0).TextColor(a.chatGPTColor(c, report.sharedOpen)).AccessHidden(true)
			chatGPTText(c, a.text("chatGPTShared"), t.Text).Shrink(0)
			chatGPTText(c, who, color).MinWidth(0).Shrink(1)
			if report.sharedOpen {
				chatGPTText(c, a.text("chatGPTOpen"), a.chatGPTColor(c, true)).Shrink(0)
			}
		})
	})
}

func (a *App) chatGPTNotesView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c.Key("chatgpt-notes")).FillWidth().Gap(t.Space(.5)).Padding(0, t.Space(1)).Children(func() {
		for _, text := range a.chatGPTNotes() {
			ui.Row(c.Key(text)).FillWidth().MinHeight(16).AlignItems(ui.Start).Gap(t.Space(1)).Role(ui.RoleStatus).Children(func() {
				ui.Icon(c, actionIcons["warning"]).Size(14, 14).Shrink(0).TextColor(t.Warning).AccessHidden(true)
				ui.Text(c, text).Grow(1).Basis(0).MinWidth(0).FontSize(t.Rem(.75)).LineHeight(4.0 / 3)
			})
		}
	})
}
