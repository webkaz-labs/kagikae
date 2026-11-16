package overview

import (
	"context"
	"time"
)

type App struct {
	Japanese     bool
	Accounts     []Account
	Now          func() time.Time
	ThemeChanged func(int)
	Publish      func(func())
	LiveSource   Source
	DemoSource   Source
	ThemeIndex   int
	filter       string
	selected     string
	loading      bool
	failed       bool
	live         bool
	cancel       context.CancelFunc
}

func New(japanese bool) *App {
	a := &App{Japanese: japanese, Now: time.Now}
	a.Accounts = demo(a.Now())
	a.selected = a.Accounts[0].key()
	a.DemoSource = func(context.Context) ([]Account, error) { return demo(a.Now()), nil }
	return a
}

func (a *App) Close() {
	if a.cancel != nil {
		a.cancel()
	}
}
func (a *App) chooseFilter(tool string) { a.filter = tool; a.reconcile() }
func (a *App) reconcile() {
	rows := visible(a.Accounts, a.filter)
	for _, row := range rows {
		if row.key() == a.selected {
			return
		}
	}
	a.selected = ""
	if len(rows) > 0 {
		a.selected = rows[0].key()
	}
}

func (a *App) refresh(live bool) {
	if a.loading || a.Publish == nil {
		return
	}
	source := a.DemoSource
	if live {
		source = a.LiveSource
	}
	if source == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.loading = true
	a.failed = false
	go func() {
		rows, err := source(ctx)
		a.Publish(func() {
			if ctx.Err() != nil {
				return
			}
			a.loading = false
			a.failed = err != nil
			if err == nil {
				a.Accounts = rows
				a.live = live
				a.reconcile()
			}
			cancel()
		})
	}()
}
