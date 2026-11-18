package main

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// CarbonEvents.h and CarbonEventsCore.h define the hot-key API and event IDs.
const (
	carbonKeyboard        = 0x6b657962 // 'keyb'
	carbonHotKeyPressed   = 5
	carbonDirectObject    = 0x2d2d2d2d // '----'
	carbonHotKeyIDType    = 0x686b6964 // 'hkid'
	carbonHotKeyExclusive = 1 << 0
	carbonNotHandled      = -9874

	carbonCommand = 1 << 8
	carbonShift   = 1 << 9
	carbonOption  = 1 << 11
	carbonControl = 1 << 12
)

type (
	carbonHotKeyID  struct{ signature, id uint32 }
	carbonEventType struct{ class, kind uint32 }
)

// registerGlobalShortcut is called on the GUI thread from App.WhenReady.
// Carbon dispatches the press on that thread's application event target.
func registerGlobalShortcut(accelerator string, _ mygo.GlobalShortcutOptions, fn func()) (func(), error) {
	key, modifiers, err := parseMacShortcut(accelerator)
	if err != nil {
		return nil, err
	}
	carbon, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	var (
		applicationTarget func() uintptr
		register          func(uint32, uint32, carbonHotKeyID, uintptr, uint32, *uintptr) int32
		unregister        func(uintptr) int32
		installHandler    func(uintptr, uintptr, uintptr, *carbonEventType, uintptr, *uintptr) int32
		removeHandler     func(uintptr) int32
		getParameter      func(uintptr, uint32, uint32, *uint32, uintptr, *uintptr, *carbonHotKeyID) int32
	)
	for _, binding := range []struct {
		name        string
		destination any
	}{
		{"GetApplicationEventTarget", &applicationTarget},
		{"RegisterEventHotKey", &register},
		{"UnregisterEventHotKey", &unregister},
		{"InstallEventHandler", &installHandler},
		{"RemoveEventHandler", &removeHandler},
		{"GetEventParameter", &getParameter},
	} {
		symbol, err := purego.Dlsym(carbon, binding.name)
		if err != nil {
			_ = purego.Dlclose(carbon)
			return nil, err
		}
		purego.RegisterFunc(binding.destination, symbol)
	}

	target := applicationTarget()
	id := carbonHotKeyID{signature: 0x4b616765, id: 1} // 'Kage'
	var hotKey uintptr
	if status := register(key, modifiers, id, target, carbonHotKeyExclusive, &hotKey); status != 0 {
		_ = purego.Dlclose(carbon)
		return nil, fmt.Errorf("RegisterEventHotKey returned %d", status)
	}
	callback := purego.NewCallback(func(_ uintptr, event uintptr, _ uintptr) int32 {
		var pressed carbonHotKeyID
		if getParameter(event, carbonDirectObject, carbonHotKeyIDType, nil, unsafe.Sizeof(pressed), nil, &pressed) != 0 || pressed != id {
			return carbonNotHandled
		}
		fn()
		return 0
	})
	var eventHandler uintptr
	eventType := carbonEventType{class: carbonKeyboard, kind: carbonHotKeyPressed}
	if status := installHandler(target, callback, 1, &eventType, 0, &eventHandler); status != 0 {
		unregister(hotKey)
		_ = purego.Dlclose(carbon)
		return nil, fmt.Errorf("InstallEventHandler returned %d", status)
	}
	return sync.OnceFunc(func() {
		unregister(hotKey)
		removeHandler(eventHandler)
		_ = purego.Dlclose(carbon)
	}), nil
}

// The virtual key codes for letters, digits and punctuation follow the ANSI
// layout, using the constants in Events.h.
var macShortcutKeys = map[string]uint32{
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
	"c": 0x08, "v": 0x09, "b": 0x0b, "q": 0x0c, "w": 0x0d, "e": 0x0e, "r": 0x0f, "y": 0x10,
	"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18,
	"9": 0x19, "7": 0x1a, "-": 0x1b, "8": 0x1c, "0": 0x1d, "]": 0x1e, "o": 0x1f, "u": 0x20,
	"[": 0x21, "i": 0x22, "p": 0x23, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28, ";": 0x29,
	"\\": 0x2a, ",": 0x2b, "/": 0x2c, "n": 0x2d, "m": 0x2e, ".": 0x2f, "`": 0x32,
	"enter": 0x24, "tab": 0x30, "space": 0x31, "backspace": 0x33, "escape": 0x35,
	"delete": 0x75, "insert": 0x72, "home": 0x73, "end": 0x77, "pageup": 0x74, "pagedown": 0x79,
	"left": 0x7b, "right": 0x7c, "down": 0x7d, "up": 0x7e,
	"f1": 0x7a, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61, "f7": 0x62, "f8": 0x64,
	"f9": 0x65, "f10": 0x6d, "f11": 0x67, "f12": 0x6f, "f13": 0x69, "f14": 0x6b, "f15": 0x71,
	"f16": 0x6a, "f17": 0x40, "f18": 0x4f, "f19": 0x50, "f20": 0x5a,
	"volumeup": 0x48, "volumedown": 0x49, "volumemute": 0x4a,
	"num0": 0x52, "num1": 0x53, "num2": 0x54, "num3": 0x55, "num4": 0x56,
	"num5": 0x57, "num6": 0x58, "num7": 0x59, "num8": 0x5b, "num9": 0x5c,
	"numdec": 0x41, "numadd": 0x45, "numsub": 0x4e, "nummult": 0x43, "numdiv": 0x4b,
}

var macShortcutAliases = map[string]string{
	"return": "enter", "esc": "escape", "del": "delete", "ins": "insert", "plus": "+",
}

func parseMacShortcut(accelerator string) (key, modifiers uint32, err error) {
	acc := strings.ToLower(strings.TrimSpace(accelerator))
	if acc == "+" || strings.HasSuffix(acc, "++") {
		acc = strings.TrimSuffix(acc, "+") + "="
		modifiers = carbonShift
	}
	parts := strings.Split(acc, "+")
	for _, raw := range parts[:len(parts)-1] {
		switch strings.TrimSpace(raw) {
		case "cmdorctrl", "commandorcontrol", "cmd", "command", "super", "meta", "win":
			modifiers |= carbonCommand
		case "ctrl", "control":
			modifiers |= carbonControl
		case "alt", "option", "altgr":
			modifiers |= carbonOption
		case "shift":
			modifiers |= carbonShift
		default:
			return 0, 0, fmt.Errorf("unknown shortcut modifier %q", raw)
		}
	}
	keyName := strings.TrimSpace(parts[len(parts)-1])
	if alias, ok := macShortcutAliases[keyName]; ok {
		keyName = alias
	}
	if keyName == "+" {
		keyName, modifiers = "=", modifiers|carbonShift
	}
	key, ok := macShortcutKeys[keyName]
	if !ok {
		return 0, 0, fmt.Errorf("unsupported shortcut key %q", keyName)
	}
	return key, modifiers, nil
}
