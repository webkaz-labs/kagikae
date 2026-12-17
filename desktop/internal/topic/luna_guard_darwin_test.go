package topic

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const lunaFixturePrompt = "Give a short English work label for these listed operations. Use only this ordered list. Do not use tools or infer completion. Keep the label under 40 characters and cite one to three listed action IDs in evidence_ids. Do not include action IDs in the label. Return availability available with reason none, or error with reason generation_failed and an empty topic and evidence list.\naction-1 read\naction-2 edit\n"

func lunaFixtureExecutor(t *testing.T) GuardedLunaExecutor {
	t.Helper()
	dir := t.TempDir()
	write := func(name, contents string, mode os.FileMode) (string, string) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
		return path, fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	}
	binary, binaryDigest := write("fixture-binary", "fixture executable bytes", 0o700)
	catalog, catalogDigest := write("fixture-catalog", `{"models":[]}`, 0o600)
	auth, _ := write("auth.json", "fictional auth", 0o600)
	identity, err := lunaAuthStat(auth)
	if err != nil {
		t.Fatal(err)
	}
	return GuardedLunaExecutor{
		binary: binary, authFile: auth, catalogFile: catalog, english: true,
		binarySHA256: binaryDigest, catalogSHA256: catalogDigest,
		authIdentity: identity,
	}
}

func TestGuardedLunaSelectsOnlyTheProvedBinaryPin(t *testing.T) {
	fixture := lunaFixtureExecutor(t)
	previous := guardedLunaBinarySHA256
	t.Cleanup(func() { guardedLunaBinarySHA256 = previous })
	for _, pin := range []string{"", fixture.binarySHA256, verifiedLunaBinarySHA256} {
		guardedLunaBinarySHA256 = pin
		executor, err := NewGuardedLunaExecutor(fixture.binary, fixture.authFile, fixture.catalogFile, true)
		if (err == nil) != (pin == verifiedLunaBinarySHA256) {
			t.Fatal("unexpected constructor result for pin")
		}
		if err == nil && reflect.ValueOf(executor.run).Pointer() != reflect.ValueOf(runner.StdinCommandRenewal).Pointer() {
			t.Fatal("guarded codex exec must not run under a runner that kills it when the request ends")
		}
	}
}

func TestGuardedLunaBoundary(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "private-test-canary")
	t.Setenv("CODEX_HOME", t.TempDir())
	validOps := []Operation{{ID: "action-1", Kind: "read"}, {ID: "action-2", Kind: "edit"}}
	for _, tc := range []struct {
		name       string
		operations []Operation
		change     func(*testing.T, *GuardedLunaExecutor)
		output     string
		mutateAuth bool
		cancel     bool
		wantCall   bool
		wantReason Reason
	}{
		{name: "validated", operations: validOps, output: `{"schema_version":1,"availability":"available","reason":"none","topic":"Review edits","evidence_ids":["action-1"]}`, wantCall: true, wantReason: ReasonNone},
		{name: "unexpected evidence", operations: validOps, output: `{"schema_version":1,"availability":"available","reason":"none","topic":"Review edits","evidence_ids":["action-3"]}`, wantCall: true, wantReason: ReasonInvalidOutput},
		{name: "forty runes", operations: validOps, output: `{"schema_version":1,"availability":"available","reason":"none","topic":"0123456789012345678901234567890123456789","evidence_ids":["action-1"]}`, wantCall: true, wantReason: ReasonInvalidOutput},
		{name: "unrecognized ordinal", operations: []Operation{{ID: "private-workspace-record", Kind: "read"}}, wantReason: ReasonInvalidInput},
		{name: "operation with metadata", operations: []Operation{{ID: "action-1", Kind: "read /private/workspace"}}, wantReason: ReasonInvalidInput},
		{name: "binary digest mismatch", operations: validOps, change: func(t *testing.T, e *GuardedLunaExecutor) { e.binarySHA256 = verifiedLunaBinarySHA256 }, wantReason: ReasonHelperUnavailable},
		{name: "catalog digest mismatch", operations: validOps, change: func(t *testing.T, e *GuardedLunaExecutor) { e.catalogSHA256 = verifiedLunaCatalogSHA256 }, wantReason: ReasonHelperUnavailable},
		{name: "auth file as artifact", operations: validOps, change: func(t *testing.T, e *GuardedLunaExecutor) {
			e.catalogFile = e.authFile
			e.catalogSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("fictional auth")))
		}, wantReason: ReasonHelperUnavailable},
		{name: "auth file changes", operations: validOps, mutateAuth: true, wantCall: true, wantReason: ReasonHelperFailed},
		{name: "auth file replaced before generation", operations: validOps, change: func(t *testing.T, e *GuardedLunaExecutor) {
			replaceLunaFixtureAuth(t, e.authFile)
		}, wantReason: ReasonHelperUnavailable},
		{name: "cancelled", operations: validOps, cancel: true, wantReason: ReasonCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := lunaFixtureExecutor(t)
			if tc.change != nil {
				tc.change(t, &executor)
			}
			var root string
			calls := 0
			executor.run = func(ctx context.Context, req runner.StdinRequest) (runner.ReadResult, error) {
				calls++
				root = filepath.Dir(req.Dir)
				assertLunaFixtureRequest(t, ctx, req, root)
				if tc.mutateAuth {
					replaceLunaFixtureAuth(t, executor.authFile)
					var pinned [14]byte
					if _, err := req.ExtraFiles[0].ReadAt(pinned[:], 0); err != nil || string(pinned[:]) != "fictional auth" {
						t.Fatalf("child would receive replacement auth: %v", err)
					}
				}
				return runner.ReadResult{Stdout: []byte(tc.output)}, nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			result := executor.Summarize(ctx, tc.operations)
			if result.Reason != tc.wantReason || tc.wantCall != (calls == 1) {
				t.Fatalf("result=%+v calls=%d", result, calls)
			}
			if tc.wantReason == ReasonNone && (result.Topic != "Review edits" || !slices.Equal(result.EvidenceIDs, []string{"action-1"})) {
				t.Fatalf("validated result lost: %+v", result)
			}
			if root != "" {
				if _, err := os.Lstat(root); !os.IsNotExist(err) {
					t.Fatalf("temporary launch root retained: %v", err)
				}
			}
		})
	}
	if prompt, _, err := guardedLunaPrompt(validOps, false); err != nil || prompt != strings.Replace(lunaFixturePrompt, "short English", "short Japanese", 1) {
		t.Fatal("Japanese prompt does not match the guarded form")
	}
}

