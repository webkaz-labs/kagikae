package overview

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

const batchReloginEntryKey = "batch-relogin-entry"

func (a *App) canDemoBatchRelogin() bool {
	return !a.closed && !a.managementIsCLI() && a.Reader == nil && a.Switcher == nil && a.LiveSource == nil &&
		!a.standaloneClaudeParent()
}

func (a *App) closeBatchReloginDemo() {
	a.managementBatchRelogin = nil
	a.managementFocusTarget = batchReloginEntryKey
}

type batchReloginOutcome uint8

const (
	batchReloginVerified batchReloginOutcome = iota
	batchReloginMismatch
	batchReloginSkipped
)

var batchReloginAccounts = [...]struct {
	label   string
	outcome batchReloginOutcome
}{
	{"claude / main", batchReloginVerified},
	{"claude / side", batchReloginMismatch},
	{"codex / side", batchReloginVerified},
}

// batchReloginTable is what the selection table borrows from the Account
// tab's account states: the column titles and each account's state and
// deadline, keyed by the account's label. A demo without it shows the
// accounts alone.
type batchReloginTable struct {
	columns [3]string
	views   map[string]accountsRowView
}

// batchReloginTableMinWidth is the width the selection table needs at standard
// text size; narrower windows and larger text stack each row as a card.
const batchReloginTableMinWidth = 420

type batchReloginDemo struct {
	Japanese bool
	table    batchReloginTable

	selected [len(batchReloginAccounts)]bool
	queue    []int
	current  int
	results  []batchReloginOutcome
	focus    string
}

func (d *batchReloginDemo) text(english, japanese string) string {
	if d.Japanese {
		return japanese
	}
	return english
}

func (d *batchReloginDemo) View(c *ui.Context) {
	t := c.Theme()
	ui.Column(c.Key("batch-relogin-demo")).FillWidth().Gap(t.Space(2)).Children(func() {
		ui.Text(c, d.text("Batch re-login demo", "一括再ログインのデモ")).Role(ui.RoleHeading).Level(2).Bold().FontSize(t.Rem(1.15))
		ui.Text(c, d.text(
			"Fictional accounts",
			"架空のアカウント",
		)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
		ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(2)).Radius(t.Radius).
			Background(t.Surface).Border(1, t.Border).Children(func() {
			switch {
			case len(d.queue) == 0:
				d.selectionView(c)
			case d.current == len(d.queue):
				d.resultsView(c)
			default:
				d.accountView(c)
			}
		})
	})
}

