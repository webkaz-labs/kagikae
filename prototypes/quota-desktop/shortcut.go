package main

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func (s *desktopShell) registerShortcut(a *overview.App, accelerator string, tr func(string, string) string) {
	if accelerator == "" || s.tray == nil {
		return
	}
	options := mygo.GlobalShortcutOptions{
		Description: tr("Open the kagikae overview", "kagikae の概要を開く"),
		OnKeys: func(keys string) {
			if keys == "" {
				fmt.Fprintln(os.Stderr, tr("The desktop did not assign a global shortcut. Open the panel from the tray.", "デスクトップがグローバルショートカットを割り当てませんでした。トレイからパネルを開いてください。"))
			}
		},
	}
	err := mygo.GlobalShortcut.RegisterWith(accelerator, options, func() {
		if s.quitting {
			return
		}
		s.show(a)
		s.window.Focus()
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, tr("Could not register global shortcut %q. Check the key combination or try another. Open the panel from the tray.\n", "グローバルショートカット %q を登録できませんでした。キーの組み合わせを確認するか、別の組み合わせを指定してください。トレイからパネルを開けます。\n"), accelerator)
		return
	}
	mygo.App.OnQuit(func() { mygo.GlobalShortcut.Unregister(accelerator) })
}
