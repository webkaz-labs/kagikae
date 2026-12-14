package main

import (
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/overview"
)

func TestTrayTooltipAddsStatusLines(t *testing.T) {
	for _, test := range []struct {
		name, plaintext, quota, waiting, want string
	}{
		{"app line alone", "", "", "", "kagikae"},
		{"plaintext login before quota", "Plaintext Claude login found", "Claude 5h 30%", "Waiting", "kagikae\nPlaintext Claude login found\nClaude 5h 30%\nWaiting"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := trayTooltip("kagikae", test.plaintext, test.quota, test.waiting); got != test.want {
				t.Fatalf("tooltip = %q, want %q", got, test.want)
			}
		})
	}
}

func TestTrayMenuListsNoticesAboveOpenAndQuit(t *testing.T) {
	notice := "claude/main2: Re-login needed · kae relogin claude main2"
	items := trayMenu([]string{notice}, "Open", "Quit", func() {}).Items()
	if len(items) != 5 || items[0].Label != notice || !items[0].Disabled || items[2].Label != "Open" || items[4].Label != "Quit" {
		t.Fatalf("tray menu with a notice: %+v", items)
	}
	if items := trayMenu(nil, "Open", "Quit", func() {}).Items(); len(items) != 3 || items[0].Label != "Open" {
		t.Fatalf("tray menu without notices: %+v", items)
	}
}

func TestTrayQuotaReadSchedulesBoundedChecks(t *testing.T) {
	var read trayQuotaRead
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	missing := overview.MenuBarQuotaStatus{Enabled: true, Account: "codex/main", NeedsRead: true}
	first := read.schedule(missing, now)
	if first.IsZero() || first.Sub(now) > 2*time.Second {
		t.Fatalf("missing usage did not trigger an early local read: %v", first)
	}
	if got := read.schedule(missing, now); !got.Equal(first) {
		t.Fatalf("redrawing moved the scheduled read: %v", got)
	}
	read.at, read.attempts = time.Time{}, 1
	second := read.schedule(missing, first)
	if !second.After(first) {
		t.Fatal("successive reads must be spaced apart")
	}
	read.at, read.attempts = time.Time{}, 2
	if got := read.schedule(missing, second); !got.IsZero() {
		t.Fatalf("ongoing watch must retain its regular cadence: %v", got)
	}
	missing.RecoverLocal = true
	slow := read.schedule(missing, second)
	if slow.Sub(second) != 2*time.Minute || !read.schedule(missing, second.Add(time.Second)).Equal(slow) {
		t.Fatalf("local recovery must continue with a stable, slower retry: %v", slow)
	}
	read.at = time.Time{}
	if got := read.schedule(missing, slow); got.Sub(slow) != 2*time.Minute {
		t.Fatalf("repeated local recovery must stay at the slow cadence: %v", got)
	}
	missing.SwitchVersion++
	if got := read.schedule(missing, second); got.IsZero() {
		t.Fatal("switching with a fixed display target did not restart its retry budget")
	}
	missing.Account = "codex/side"
	if got := read.schedule(missing, second); got.IsZero() {
		t.Fatal("switching to another account did not schedule a read")
	}
	missing.NeedsRead = false
	if got := read.schedule(missing, second); !got.IsZero() || read.attempts != 0 {
		t.Fatal("a complete reading did not cancel the retry sequence")
	}
}
