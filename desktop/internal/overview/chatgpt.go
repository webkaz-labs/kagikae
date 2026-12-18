package overview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	// chatGPTInterval is how often a visible overview reads the ChatGPT apps. Each
	// read starts kae and one osascript, and no saved login is read for it
	// (desktop/DESIGN.md, ChatGPT apps in the overview).
	chatGPTInterval = 30 * time.Second
	// chatGPTLoginNotice is how close to its end an app's login gets a notice, as in
	// kae app open.
	chatGPTLoginNotice = 24 * time.Hour
	// chatGPTUnread is how young a notice still counts as unread when the overview
	// hides: the app that just opened may have taken its place.
	chatGPTUnread = 5 * time.Second
)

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
	stop   func()
	// unsupported is a Reader whose kae does not know the command.
	unsupported *Reader

	opening     string   // the key of the app an open runs for
	notices     []notice // a line for each thing to say about the last press
	noticeAt    time.Time
	noticeLogin string // the row key whose login the notice asks to renew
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

// errChatGPTUnsupported is a kae that answers with a usage error, as one from
// before kae app list --light does.
var errChatGPTUnsupported = errors.New("kae app list is not supported")

func (r *Reader) chatGPTApps(ctx context.Context) (*chatGPTReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := r.read(ctx, r.dir, "app", "list", "--light", "--json")
	if err != nil {
		if result.ExitCode == 64 {
			return nil, errChatGPTUnsupported
		}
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
// overview is on the screen. A read that runs already is enough: the window's show
// and focus events come together. During an account operation it only waits for the
// next turn, so it never competes with one.
func (a *App) readChatGPT() {
	apps := &a.chatGPT
	if apps.presented == nil || a.closed || a.Reader == nil || a.Publish == nil || !apps.presented() {
		a.stopChatGPT()
		return
	}
	if apps.stop != nil {
		apps.stop()
	}
	publish := a.Publish
	apps.stop = apps.after(chatGPTInterval, func() { publish(a.readChatGPT) })
	if apps.cancel != nil || a.mutationRunning() || a.Reader == apps.unsupported {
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
			if errors.Is(err, errChatGPTUnsupported) {
				apps.unsupported = reader
			}
			switch {
			case a.Reader != reader || a.mutationRunning():
				// Of another kae, or from before what the operation changes.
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
}

// rereadChatGPT reads the apps after kae changed them: a read that runs may have
// seen them as they were.
func (a *App) rereadChatGPT() {
	a.stopChatGPT()
	a.readChatGPT()
}

// hideChatGPT is for an overview that leaves the screen.
func (a *App) hideChatGPT() {
	a.stopChatGPT()
	if a.Now().Sub(a.chatGPT.noticeAt) >= chatGPTUnread {
		a.setChatGPTNotices()
	}
}

func (a *App) setChatGPTNotices(notices ...notice) {
	apps := &a.chatGPT
	apps.notices, apps.noticeAt, apps.noticeLogin = notices, a.Now(), ""
}

// chatGPTLoginRenewed withdraws the notice that asked for row's re-login.
func (a *App) chatGPTLoginRenewed(row Account) {
	if a.chatGPT.noticeLogin == row.key() {
		a.setChatGPTNotices()
	}
}

// chatGPTSwitched forgets the shared app's account after a codex switch, whose
// new one the next read confirms, and reads.
func (a *App) chatGPTSwitched(target switchTarget) {
	if target.Tool == "codex" && a.chatGPT.report != nil {
		report := *a.chatGPT.report
		report.account = ""
		a.chatGPT.report = &report
	}
	a.rereadChatGPT()
}

// chatGPTOpenResult is what kae app open reported.
type chatGPTOpenResult struct {
	end chatGPTOpenEnd
	// loginUntil is when the login in an account's app ends.
	loginUntil time.Time
	// newSettings is whether kae replaced the settings the app had.
	newSettings bool
}

type chatGPTOpenEnd int

const (
	chatGPTFailed chatGPTOpenEnd = iota
	chatGPTOpened
	chatGPTBehind // the shared app is open, and kae could not bring it to the front
	chatGPTLoginNeeded
	chatGPTBusy
)

// openChatGPT runs kae app open for codex/name, or for the shared app when name
// is empty.
func (s *Switcher) openChatGPT(ctx context.Context, name string) (result chatGPTOpenResult) {
	args := []string{"app", "open", "codex"}
	if name != "" {
		if !(switchTarget{Tool: "codex", Account: name}).eligible() {
			return result
		}
		args = append(args, name)
	}
	raw, err := s.run(ctx, runner.ReadRequest{Binary: s.binary, Dir: filepath.Dir(s.binary), Args: append(args, "--json")})
	switch {
	case err != nil:
		return result
	case raw.ExitCode == 3 && name != "":
		result.end = chatGPTLoginNeeded
		return result
	case raw.ExitCode == 4:
		result.end = chatGPTBusy
		return result
	}
	var report struct {
		Schema  int       `json:"schema_version"`
		Tool    string    `json:"tool"`
		Account string    `json:"account"`
		Running bool      `json:"already_running"`
		Opened  bool      `json:"opened"`
		Expires time.Time `json:"access_expires_at"`
		Config  string    `json:"config"`
	}
	if raw.ExitCode != 0 || json.Unmarshal(raw.Stdout, &report) != nil || report.Schema != 1 || report.Tool != "codex" || report.Account != name {
		return result
	}
	switch {
	case report.Opened:
		result.end = chatGPTOpened
		if name != "" {
			result.loginUntil, result.newSettings = report.Expires, report.Config == "replaced"
		}
	case report.Running:
		result.end = chatGPTBehind
	}
	return result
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
	apps.opening = key
	a.setChatGPTNotices()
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
			switch result.end {
			case chatGPTOpened:
				var notes []notice
				if until := result.loginUntil; !until.IsZero() && until.Sub(a.Now()) < chatGPTLoginNotice {
					notes = append(notes, notice{text: fmt.Sprintf(a.text("chatGPTLoginUntil"), subject, minuteTime(until, shortForm))})
				}
				if result.newSettings {
					notes = append(notes, notice{text: fmt.Sprintf(a.text("chatGPTNewSettings"), subject), level: noticeInfo})
				}
				a.setChatGPTNotices(notes...)
			case chatGPTBehind:
				a.setChatGPTNotices(notice{text: a.text("chatGPTBehind")})
			case chatGPTBusy:
				a.setChatGPTNotices(notice{text: a.text("chatGPTBusy")})
			case chatGPTLoginNeeded:
				a.setChatGPTNotices(notice{text: fmt.Sprintf(a.text("chatGPTLoginNeeded"), subject)})
				apps.noticeLogin = key
				// Nothing opens by itself once the overview is gone.
				if !a.overviewHidden {
					a.openReloginGuide(key, anchor)
				}
			case chatGPTFailed:
				a.setChatGPTNotices(notice{text: fmt.Sprintf(a.text("chatGPTFailed"), subject, command)})
			}
			a.rereadChatGPT()
		})
	}()
}

// chatGPTNotes is the lines under the codex heading, those that ask for no action
// last.
func (a *App) chatGPTNotes() (notes []notice) {
	if !a.chatGPTOffered() {
		return nil
	}
	report := a.chatGPT.report
	notes = slices.Clone(a.chatGPT.notices)
	if report.beforeSwitch {
		notes = append(notes, notice{text: a.text("chatGPTBeforeSwitch")})
	}
	count := len(report.open)
	if report.sharedOpen {
		count++
	}
	if count > 1 {
		notes = append(notes, notice{text: a.text("chatGPTOneControl")}, notice{text: a.text("chatGPTQuitBoth")})
	}
	slices.SortStableFunc(notes, func(x, y notice) int { return cmp.Compare(x.level.severityRank(), y.level.severityRank()) })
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

// chatGPTButton is a control for the app of key. blank is the part of its right
// padding that is there only to press.
func (a *App) chatGPTButton(c *ui.Context, key, label, help string, blank float32) ui.Element {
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
	if c.Preferences().HighContrast {
		// Drawn, so that the control keeps its place and size.
		button.Draw(func(p *ui.Painter, r ui.Rect) {
			r.Y, r.H, r.W = r.Y+2, r.H-4, r.W-blank
			p.Stroke(r, t.Text, t.Radius, 1)
		})
	}
	return button.OnClick(func() { a.openChatGPT(key, button.Bounds()) })
}

// chatGPTInLine gives a control its height without adding to the line it is in.
func chatGPTInLine(c *ui.Context, button ui.Element) ui.Element {
	height := max(chatGPTHit, c.Theme().Rem(1))
	return button.Height(height).Margin((chatGPTGlyph-height)/2, 0)
}

// chatGPTRowMark takes the bubble's place after the name in a row. The details
// button's copy of the name line (heading in accountRow) leaves the place empty, and
// the copy over it has the control there, in the same layout.
func (a *App) chatGPTRowMark(c *ui.Context, row Account, control bool) {
	t := c.Theme()
	open := a.chatGPT.report.open[row.key()]
	build := func() { a.chatGPTMark(c, open) }
	style := func(box ui.Element) ui.Element {
		return box.Shrink(0).Padding(0, t.Space(3), 0, t.Space(1))
	}
	if !control {
		style(ui.Row(c)).Height(chatGPTGlyph).AlignItems(ui.Center).Gap(t.Space(1)).Invisible().AccessHidden(true).Children(build)
		return
	}
	verb := "chatGPTOpenOwn"
	if open {
		verb = "chatGPTFrontOwn"
	}
	help := ""
	if open {
		help = a.text("chatGPTQuitHint")
	}
	style(chatGPTInLine(c, a.chatGPTButton(c, row.key(), fmt.Sprintf(a.text(verb), row.Name), help, t.Space(2)))).Children(func() {
		ui.Row(c).FillHeight().AlignItems(ui.Center).Gap(t.Space(1)).Children(build)
	})
}

// chatGPTHeading is the shared app, at the right of the codex heading or, for
// large text, on lines of its own, where the account is not cut.
func (a *App) chatGPTHeading(c *ui.Context, ownLine bool) {
	t := c.Theme()
	report := a.chatGPT.report
	who, color := a.text("chatGPTUnconfirmed"), noticeColor(c, noticeWarning)
	if report.account != "" && !(a.switchApplying && a.switchRunningTarget.Tool == "codex") {
		who, color = fmt.Sprintf(a.text("chatGPTNow"), report.account), a.chatGPTColor(c, false)
	}
	verb := "chatGPTOpenShared"
	if report.sharedOpen {
		verb = "chatGPTFrontShared"
	}
	name := a.text("chatGPTShared") + who
	help := a.text("chatGPTSharedHelp")
	if report.sharedOpen {
		help += "\n" + a.text("chatGPTQuitHint")
	}
	button := a.chatGPTButton(c, chatGPTSharedKey, fmt.Sprintf(a.text(verb), name), help, 0).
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
		for _, note := range a.chatGPTNotes() {
			ui.Row(c.Key(note.text)).FillWidth().MinHeight(16).AlignItems(ui.Start).Gap(t.Space(1)).Role(ui.RoleStatus).Children(func() {
				ui.Icon(c, noticeIcon(note.level)).Size(14, 14).Shrink(0).TextColor(noticeColor(c, note.level)).AccessHidden(true)
				ui.Text(c, note.text).Grow(1).Basis(0).MinWidth(0).FontSize(t.Rem(.75)).LineHeight(4.0 / 3)
			})
		}
	})
}
