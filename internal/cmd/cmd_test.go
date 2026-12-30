package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

func TestRootUnknownCommand(t *testing.T) {
	if got := root([]string{"missing"}, testNewApp); got != constants.ExitUsage {
		t.Fatalf("expected usage exit, got %d", got)
	}
}

func TestRootVersionAliases(t *testing.T) {
	for _, alias := range [][]string{{"version"}, {"--version"}, {"-v"}} {
		got, output := captureStdout(t, func() int { return root(alias, testNewApp) })
		if got != constants.ExitOK {
			t.Fatalf("%v: expected ok exit, got %d", alias, got)
		}
		if output != toolName+" "+toolVersion+"\n" {
			t.Fatalf("%v: unexpected output: %q", alias, output)
		}
	}
}

func TestRootVersionJSONAdvertisesRunCapabilities(t *testing.T) {
	for _, args := range [][]string{{"version", "--json"}, {"version", "--format", "json"}} {
		exit, output := captureStdout(t, func() int { return root(args, testNewApp) })
		if exit != constants.ExitOK {
			t.Fatalf("%v: expected ok exit, got %d", args, exit)
		}
		report := decodeReport[versionReport](t, output, "version_report")
		for _, want := range []string{
			"codex-terminal-local-v1",
			"codex-thread-turn-state-v1",
			"codex-terminal-queue-v1",
			"codex-terminal-resume-queue-v1",
			"managed-headless-resume-v1",
		} {
			if !slices.Contains(report.Capabilities, want) {
				t.Fatalf("%v: capabilities = %v, missing %s", args, report.Capabilities, want)
			}
		}
	}
}

func TestBuildVersionReport(t *testing.T) {
	report := buildVersionReport()
	if report.Major != 0 || report.Minor != 29 || report.Patch != 0 || report.Contract != "pre_stable" {
		t.Fatalf("unexpected version semantics: %+v", report)
	}
}

// helpGolden is `kae help` in English: the English rendering of printHelp's
// sections must equal it byte for byte.
func helpGolden(t *testing.T) string {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("testdata", "help.en.golden"))
	if err != nil {
		t.Fatal(err)
	}
	return string(golden)
}

func TestRootHelpAliases(t *testing.T) {
	golden := helpGolden(t)
	for _, alias := range []string{"help", "--help", "-h"} {
		got, output := captureStdout(t, func() int { return root([]string{alias}, testNewApp) })
		if got != constants.ExitOK {
			t.Fatalf("expected ok exit for %s, got %d", alias, got)
		}
		if output != golden {
			t.Fatalf("help output for %s differs from testdata/help.en.golden:\n%s", alias, output)
		}
	}
}

func TestRootHelpInJapaneseKeepsSynopsesAndJSONModeStaysEnglish(t *testing.T) {
	l10ntest.UseJapanese(t)
	golden := helpGolden(t)
	for _, alias := range []string{"help", "--help", "-h"} {
		got, output := captureStdout(t, func() int { return root([]string{alias}, testNewApp) })
		if got != constants.ExitOK {
			t.Fatalf("expected ok exit for %s, got %d", alias, got)
		}
		for _, want := range []string{
			"使い方:\n", "フラグ（構造化出力に対応するコマンド）:\n",
			"対応ツール: " + strings.Join(constants.Tools, "、") + "\n",
			"  kae quota watch [--include-local-usage] [--codex-live-file|--codex-shared-file ACCOUNT] [--json]\n" +
				"                                      10分ごとに利用枠を取得し、このペースでの予測を表示\n" +
				"  kae quota watch --local-only [--json]\n",
		} {
			if !strings.Contains(output, want) {
				t.Errorf("%s: Japanese help lacks %q:\n%s", alias, want, output)
			}
		}
		// Every synopsis and flag name of the English starts a Japanese line verbatim.
		for _, line := range strings.Split(golden, "\n") {
			if !strings.HasPrefix(line, "  kae ") && !strings.HasPrefix(line, "  --") {
				continue
			}
			// The synopsis ends where the padding of two or more spaces starts.
			text, _, _ := strings.Cut(strings.TrimPrefix(line, "  "), "  ")
			synopsis := "  " + text
			if !strings.Contains(output, "\n"+synopsis) {
				t.Errorf("%s: Japanese help lacks the synopsis %q", alias, synopsis)
			}
		}
		if strings.Contains(output, "switch every tool now") {
			t.Errorf("%s: Japanese help still holds English descriptions:\n%s", alias, output)
		}
	}
	got, output := captureStdout(t, func() int { return root([]string{"--help", "--json"}, testNewApp) })
	if got != constants.ExitOK || output != golden {
		t.Fatalf("JSON mode help: exit %d, want the English golden:\n%s", got, output)
	}
}

