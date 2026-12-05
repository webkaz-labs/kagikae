package cmd

import (
	"encoding/binary"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMatchChromeProcargs(t *testing.T) {
	root := t.TempDir()
	profile := "--user-data-dir=" + root
	for _, tc := range []struct {
		name string
		exe  string
		argv []string
		tail string
		want bool
	}{
		{name: "exact profile", argv: []string{"", profile}, want: true},
		{name: "other profile", argv: []string{profile + "-side"}},
		{name: "argument substring", argv: []string{"--other=" + profile}},
		{name: "profile switch after terminator", argv: []string{"--", profile}},
		{name: "conflicting profile switch", argv: []string{profile, "-user-data-dir=" + root + "-side"}},
		{name: "headless", argv: []string{profile, "--headless=new"}},
		{name: "single dash headless", argv: []string{profile, "-headless"}},
		{name: "scheduled", argv: []string{profile, "--no-startup-window"}},
		{name: "helper switch", argv: []string{profile, "--type=renderer"}},
		{name: "different executable", exe: chromeExecutable + " Helper", argv: []string{profile}},
		{name: "environment cannot supply the profile", tail: profile + "\x00"},
		{name: "environment cannot supply a switch", argv: []string{profile}, tail: "--headless\x00", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := tc.exe
			if exe == "" {
				exe = chromeExecutable
			}
			data := binary.NativeEndian.AppendUint32(nil, uint32(len(tc.argv)+1))
			data = append(data, exe+"\x00\x00\x00"+exe+"\x00"...)
			for _, arg := range tc.argv {
				data = append(data, arg+"\x00"...)
			}
			if match, valid := matchChromeProcargs(append(data, tc.tail...), root); !valid || match != tc.want {
				t.Fatalf("match = %t, valid = %t, want match = %t", match, valid, tc.want)
			}
			if tc.want {
				if match, valid := matchChromeProcargs(data[:len(data)-1], root); valid || match {
					t.Fatal("truncated argument vector was accepted")
				}
			}
		})
	}
}

func TestHandoffChromeForeground(t *testing.T) {
	target := chromeForegroundProcess{pid: 42, start: unix.Timeval{Sec: 1}}
	forwarder := chromeForegroundProcess{pid: 43, start: unix.Timeval{Sec: 2}}
	reused := chromeForegroundProcess{pid: 42, start: unix.Timeval{Sec: 2}}
	for _, tc := range []struct {
		name      string
		snapshots [][]chromeForegroundProcess
		frontAt   int
		denied    bool
		requested bool
		confirmed bool
	}{
		{"cold or forwarded launch", [][]chromeForegroundProcess{nil, {target, forwarder}, {target}, {target}, {target}, {target}, {target}}, 7, false, true, true},
		{"already frontmost", [][]chromeForegroundProcess{{target}, {target}, {target}}, 3, false, false, true},
		{"no candidate", [][]chromeForegroundProcess{nil, nil}, 0, false, false, false},
		{"ambiguous candidates", [][]chromeForegroundProcess{{target, forwarder}, {target, forwarder}}, 0, false, false, false},
		{"identity changed after authorization", [][]chromeForegroundProcess{{target}, {target}, {reused}}, 3, false, false, false},
		{"identity changed after activation", [][]chromeForegroundProcess{{target}, {target}, {target}, {reused}}, 4, false, true, false},
		{"authorization revoked", [][]chromeForegroundProcess{{target}, {target}, {target}}, 0, true, false, false},
		{"focus unconfirmed", [][]chromeForegroundProcess{{target}, {target}, {target}, {target}}, 0, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index := 0
			var activated []chromeForegroundProcess
			got := handoffChromeForeground(func() []chromeForegroundProcess {
				if index >= len(tc.snapshots) {
					t.Fatal("foreground lookup continued past its budget")
				}
				index++
				return tc.snapshots[index-1]
			}, func(candidate chromeForegroundProcess) bool {
				return candidate.pid == target.pid && index == tc.frontAt
			}, func(candidate chromeForegroundProcess) bool {
				activated = append(activated, candidate)
				return true
			}, func() bool {
				return index < len(tc.snapshots)
			}, func() bool {
				return !tc.denied
			})
			var want []chromeForegroundProcess
			if tc.requested {
				want = []chromeForegroundProcess{target}
			}
			if !slices.Equal(activated, want) || got != tc.confirmed {
				t.Fatalf("activated = %v, confirmed = %t, want %v and %t", activated, got, want, tc.confirmed)
			}
		})
	}
}

func TestChromePlacementSelectsNamedApproval(t *testing.T) {
	const approved = 100
	for _, tc := range []struct {
		name   string
		titles []uintptr
		want   int
	}{
		{"another approval for the same account", []uintptr{101}, 0},
		{"one matching approval", []uintptr{101, approved}, 1},
		{"ambiguous title", []uintptr{approved, approved}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := chromeWindowAPI{
				count:   func(uintptr) int { return len(tc.titles) },
				at:      func(_ uintptr, i int) uintptr { return uintptr(i + 1) },
				timeout: func(uintptr, float32) int32 { return 0 },
				copyAttribute: func(window, _ uintptr, value *uintptr) int32 {
					*value = tc.titles[window-1]
					return 0
				},
				release: func(uintptr) {},
				equal:   func(first, second uintptr) bool { return first == second },
			}
			window, count := api.findNamedWindow(t.Context(), 0, 0, approved)
			if count != tc.want || count == 1 && window != 2 {
				t.Fatalf("window = %d, matching count = %d", window, count)
			}
		})
	}
}
