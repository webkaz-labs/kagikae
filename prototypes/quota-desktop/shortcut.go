package main

import (
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func (s *desktopShell) registerShortcut(a *overview.App, accelerator string, tr func(string, string) string) {
	if accelerator == "" {
		return
	}
	if s.tray == nil {
		a.ShortcutStatus, a.ShortcutAssignedKeys = overview.ShortcutWindowOnly, ""
		return
	}
	if unregister := s.bindShortcut(a, accelerator, tr, registerGlobalShortcut); unregister != nil {
		mygo.App.OnQuit(unregister)
	}
}

func (s *desktopShell) bindShortcut(a *overview.App, accelerator string, tr func(string, string) string,
	register func(string, mygo.GlobalShortcutOptions, func()) (func(), error),
) func() {
	// A portal may report the assignment before registration returns.
	a.ShortcutStatus, a.ShortcutAssignedKeys = overview.ShortcutRegistered, ""
	options := mygo.GlobalShortcutOptions{
		Description: tr("Open the kagikae overview", "kagikae の概要を開く"),
		OnKeys: func(keys string) {
			status := overview.ShortcutAssigned
			if keys == "" {
				status = overview.ShortcutUnassigned
				fmt.Fprintln(os.Stderr, tr("The desktop did not assign a global shortcut. Open the panel from the tray.", "デスクトップがグローバルショートカットを割り当てませんでした。トレイからパネルを開いてください。"))
			}
			if !s.quitting {
				a.ShortcutStatus, a.ShortcutAssignedKeys = status, ""
				if len(keys) <= 128 && utf8.ValidString(keys) && strings.IndexFunc(keys, func(r rune) bool { return !unicode.IsPrint(r) }) == -1 {
					a.ShortcutAssignedKeys = strings.TrimSpace(keys)
				}
				if s.management != nil && !s.management.IsDestroyed() && s.management.IsVisible() {
					s.management.Invalidate()
				}
			}
		},
	}
	unregister, err := register(accelerator, options, func() {
		if s.quitting {
			return
		}
		focusWait := a.FocusSessionWaitSummary()
		s.show(a)
		s.window.Focus()
		if focusWait {
			s.window.Invalidate()
		}
	})
	if err != nil {
		a.ShortcutStatus, a.ShortcutAssignedKeys = overview.ShortcutFailed, ""
		fmt.Fprintf(os.Stderr, tr("Could not register global shortcut %q. Check the key combination or try another. Open the panel from the tray.\n", "グローバルショートカット %q を登録できませんでした。キーの組み合わせを確認するか、別の組み合わせを指定してください。トレイからパネルを開けます。\n"), accelerator)
		return nil
	}
	return unregister
}
