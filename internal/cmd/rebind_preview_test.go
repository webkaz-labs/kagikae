package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func TestPinRebindPreviewIsReadOnly(t *testing.T) {
	app := storeLinkTestApp(t)
	captureClaude(t, app, "zeta", sideToken)
	writeConfigFile(t, app, `
[security]
secret_backend = "file"
[profiles.main.accounts]
claude = "main"
codex = "main"
[profiles.main.companions.gh]
GH_TOKEN = ""
[profiles.side.accounts]
claude = "side"
codex = "main"
[profiles.side.companions.git]
email = "you@example.com"
name = "Private fixture value"
[profiles.side.companions.gh]
GH_TOKEN = ""
`)
	t.Setenv("HOME", app.Env.Home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(app.Paths.ConfigDir))
	t.Setenv("XDG_DATA_HOME", filepath.Dir(app.Paths.DataDir))
	t.Setenv("XDG_STATE_HOME", filepath.Dir(app.Paths.StateDir))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(app.Paths.RuntimeDir))
	t.Setenv("MISE_CONFIG_DIR", filepath.Join(app.Env.Home, "mise"))
	t.Chdir(t.TempDir())
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return runPin(context.Background(), app, commonOpts{Format: formatText}, "main", modeIsolated, false)
	})
	mustExit(t, constants.ExitOK, code, out)

	pinID := paths.PinID(dir)
	// A preview must succeed even when the credential payloads are unavailable
	// and must leave the absent legacy breadcrumb and lock file absent.
	for _, path := range []string{
		app.Paths.PinRecordFile(pinID),
		filepath.Join(app.Paths.LocksDir(), "pin-"+pinID+".lock"),
	} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(app.Paths.SecretsDir(), filepath.Join(app.Env.Home, "offline-captures")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, ".git/info/exclude", "# fixture exclude\n")
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	const rawBindingValue = "PRIVATE_BINDING_CANARY/unsafe value"
	jsonPreviewArgs := []string{"pin", "--dry-run", "--json", "claude", "side"}
	stub := &runnertest.Fake{Code: 1}
	runner.With(stub, func() {
		for _, tc := range []struct {
			name                       string
			argv                       []string
			child                      bool
			exit                       int
			message                    string
			target                     string
			profile                    string
			companion                  []string
			replace, with              string
			commentsOnly, writeFailure bool
		}{
			{
				name: "rebind", argv: []string{"pin", "--dry-run", "--json", "cl", "side"},
				target: "side", profile: "side", companion: []string{"GH_TOKEN", "GIT_CONFIG_GLOBAL"},
			},
			{
				name: "ad hoc with no companions", argv: []string{"p", "claude", "zeta", "--format", "json", "--dry-run"},
				target: "zeta",
			},
			{
				name: "human text", argv: []string{"pin", "--dry-run", "claude", "side"},
				message: "from account main to side (isolated)",
			},
			{
				name: "default bind", argv: []string{"pin", "--dry-run", "--json"}, exit: constants.ExitUsage,
				message: "requires the single-tool form",
			},
			{
				name: "profile bind", argv: []string{"pin", "--dry-run", "--json", "side"}, exit: constants.ExitUsage,
				message: "requires the single-tool form",
			},
			{
				name: "no link", argv: []string{"pin", "--dry-run", "--json", "--no-link", "claude", "side"}, exit: constants.ExitUsage,
				message: "does not support --no-link",
			},
			{
				name: "explicit no link false", argv: []string{"pin", "--dry-run", "--json", "--no-link=false", "claude", "side"}, exit: constants.ExitUsage,
				message: "does not support --no-link",
			},
			{
				name: "mode flags", argv: []string{"pin", "--dry-run", "--json", "-s", "-i", "claude", "side"}, exit: constants.ExitUsage,
				message: "do not apply",
			},
			{
				name: "ignored flags", argv: []string{"pin", "--json", "claude", "side", "--", "--dry-run"}, exit: constants.ExitUsage,
				message: "usage: kae pin",
			},
			{
				name: "ancestor only", argv: []string{"pin", "--dry-run", "--json", "claude", "side"}, child: true, exit: constants.ExitNotFound,
				message: "this directory is not bound",
			},
			{
				name: "missing capture", argv: []string{"pin", "--dry-run", "--json", "claude", "beta"}, exit: constants.ExitNotFound,
				message: "is not captured",
			},
			{
				name: "directory reference", argv: []string{"pin", "--dry-run", "--json", "claude", ".."}, exit: constants.ExitUsage,
				message: "invalid account name",
			},
			{name: "invalid fragment mode", replace: fragModePrefix, with: fragModePrefix + rawBindingValue},
			{name: "invalid fragment profile", replace: fragProfilePrefix, with: fragProfilePrefix + rawBindingValue},
			{name: "invalid fragment tool", replace: fragAccountPrefix + "codex=", with: fragAccountPrefix + rawBindingValue + "=main"},
			{name: "invalid fragment account", replace: fragAccountPrefix + "codex=", with: fragAccountPrefix + "codex=" + rawBindingValue},
			{name: "unknown fragment metadata", replace: fragModePrefix, with: "# kae:unknown=" + rawBindingValue + "\n" + fragModePrefix + modeIsolated},
			{name: "comments only", commentsOnly: true},
			{name: "no env table", replace: "[env]"},
			{name: "missing target home", replace: isolationEnvVar(constants.ToolClaude) + " = "},
			{name: "nonstring sibling home", replace: isolationEnvVar(constants.ToolCodex) + " = ", with: isolationEnvVar(constants.ToolCodex) + " = 9"},
			{name: "relative sibling home", replace: isolationEnvVar(constants.ToolCodex) + " = ", with: isolationEnvVar(constants.ToolCodex) + ` = "relative"`},
			{name: "tree cannot contain codex", replace: fragModePrefix, with: fragModePrefix + modeTree},
			{name: "duplicate mode", replace: fragModePrefix, with: fragModePrefix + modeIsolated + "\n" + fragModePrefix + modeIsolated},
			{name: "duplicate profile", replace: fragProfilePrefix, with: fragProfilePrefix + "main\n" + fragProfilePrefix + "main"},
			{name: "duplicate account", replace: fragAccountPrefix + "codex=", with: fragAccountPrefix + "codex=main\n" + fragAccountPrefix + "codex=main"},
			{name: "delimiterless account", replace: fragAccountPrefix + "codex=", with: fragAccountPrefix + "codex=main\n" + fragAccountPrefix + "codex"},
			{
				name: "legacy binding without credential export", argv: jsonPreviewArgs,
				replace: credentialEnvVar(constants.ToolClaude) + " = ",
				target:  "side", profile: "side", companion: []string{"GH_TOKEN", "GIT_CONFIG_GLOBAL"},
			},
			{name: "JSON stdout write fails", argv: jsonPreviewArgs, exit: constants.ExitError, writeFailure: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if tc.child {
					t.Chdir(child)
				}
				if tc.replace != "" || tc.commentsOnly {
					body := readFile(t, fragmentRelPath)
					changed := editPinPreviewFixture(t, body, tc.replace, tc.with, tc.commentsOnly)
					writeFile(t, fragmentRelPath, changed)
					t.Cleanup(func() { writeFile(t, fragmentRelPath, body) })
					if tc.argv == nil {
						tc.argv = jsonPreviewArgs
						tc.exit, tc.message = constants.ExitUnsafeRefused, "invalid directory binding metadata"
					}
				}
				before := pinPreviewTree(t, app.Env.Home, dir)
				var out string
				code, stderr := captureStderr(t, func() int {
					if tc.writeFailure {
						readOnly, err := os.Open(fragmentRelPath)
						if err != nil {
							t.Fatal(err)
						}
						defer readOnly.Close()
						stdout := os.Stdout
						os.Stdout = readOnly
						defer func() { os.Stdout = stdout }()
						return Root(tc.argv)
					}
					var code int
					code, out = captureStdout(t, func() int { return Root(tc.argv) })
					return code
				})
				mustExit(t, tc.exit, code, out)
				if tc.writeFailure {
					if !strings.HasPrefix(stderr, "kae: ") {
						t.Fatalf("JSON encoder failure diagnostic = %q", stderr)
					}
				} else if stderr != "" {
					t.Fatalf("unexpected stderr: %s", stderr)
				}
				for _, private := range []string{mainToken, sideToken, "codex-main-token", "secret_ref", "you@example.com", "Private fixture value", "exec(command", "PRIVATE_BINDING_CANARY"} {
					if strings.Contains(out, private) {
						t.Fatal("preview exposed private fixture data")
					}
				}
				if after := pinPreviewTree(t, app.Env.Home, dir); !maps.Equal(before, after) {
					t.Fatal("preview changed fixture paths, bytes, permissions or modification times")
				}
				switch {
				case tc.writeFailure:
				case tc.exit != constants.ExitOK:
					var report errorReport
					if err := json.Unmarshal([]byte(out), &report); err != nil ||
						report.SchemaVersion != constants.SchemaVersion || report.OK || report.ErrorCode != constants.ErrorCode(tc.exit) ||
						!strings.Contains(report.Message, tc.message) {
						t.Fatalf("refusal = %s, decode error %v", out, err)
					}
				case tc.target == "":
					if !strings.Contains(out, tc.message) {
						t.Fatalf("human preview = %s", out)
					}
				default:
					var report rebindPreview
					decodeErr := json.Unmarshal([]byte(out), &report)
					if decodeErr != nil || report.SchemaVersion != constants.SchemaVersion || !report.OK || !report.DryRun ||
						report.Directory != dir || report.Tool != constants.ToolClaude || report.Mode != constants.ModeIsolated ||
						report.BeforeAccount != "main" || report.Account != tc.target || report.BeforeProfile != "main" ||
						report.AfterProfile != tc.profile ||
						!maps.Equal(report.AfterAccounts, map[string]string{constants.ToolClaude: tc.target, constants.ToolCodex: "main"}) ||
						report.CompanionEnv == nil || !slices.Equal(report.CompanionEnv, tc.companion) {
						t.Fatalf("unexpected preview: %s, decode error %v", out, decodeErr)
					}
					var fields map[string]json.RawMessage
					if err := json.Unmarshal([]byte(out), &fields); err != nil ||
						!slices.Equal(slices.Sorted(maps.Keys(fields)), []string{
							"account", "after_accounts", "after_profile", "before_account", "before_profile",
							"companion_env", "directory", "dry_run", "mode", "ok", "review_digest", "schema_version", "tool",
						}) {
						t.Fatalf("unexpected JSON report fields: %s", out)
					}
				}
			})
		}
	})
	if stub.Name != "" {
		t.Errorf("preview ran %s with %v", stub.Name, stub.Args)
	}
}