func (d *batchReloginDemo) selectionView(c *ui.Context) {
	t := c.Theme()
	title := d.text("Choose accounts", "アカウントを選択")
	ui.Text(c, title).Bold().Role(ui.RoleHeading).Level(3)
	ui.CheckboxGroup(c, d.text("Select all", "すべて選択"), func() {
		if managementContentFits(c, batchReloginTableMinWidth+2*t.Space(3)) {
			d.selectionTable(c)
		} else {
			d.selectionCards(c)
		}
	}).FillWidth().Gap(t.Space(1))
	hasSelection := false
	for _, selected := range d.selected {
		hasSelection = hasSelection || selected
	}
	review := d.action(c, "review", "key", d.text("Review selected accounts", "選択したアカウントを確認"), func() {
		for i, selected := range d.selected {
			if selected {
				d.queue = append(d.queue, i)
			}
		}
		d.focus = "approve"
	}).Disabled(!hasSelection)
	if !hasSelection {
		reason := d.text("Select at least one account to review.", "確認するアカウントを 1 件以上選んでください。")
		review.Description(reason)
		ui.Text(c, reason).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
}

// selectionCheckbox is the account cell of a selection row: its check box.
func (d *batchReloginDemo) selectionCheckbox(c *ui.Context, i int) {
	account := batchReloginAccounts[i]
	ui.Checkbox(c.Key(account.label), &d.selected[i], account.label).FocusBind(&d.focus, account.label)
}

// selectionTable is the Account tab's table of account states with a check
// box in its Account cell.
func (d *batchReloginDemo) selectionTable(c *ui.Context) {
	columns := []tableColumn{{d.table.columns[0], 1.4}, {d.table.columns[1], 1.3}, {d.table.columns[2], 1.1}}
	readOnlyTable(c, d.text("Account states", "全アカウントの状態"), columns, tableRows{
		count: len(batchReloginAccounts),
		key:   func(i int) string { return batchReloginAccounts[i].label },
		cell: func(i, column int) {
			view, ok := d.table.views[batchReloginAccounts[i].label]
			switch {
			case column == 0:
				d.selectionCheckbox(c, i)
			case !ok:
			case column == 1:
				view.state()
			default:
				view.deadline()
			}
		},
	})
}

// selectionCards stacks each account of the selection as a card at narrow
// widths or larger text.
func (d *batchReloginDemo) selectionCards(c *ui.Context) {
	t := c.Theme()
	for i, account := range batchReloginAccounts {
		view, ok := d.table.views[account.label]
		ui.Column(c.Key("card:" + account.label)).FillWidth().MinWidth(0).Gap(t.Space(.75)).Padding(t.Space(1.5)).
			Background(t.Background).Radius(t.Radius).Children(func() {
			d.selectionCheckbox(c, i)
			if !ok {
				return
			}
			view.state()
			ui.Column(c).FillWidth().Gap(t.Space(.25)).AlignItems(ui.Start).Children(func() {
				ui.Text(c, d.table.columns[2]).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
				view.deadline()
			})
		})
	}
}

func (d *batchReloginDemo) accountView(c *ui.Context) {
	t := c.Theme()
	account := batchReloginAccounts[d.queue[d.current]]
	ui.Text(c, fmt.Sprintf(d.text("Account %d of %d", "%d / %d 件目"), d.current+1, len(d.queue))).
		FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	ui.Text(c, account.label).Bold().Role(ui.RoleHeading).Level(3)
	if d.current < len(d.results) {
		label, detail, color := d.outcome(t, d.results[d.current])
		ui.Text(c, label).TextColor(color).Bold().Role(ui.RoleStatus)
		ui.Text(c, detail).FillWidth().FontSize(t.Rem(.85))
		next := d.text("Next account", "次のアカウントへ")
		if d.current+1 == len(d.queue) {
			next = d.text("Show results", "結果を表示")
		}
		d.action(c, "next", "check", next, func() {
			d.current++
			d.focus = "approve"
			if d.current == len(d.queue) {
				d.focus = "restart"
			}
		})
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		d.action(c, "approve", "check", d.text("Approve simulated re-login", "模擬再ログインを承認"), func() {
			d.results = append(d.results, account.outcome)
			d.focus = "next"
		}).Description(account.label)
		d.action(c, "skip", "close", d.text("Skip this account", "このアカウントをスキップ"), func() {
			d.results = append(d.results, batchReloginSkipped)
			d.focus = "next"
		}).Description(account.label)
	})
}

func (d *batchReloginDemo) resultsView(c *ui.Context) {
	t := c.Theme()
	ui.Text(c, d.text("Simulation results", "シミュレーション結果")).Bold().Role(ui.RoleHeading).Level(3)
	for i, index := range d.queue {
		account := batchReloginAccounts[index]
		label, detail, color := d.outcome(t, d.results[i])
		ui.Column(c.Key(account.label)).FillWidth().Gap(t.Space(.5)).Children(func() {
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
				ui.Text(c, account.label).Bold()
				ui.Text(c, label).Bold().TextColor(color)
			})
			ui.Text(c, detail).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		})
	}
	d.action(c, "restart", "refresh", d.text("Choose accounts again", "アカウントを選び直す"), func() {
		*d = batchReloginDemo{Japanese: d.Japanese, focus: batchReloginAccounts[0].label}
	})
}

func (d *batchReloginDemo) outcome(t *ui.Theme, outcome batchReloginOutcome) (label, detail string, color ui.Color) {
	switch outcome {
	case batchReloginVerified:
		return d.text("Succeeded", "成功"),
			d.text("The simulated sign-in matched this account.", "模擬ログインの識別子がこのアカウントと一致しました。"), t.Success
	case batchReloginMismatch:
		return d.text("Failed", "失敗"),
			d.text("The simulated sign-in returned a different identity.", "模擬ログインの識別子がこのアカウントと一致しませんでした。"), t.Danger
	default:
		return d.text("Skipped", "スキップ"),
			d.text("You skipped this account.", "このアカウントをスキップしました。"), t.TextMuted
	}
}

func (d *batchReloginDemo) action(c *ui.Context, key, icon, label string, run func()) ui.Element {
	return actionButton(c.Key(key), icon, label, true).FocusBind(&d.focus, key).
		HandleInput(ignoreRepeatedActivation).OnClick(run)
}