// A process the request abandoned may still use the launch root.
func TestGuardedLunaKeepsItsRootWhileAnAbandonedProcessRuns(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	executor := lunaFixtureExecutor(t)
	settled := make(chan struct{})
	var root string
	executor.run = func(_ context.Context, req runner.StdinRequest) (runner.ReadResult, error) {
		root = filepath.Dir(req.Dir)
		return runner.ReadResult{ExitCode: -1, Settled: settled}, runner.ErrStdin
	}
	executor.Summarize(t.Context(), []Operation{{ID: "action-1", Kind: "read"}, {ID: "action-2", Kind: "edit"}})
	if root == "" {
		t.Fatal("the runner was not reached")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("root removed while the process may still use it: %v", err)
	}
	close(settled)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("root kept after the process exited")
		}
	}
}

func replaceLunaFixtureAuth(t *testing.T, target string) {
	t.Helper()
	replacement := filepath.Join(filepath.Dir(target), "replacement")
	if err := os.WriteFile(replacement, []byte("changed fictional auth"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, target); err != nil {
		t.Fatal(err)
	}
}

func assertLunaFixtureRequest(t *testing.T, ctx context.Context, req runner.StdinRequest, root string) {
	t.Helper()
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 85*time.Second {
		t.Fatal("bounded launch deadline missing")
	}
	if files, err := os.ReadDir(req.Dir); err != nil || len(files) != 0 {
		t.Fatalf("launch workspace must be empty: %v", err)
	}
	bin, profile := filepath.Join(root, "codex-bin"), filepath.Join(root, "sandbox.sb")
	if req.Binary != "/usr/bin/sandbox-exec" || !slices.Equal(req.Args[:3], []string{"-f", profile, bin}) || string(req.Input) != lunaFixturePrompt {
		t.Fatal("unexpected guarded invocation")
	}
	for _, required := range []string{"--ephemeral", "--ignore-user-config", `cli_auth_credentials_store="file"`, "include_environment_context=false", "features.shell_tool=false", `web_search="disabled"`} {
		if !slices.Contains(req.Args, required) {
			t.Fatalf("guard setting missing: %s", required)
		}
	}
	if !slices.Equal(req.Env, []string{
		"HOME=" + filepath.Join(root, "home"), "CODEX_HOME=" + filepath.Join(root, "codex"),
		"CODEX_SQLITE_HOME=" + filepath.Join(root, "sqlite"), "TMPDIR=" + filepath.Join(root, "tmp"),
		"PATH=/usr/bin:/bin", "KAE_LUNA_WIRE_PROMPT=" + lunaFixturePrompt, "CODEX_CA_CERTIFICATE=/etc/ssl/cert.pem",
	}) {
		t.Fatal("launch environment differs from the permitted environment")
	}
	authLink := filepath.Join(root, "codex", "auth.json")
	if target, err := os.Readlink(authLink); err != nil || target != lunaAuthDescriptor || len(req.ExtraFiles) != 1 {
		t.Fatal("native login is not the explicit read-only link")
	}
	for name, want := range map[string]string{
		"codex-bin": "fixture executable bytes", "models.json": `{"models":[]}`,
		"instructions.txt": "Return a short label from the listed operation records.",
	} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Fatalf("unexpected private staged %s: %v", name, err)
		}
	}
	policy, err := os.ReadFile(profile)
	if err != nil || !strings.Contains(string(policy), `(allow process-exec (literal "`+bin+`"))`) ||
		!strings.Contains(string(policy), `(deny file-write* (literal "`+authLink+`"))`) {
		t.Fatalf("private sandbox policy missing required protections: %v", err)
	}
}
