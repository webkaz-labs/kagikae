package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestBundledKaeRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct {
		name   string
		values map[string]string
		want   []string
	}{
		{name: "unsealed defaults", want: []string{"", "", "", "", ""}},
		{name: "sealed roots", values: map[string]string{
			"KagikaeXDGConfigHome": home + "/config space",
			"KagikaeXDGDataHome":   home + "/data",
			"KagikaeXDGStateHome":  home + "/state",
			"KagikaeXDGRuntimeDir": home + "/run",
			"KagikaeMiseConfigDir": home + "/mise",
		}, want: []string{home + "/config space", home + "/data", home + "/state", home + "/run", home + "/mise"}},
		{
			name: "optional keys", values: map[string]string{"KagikaeXDGStateHome": home + "/state"},
			want: []string{"", "", home + "/state", "", ""},
		},
		{name: "relative", values: map[string]string{"KagikaeXDGConfigHome": "./config"}},
		{
			name: "normalized like the CLI", values: map[string]string{"KagikaeXDGDataHome": home + "/a/../data/"},
			want: []string{"", home + "/data", "", "", ""},
		},
		{name: "empty string", values: map[string]string{"KagikaeXDGStateHome": ""}},
		{name: "embedded NUL", values: map[string]string{"KagikaeXDGStateHome": home + "/a\x00b"}},
		{name: "non-string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "MISE_CONFIG_DIR"}
			for _, key := range keys {
				t.Setenv(key, home+"/inherited")
			}
			roots, err := readBundledKaeRoots(func(key string) (string, bool, error) {
				if tc.name == "non-string" {
					return "", true, errors.New("invalid property list type")
				}
				value, present := tc.values[key]
				return value, present, nil
			})
			if tc.want == nil {
				if err == nil || roots != nil {
					t.Fatalf("invalid metadata returned %q, %v", roots, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := applyBundledKaeRoots(roots); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, key := range keys {
				got = append(got, os.Getenv(key))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("effective roots = %q, want %q", got, tc.want)
			}
		})
	}
}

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

func TestMenuBarStartupSignalDoesNotReplaceFile(t *testing.T) {
	stage, err := os.MkdirTemp(t.TempDir(), "install")
	if err != nil {
		t.Fatal(err)
	}
	proof := filepath.Join(stage, "menu-bar-ready")
	if err := signalMenuBarReady(proof); err != nil {
		t.Fatal(err)
	}
	if err := signalMenuBarReady(proof); !errors.Is(err, os.ErrExist) {
		t.Fatalf("wrote a second readiness signal: %v", err)
	}
	got, err := os.ReadFile(proof)
	if err != nil || string(got) != strconv.Itoa(os.Getpid())+"\n" {
		t.Fatalf("readiness proof = %q, %v", got, err)
	}
}