func editPinPreviewFixture(t *testing.T, body, prefix, replacement string, commentsOnly bool) string {
	t.Helper()
	if commentsOnly {
		header, _, found := strings.Cut(body, "\n[env]\n")
		if !found {
			t.Fatal("fixture has no environment table")
		}
		var comments strings.Builder
		for line := range strings.SplitSeq(header, "\n") {
			if strings.HasPrefix(line, "#") {
				comments.WriteString(line + "\n")
			}
		}
		return comments.String()
	}
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, prefix) {
			if replacement != "" {
				replacement += "\n"
			}
			return strings.Replace(body, line+"\n", replacement, 1)
		}
	}
	t.Fatalf("fixture has no line starting with %q", prefix)
	return ""
}

type pinPreviewEntry struct {
	mode    fs.FileMode
	modTime time.Time
	content [sha256.Size]byte
	link    string
}

func pinPreviewTree(t *testing.T, roots ...string) map[string]pinPreviewEntry {
	t.Helper()
	tree := make(map[string]pinPreviewEntry)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			file := pinPreviewEntry{mode: info.Mode(), modTime: info.ModTime()}
			switch {
			case info.Mode().IsRegular():
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				file.content = sha256.Sum256(data)
			case info.Mode()&fs.ModeSymlink != 0:
				file.link, err = os.Readlink(path)
				if err != nil {
					return err
				}
			}
			tree[path] = file
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return tree
}
