package main

import (
	"flag"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsesBundledKae(t *testing.T) {
	for _, tc := range []struct {
		args string
		pin  string
		want bool
	}{
		{pin: "pin", want: true},
		{args: "--window", pin: "pin", want: true},
		{args: "--quota-local-only", pin: "pin", want: true},
		{args: "--quota-codex-live-file", pin: "pin", want: true},
		{args: "--kae-binary=/fixture/kae", pin: "pin"},
		{args: "--kae-binary=", pin: "pin"},
		{args: "--render=/fixture/image.png", pin: "pin"},
		{args: "--render=", pin: "pin"},
		{args: "--render-view=overview", pin: "pin"},
		{args: "--activity-demo", pin: "pin"},
		{args: "--activity-current", pin: "pin"},
		{args: "--claude-parent-pilot", pin: "pin"},
		{args: "--claude-sessions-pilot", pin: "pin"},
		{args: "--claude-parent-observation", pin: "pin"},
		{args: "--claude-sessions-observation", pin: "pin"},
		{args: "--codex-desktop-link-pilot", pin: "pin"},
		{},
	} {
		flags := flag.NewFlagSet("fixture", flag.ContinueOnError)
		for _, name := range []string{"kae-binary", "render", "render-view"} {
			flags.String(name, "", "")
		}
		for _, name := range []string{
			"window", "quota-local-only", "quota-codex-live-file", "activity-demo",
			"activity-current", "claude-parent-pilot", "claude-sessions-pilot", "claude-parent-observation",
			"claude-sessions-observation", "codex-desktop-link-pilot",
		} {
			flags.Bool(name, false, "")
		}
		if err := flags.Parse(strings.Fields(tc.args)); err != nil {
			t.Fatal(err)
		}
		if got := usesBundledKae(tc.pin, flags); got != tc.want {
			t.Errorf("args %q, pin %q: bundled default = %t, want %t", tc.args, tc.pin, got, tc.want)
		}
	}
}

func TestBundledToolPath(t *testing.T) {
	if filepath.ListSeparator != ':' {
		t.Skip("macOS path list")
	}
	got := bundledToolPath("/usr/bin::.:/custom/bin", "/fixture/Local User")
	want := "/usr/bin:/custom/bin:/fixture/Local User/.local/bin:/fixture/Local User/.local/share/mise/shims:/opt/homebrew/bin:/usr/local/bin:/bin:/usr/sbin:/sbin"
	if got != want {
		t.Fatalf("bundle tool path = %q, want %q", got, want)
	}
}