func TestSplitArgs(t *testing.T) {
	flags, positionals := splitArgs([]string{"all", "main", "--yes", "--format", "json", "--dry-run"})
	if strings.Join(positionals, " ") != "all main" {
		t.Fatalf("positionals: %v", positionals)
	}
	if strings.Join(flags, " ") != "--yes --format json --dry-run" {
		t.Fatalf("flags: %v", flags)
	}
}

func TestSplitArgsValueFlags(t *testing.T) {
	// shared value flags are always recognized
	for _, flagName := range []string{"--format", "--config"} {
		flags, positionals := splitArgs([]string{flagName, "value", "tool", "account"})
		if len(flags) != 2 || flags[1] != "value" {
			t.Fatalf("%s: value not kept with flag: flags=%v", flagName, flags)
		}
		if strings.Join(positionals, " ") != "tool account" {
			t.Fatalf("%s: positionals broken: %v", flagName, positionals)
		}
	}
	// command-specific value flags are passed by the call site (both dash forms)
	for _, form := range []string{"--mode", "-mode"} {
		flags, positionals := splitArgs([]string{form, "env", "tool", "account"}, "--mode")
		if len(flags) != 2 || flags[1] != "env" {
			t.Fatalf("%s: value not kept with flag: flags=%v", form, flags)
		}
		if strings.Join(positionals, " ") != "tool account" {
			t.Fatalf("%s: positionals broken: %v", form, positionals)
		}
	}
	// without registration the value is (correctly) a positional
	flags, positionals := splitArgs([]string{"--mode", "env"})
	if len(flags) != 1 || len(positionals) != 1 {
		t.Fatalf("unregistered flag must not consume a value: %v %v", flags, positionals)
	}
	// kae add registers --identity as a value flag (regression: its value was
	// misclassified as the tool/account positional).
	flags, positionals = splitArgs([]string{"--no-login", "--identity", "you@example.com", "agy", "kazsky"}, "--identity")
	if strings.Join(positionals, " ") != "agy kazsky" {
		t.Fatalf("--identity value leaked into positionals: %v", positionals)
	}
	if strings.Join(flags, " ") != "--no-login --identity you@example.com" {
		t.Fatalf("--identity value not kept with flag: %v", flags)
	}
}

func TestParseCommonJSONShorthand(t *testing.T) {
	opts, ok := parseCommon("x", []string{"--json"}, false, nil)
	if !ok || opts.Format != formatJSON {
		t.Fatalf("unexpected: %+v ok=%v", opts, ok)
	}
	_, ok = parseCommon("x", []string{"--format", "yaml"}, false, nil)
	if ok {
		t.Fatal("expected parse failure for unsupported format")
	}
}

func captureStdout(t *testing.T, run func() int) (int, string) {
	t.Helper()
	return captureFile(t, &os.Stdout, run)
}

// captureDir is the temporary directory as the test binary started, read
// before any test points TMPDIR somewhere else.
var captureDir = os.TempDir()

// captureFile points *stream at a temporary file while run runs and returns
// what run wrote. A file, unlike a pipe, never blocks a writer whose output
// outgrows a pipe's buffer, and needs no reader goroutine, which would keep a
// synctest bubble from advancing its clock.
func captureFile(t *testing.T, stream **os.File, run func() int) (int, string) {
	t.Helper()
	file, err := os.CreateTemp(captureDir, "kae-capture-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	old := *stream
	*stream = file
	code := run()
	*stream = old
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return code, string(output)
}
