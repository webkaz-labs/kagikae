package main

import "testing"

func TestParseMacShortcut(t *testing.T) {
	for _, tt := range []struct {
		accelerator string
		key, mods   uint32
		invalid     bool
	}{
		{accelerator: "CmdOrCtrl+Shift+Space", key: 0x31, mods: 0x0300},
		{accelerator: " option + CTRL + A ", key: 0x00, mods: 0x1800},
		{accelerator: "Command+7", key: 0x1a, mods: 0x0100},
		{accelerator: "Alt+F20", key: 0x5a, mods: 0x0800},
		{accelerator: "Cmd++", key: 0x18, mods: 0x0300},
		{accelerator: "Cmd+Plus", key: 0x18, mods: 0x0300},
		{accelerator: "Cmd+Return", key: 0x24, mods: 0x0100},
		{accelerator: "Cmd+Esc", key: 0x35, mods: 0x0100},
		{accelerator: "Cmd+Del", key: 0x75, mods: 0x0100},
		{accelerator: "Cmd+Ins", key: 0x72, mods: 0x0100},
		{accelerator: "Cmd+Num1", key: 0x53, mods: 0x0100},
		{accelerator: "Cmd+VolumeDown", key: 0x49, mods: 0x0100},
		{accelerator: "", invalid: true},
		{accelerator: "Hyper+A", invalid: true},
		{accelerator: "Cmd++A", invalid: true},
		{accelerator: "Ctrl+Shift", invalid: true},
		{accelerator: "Alt+F21", invalid: true},
	} {
		t.Run(tt.accelerator, func(t *testing.T) {
			key, mods, err := parseMacShortcut(tt.accelerator)
			if tt.invalid {
				if err == nil {
					t.Fatalf("accepted invalid shortcut with key %#x and modifiers %#x", key, mods)
				}
				return
			}
			if err != nil || key != tt.key || mods != tt.mods {
				t.Fatalf("got key %#x, modifiers %#x, error %v, want key %#x and modifiers %#x", key, mods, err, tt.key, tt.mods)
			}
		})
	}
}
