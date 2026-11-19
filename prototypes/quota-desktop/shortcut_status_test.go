package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func TestShortcutRegistrationStatus(t *testing.T) {
	tr := func(en, _ string) string { return en }
	s, a := &desktopShell{}, overview.New(false)
	s.registerShortcut(a, "", tr)
	if a.ShortcutStatus != "" {
		t.Fatal(a.ShortcutStatus)
	}
	const accelerator = "CmdOrCtrl+Shift+Space"
	s.registerShortcut(a, accelerator, tr)
	if a.ShortcutStatus != overview.ShortcutWindowOnly {
		t.Fatal(a.ShortcutStatus)
	}
	for _, tc := range []struct {
		name        string
		earlyAnswer bool
		fail        bool
		want        overview.ShortcutStatus
	}{
		{"accepted", false, false, overview.ShortcutRegistered},
		{"declined during registration", true, false, overview.ShortcutUnassigned},
		{"registration error", false, true, overview.ShortcutFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var keys func(string)
			cleaned := false
			done := s.bindShortcut(a, accelerator, tr, func(acc string, opts mygo.GlobalShortcutOptions, _ func()) (func(), error) {
				if acc != accelerator {
					t.Fatal(acc)
				}
				keys = opts.OnKeys
				if tc.earlyAnswer {
					keys("")
				}
				if tc.fail {
					return nil, errors.New("fixture error")
				}
				return func() { cleaned = true }, nil
			})
			if a.ShortcutStatus != tc.want || (done == nil) != tc.fail {
				t.Fatal(a.ShortcutStatus)
			}
			if done == nil {
				return
			}
			keys("Ctrl+Alt+.")
			if a.ShortcutStatus != overview.ShortcutAssigned || a.ShortcutAssignedKeys != "Ctrl+Alt+." {
				t.Fatal(a.ShortcutStatus, a.ShortcutAssignedKeys)
			}
			for _, invalid := range []string{"Ctrl\nAlt", "Ctrl+\u202eAlt", strings.Repeat("A", 129), "\xff"} {
				keys(invalid)
				if a.ShortcutStatus != overview.ShortcutAssigned || a.ShortcutAssignedKeys != "" {
					t.Fatal("invalid key description escaped validation")
				}
			}
			keys("")
			if a.ShortcutStatus != overview.ShortcutUnassigned || a.ShortcutAssignedKeys != "" {
				t.Fatal(a.ShortcutStatus)
			}
			s.quitting = true
			keys("Ctrl+Alt+.")
			s.quitting = false
			if a.ShortcutStatus != overview.ShortcutUnassigned {
				t.Fatal("assignment updated during quit")
			}
			done()
			if !cleaned {
				t.Fatal("lost unregister callback")
			}
		})
	}
}
