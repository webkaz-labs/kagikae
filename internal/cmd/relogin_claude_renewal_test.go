package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestManagedClaudeRenewalEntryPoint(t *testing.T) {
	const (
		name        = "main"
		generation  = "store-11111111111111111111111111111111"
		alternative = "store-22222222222222222222222222222222"
		identity    = `{"emailAddress":"you@example.com","accountUuid":"user","organizationUuid":"org"}`
		refresh     = "fixture-refresh-original"
		next        = "fixture-refresh-replacement"
		scopes      = "user:profile user:inference user:sessions:claude_code"
	)
	for _, tc := range []struct {
		name        string
		want        int
		steps       []string
		status      string
		watch       string
		reason      string
		preview     bool
		localStores bool
		version     string // claude --version; empty is 2.1.339
		// upstreamLock stages Claude Code's renewal lock before the attempt;
		// siblingRenews makes that client store its renewal during the wait.
		upstreamLock, siblingRenews bool
		// managedReadFails fails every read of the selected item, as a dialog or
		// timeout of /usr/bin/security would. itemOrganization sets the
		// organization the selected item stores, and replacementOrganization
		// the one it stores after the client ran. withoutNamespaceEvidence
		// leaves the namespace check unset, as normal builds do.
		managedReadFails, withoutNamespaceEvidence bool
		itemOrganization, replacementOrganization  string
	}{
		{name: "replaces selected item", want: constants.ExitOK, steps: []string{"version", "wake"}, status: "refreshed"},
		{name: "later release", want: constants.ExitOK, steps: []string{"version", "wake"}, status: "refreshed", version: "2.2.0 (Claude Code)"},
		{name: "data alias changes after selection", want: constants.ExitUnsafeRefused, steps: []string{"version"}},
		{name: "canonical legacy grant under alias", want: constants.ExitUnsafeRefused, preview: true},
		{name: "configured legacy grant under alias", want: constants.ExitUnsafeRefused, preview: true},
		{name: "pre-split pin grant", want: constants.ExitUnsafeRefused, preview: true},
		{name: "recorded pin alias grant", want: constants.ExitUnsafeRefused, preview: true},
		{name: "recorded global alias grant", want: constants.ExitUnsafeRefused, preview: true},
		{name: "incomplete pin attribution", want: constants.ExitUnsafeRefused, preview: true},
		{name: "incomplete global attribution", want: constants.ExitUnsafeRefused, preview: true},
		// A binding that opted into the managed login shares the renewed
		// generation; one naming another generation is compared like a store.
		{name: "managed pin shares the selected login", want: constants.ExitOK, status: "renewal_due", preview: true},
		{name: "managed global shares the selected login", want: constants.ExitOK, status: "renewal_due", preview: true},
		{name: "managed pin earlier generation grant", want: constants.ExitUnsafeRefused, preview: true},
		{name: "managed pin names another account", want: constants.ExitUnsafeRefused, preview: true},
		{name: "unverified lock-free writers", want: constants.ExitUnsafeRefused, reason: constants.ReloginReasonUnavailable, preview: true},
		{name: "lock-free writer may run", want: constants.ExitUnsafeRefused, reason: constants.ReloginReasonUnavailable},
		{name: "preview", want: constants.ExitOK, status: "renewal_due", preview: true},
		{name: "preview beside an upstream renewal", want: constants.ExitOK, status: "renewal_due", preview: true, upstreamLock: true},
		{name: "unsupported platform", want: constants.ExitUnsupported},
		{name: "no selected login", want: constants.ExitUnsafeRefused, preview: true, reason: constants.ReloginReasonManagedLoginRequired},
		{name: "unregistered without selected login", want: constants.ExitUnsafeRefused, preview: true, reason: constants.ReloginReasonUnavailable},
		{name: "malformed selector", want: constants.ExitUnsafeRefused, preview: true, reason: constants.ReloginReasonUnavailable},
		{name: "incomplete provider evidence", want: constants.ExitUnsafeRefused, localStores: true, reason: constants.ReloginReasonManagedNamespaceUnverified},
		{name: "namespace without replacement identity evidence", want: constants.ExitUnsafeRefused, reason: constants.ReloginReasonManagedNamespaceUnverified},
		{name: "preview with incomplete provider evidence", want: constants.ExitUnsafeRefused, localStores: true, preview: true, reason: constants.ReloginReasonManagedNamespaceUnverified},
		{name: "Keychain read denied", want: constants.ExitUnsafeRefused, localStores: true, reason: constants.ReloginReasonManagedKeychainUnverified},
		// Owner verdicts are covered by TestNativeConfigCredentialOwner; these
		// rows check where renewal applies them and how a failed read ends.
		{name: "item names another organization", want: constants.ExitUnsafeRefused, preview: true, reason: constants.ReloginReasonUnavailable, itemOrganization: "other", withoutNamespaceEvidence: true},
		{name: "replacement names another organization", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed, replacementOrganization: "other"},
		{name: "scheduled read of the selected item fails", watch: constants.ReloginWatchUnavailable, managedReadFails: true},
		{name: "login home mismatch", want: constants.ExitUnsafeRefused, localStores: true, reason: constants.ReloginReasonManagedKeychainUnverified},
		{name: "custom credential routing", want: constants.ExitUnsafeRefused, localStores: true, reason: constants.ReloginReasonUnavailable},
		{name: "scoped readers and legacy Keychain identity", want: constants.ExitOK, status: "renewal_due", localStores: true, preview: true},
		{name: "scoped readers and file snapshot", want: constants.ExitOK, status: "renewal_due", localStores: true, preview: true},
		{name: "legacy opt-in cannot confirm", want: constants.ExitUsage},
		{name: "capture FIFO in preview", want: constants.ExitUnsafeRefused, preview: true},
		{name: "capture FIFO during recheck", want: constants.ExitUnsafeRefused, steps: []string{"version"}},
		{name: "settings link to FIFO", want: constants.ExitUnsafeRefused, preview: true},
		{name: "safe shared settings link", want: constants.ExitOK, preview: true, status: "renewal_due"},
		{name: "open launch lease", want: constants.ExitOK, steps: []string{"version", "wake"}, status: "refreshed"},
		{name: "open launch lease in preview", want: constants.ExitOK, preview: true, status: "renewal_due"},
		{name: "open launch in a different runtime", want: constants.ExitOK, preview: true, status: "renewal_due"},
		{name: "preparing launch", want: constants.ExitLockBusy},
		{name: "browser renewal holds the store", want: constants.ExitLockBusy},
		{name: "shared global grant", want: constants.ExitUnsafeRefused},
		{name: "shared snapshot grant", want: constants.ExitUnsafeRefused},
		{name: "file snapshot", want: constants.ExitOK, steps: []string{"version", "wake"}, status: "refreshed"},
		{name: "unreadable other item", want: constants.ExitUnsafeRefused},
		{name: "fallback file", want: constants.ExitUnsafeRefused},
		{name: "not due", want: constants.ExitOK, status: "not_due"},
		{name: "unverified version", want: constants.ExitUnsafeRefused, steps: []string{"version"}, version: "2.1.338 (Claude Code)"},
		{name: "selection changes before the client starts", want: constants.ExitUnsafeRefused, steps: []string{"version"}},
		{name: "client leaves the item unchanged", want: constants.ExitLockBusy, steps: []string{"version", "wake"}},
		{name: "client still running when kae stops waiting", want: constants.ExitLockBusy, steps: []string{"version", "wake"}},
		{name: "client guard never starts", want: constants.ExitUnsafeRefused, steps: []string{"version"}, reason: constants.ReloginReasonUnavailable},
		{name: "provider rejects the grant", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, status: "relogin_needed"},
		{name: "status names another directory", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "wrong workspace after renewal", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}},
		{name: "wrong replacement with original workspace cache", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}},
		{name: "fallback after renewal", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}},
		{name: "data alias changes during replacement verification", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "fallback appears during final Keychain read", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "fallback appears during replacement verification", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "item changes during replacement verification", want: constants.ExitAuthMissing, steps: []string{"version", "wake"}, reason: constants.ReloginReasonManagedRefreshUnconfirmed},
		{name: "Codex consent alone", watch: constants.ReloginWatchUnavailable},
		{name: "revoked at dispatch", watch: constants.ReloginWatchUnavailable},
		{name: "scheduled alias changes after cursor selection", watch: constants.ReloginWatchUnavailable},
		{name: "scheduled configured legacy grant under alias", watch: constants.ReloginWatchUnavailable},
		{name: "partial reader", watch: constants.ReloginWatchUnavailable},
		{name: "revoked before the client starts", watch: constants.ReloginWatchUnavailable, steps: []string{"version"}},
		{name: "just before watch window", watch: constants.ReloginWatchNotDue},
		{name: "sibling renewal under the upstream lock", watch: constants.ReloginWatchNotDue, upstreamLock: true, siblingRenews: true},
		{name: "upstream lock held past the wait", watch: constants.ReloginWatchRetryLater, upstreamLock: true},
		{name: "upstream renewal starts before the client", watch: constants.ReloginWatchRetryLater, steps: []string{"version"}},
		{name: "scheduled refresh with stale capture", watch: constants.ReloginWatchRefreshed, steps: []string{"version", "wake"}},
		{name: "scheduled rejection", watch: constants.ReloginWatchReloginNeeded, steps: []string{"version", "wake"}},
		{name: "scheduled interruption and fairness", watch: constants.ReloginWatchRetryLater, steps: []string{"version", "wake"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The renewal's private work directory is observed under TMPDIR.
			renewalTemp := t.TempDir()
			t.Setenv("TMPDIR", renewalTemp)
			env := map[string]string{"USER": "main"}
			app := testApp(t, env)
			app.Env.GOOS = "darwin"
			app.Env.Username = "main"
			if tc.name == "custom credential routing" {
				env[claude.EnvSecureStorageDir] = ""
			}
			legacyConsent := tc.watch == "" || tc.name == "Codex consent alone"
			app.Config.AutomaticLoginMaintenance = &legacyConsent
			deadline := app.Now().Add(time.Minute)
			if tc.watch != "" {
				deadline = app.Now().Add(claudeRenewalLead)
			}
			if tc.name == "just before watch window" {
				deadline = deadline.Add(time.Millisecond)
			}
			savedDeadline := app.Now().Add(-time.Hour)
			consented := true
			root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
			home := filepath.Join(root, generation)
			mustClaudeRenewalMkdir(t, home)
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			home = filepath.Join(root, generation)
			selector := filepath.Join(root, claudeNativeSelectorName)
			write := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "malformed selector":
				write(selector, "invalid selector")
			case "no selected login", "unregistered without selected login":
				// A directory created by shared-config alone is not enrollment.
			default:
				write(selector, generation+"\n")
			}
			configPath := filepath.Join(home, ".claude.json")
			write(configPath, `{"oauthAccount":`+identity+`}`)
			binary := filepath.Join(app.Env.Home, "claude")
			if err := os.WriteFile(binary, nil, 0o700); err != nil {
				t.Fatal(err)
			}
			app.Env.LookPath = func(string) (string, error) { return binary, nil }
			credential := credentialArtifactName(constants.ToolClaude)
			ref := account.SecretRef(constants.ToolClaude, name, credential)
			captureKind := constants.KindKeychain
			if tc.name == "file snapshot" || tc.name == "scoped readers and file snapshot" {
				captureKind = constants.KindJSONPointer
			}
			digest := claude.OAuthIdentityDigest([]byte(identity))
			artifacts := map[string]account.Artifact{credential: {Kind: captureKind, Present: true, SecretRef: ref}}
			identityRef := account.SecretRef(constants.ToolClaude, name, claude.OAuthIdentityArtifact)
			if tc.name == "scoped readers and legacy Keychain identity" {
				digest = ""
				artifacts[claude.OAuthIdentityArtifact] = account.Artifact{Kind: constants.KindJSONPointer, Present: true, SecretRef: identityRef}
			}
			err = account.Save(app.Paths.AccountDir(constants.ToolClaude, name), account.Account{
				Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now(),
				ClaudeIdentityDigest: digest,
				Artifacts:            artifacts,
			})
			if err != nil {
				t.Fatal(err)
			}
			metadataPath := filepath.Join(app.Paths.AccountDir(constants.ToolClaude, name), "account.toml")
			replaceMetadataWithFIFO := func() {
				t.Helper()
				if err := os.Remove(metadataPath); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(metadataPath, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "unregistered without selected login" {
				if err := os.Remove(metadataPath); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "capture FIFO in preview" {
				replaceMetadataWithFIFO()
			}
			if tc.name == "settings link to FIFO" || tc.name == "safe shared settings link" {
				global := filepath.Join(app.Env.Home, ".claude")
				mustClaudeRenewalMkdir(t, global)
				source := filepath.Join(global, "settings.json")
				if tc.name == "settings link to FIFO" {
					if err := unix.Mkfifo(source, 0o600); err != nil {
						t.Fatal(err)
					}
				} else {
					write(source, "{}")
				}
				if err := os.Symlink(source, filepath.Join(home, "settings.json")); err != nil {
					t.Fatal(err)
				}
			}
			payload := func(access, token string, expiry time.Time) []byte {
				return fmt.Appendf(nil, `{"claudeAiOauth":{"accessToken":%q,"refreshToken":%q,"expiresAt":%d,"scopes":["user:profile","user:inference","user:sessions:claude_code"],"accountUuid":"user","organizationUuid":"org"}}`,
					access, token, expiry.UnixMilli())
			}
			if tc.name == "not due" {
				deadline = app.Now().Add(time.Hour)
			}
			selected := payload("fixture-original-access", refresh, deadline)
			// A rejection records the sign-in deadline read before the attempt.
			loginEnds := app.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Millisecond)
			if tc.name == "provider rejects the grant" || tc.name == "scheduled rejection" {
				selected = fmt.Appendf(nil, `{"claudeAiOauth":{"accessToken":"fixture-original-access","refreshToken":%q,"expiresAt":%d,"refreshTokenExpiresAt":%d,"scopes":["user:profile","user:inference","user:sessions:claude_code"],"accountUuid":"user","organizationUuid":"org"}}`,
					refresh, deadline.UnixMilli(), loginEnds.UnixMilli())
			}
			service := fmt.Sprintf("Claude Code-credentials-%x", sha256.Sum256([]byte(home)))[:len("Claude Code-credentials-")+8]
			swapAfterCursor := tc.name == "scheduled alias changes after cursor selection"
			configuredLegacyGrant := tc.name == "configured legacy grant under alias" ||
				tc.name == "scheduled configured legacy grant under alias"
			var alias, otherData string
			canonicalData, err := filepath.EvalSymlinks(app.Paths.DataDir)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.name, "data alias changes") || swapAfterCursor || strings.HasSuffix(tc.name, "legacy grant under alias") {
				alias = filepath.Join(t.TempDir(), "data")
				otherData = t.TempDir()
				if err := os.Symlink(canonicalData, alias); err != nil {
					t.Fatal(err)
				}
				app.Paths.DataDir = alias
			}
			legacyService := claude.NativeConfigKeychainNamespace(app.Paths.CredStoreDir(constants.ToolClaude, name))
			canonical := app.Paths
			canonical.DataDir = canonicalData
			replacement := canonical
			replacement.DataDir = otherData
			if swapAfterCursor {
				replacement.DataDir, err = filepath.EvalSymlinks(otherData)
				if err != nil {
					t.Fatal(err)
				}
				replacementHome := filepath.Join(claudeNativeStoreRoot(replacement.ClaudeSharedRunDir(name)), generation)
				mustClaudeRenewalMkdir(t, replacementHome)
				write(filepath.Join(filepath.Dir(replacementHome), claudeNativeSelectorName), generation+"\n")
				write(filepath.Join(replacementHome, ".claude.json"), `{"oauthAccount":`+identity+`}`)
				capture, found, err := account.Load(canonical.AccountDir(constants.ToolClaude, name))
				if err != nil || !found {
					t.Fatalf("load original capture: found %v, err %v", found, err)
				}
				if err := account.Save(replacement.AccountDir(constants.ToolClaude, name), capture); err != nil {
					t.Fatal(err)
				}
			}
			canonicalService := claude.NativeConfigKeychainNamespace(canonical.CredStoreDir(constants.ToolClaude, name))
			var bindingService string
			switch tc.name {
			case "pre-split pin grant", "recorded pin alias grant", "incomplete pin attribution":
				project := t.TempDir()
				pin := paths.PinID(project)
				if err := app.recordPinnedDir(pin, project); err != nil {
					t.Fatal(err)
				}
				recorded := *app
				recorded.Paths.DataDir = filepath.Join(t.TempDir(), "recorded")
				if err := os.Symlink(canonicalData, recorded.Paths.DataDir); err != nil {
					t.Fatal(err)
				}
				dir := recorded.Paths.SharedDir(pin, constants.ToolClaude)
				cred := ""
				if tc.name == "recorded pin alias grant" {
					cred = recorded.Paths.CredStoreDir(constants.ToolClaude, name)
				}
				bindingService = claude.NativeConfigKeychainNamespace(dir)
				if cred != "" {
					bindingService = claude.NativeConfigKeychainNamespace(cred)
				}
				fragment := filepath.Join(project, fragmentRelPath)
				mustClaudeRenewalMkdir(t, filepath.Dir(fragment))
				entry := isolationEntry{Tool: constants.ToolClaude, Account: name, EnvVar: "CLAUDE_CONFIG_DIR", Dir: dir}
				if cred != "" {
					entry.CredEnvVar, entry.CredDir = claude.EnvSecureStorageDir, cred
				}
				content := renderDirFragment("", "shared", []isolationEntry{entry}, nil, nil)
				if tc.name == "incomplete pin attribution" {
					content = "[env]\nCLAUDE_CONFIG_DIR = 42\n"
				}
				write(fragment, content)
			case "managed pin shares the selected login", "managed pin earlier generation grant", "managed pin names another account":
				project := t.TempDir()
				pin := paths.PinID(project)
				if err := app.recordPinnedDir(pin, project); err != nil {
					t.Fatal(err)
				}
				cred := home
				switch tc.name {
				case "managed pin earlier generation grant":
					cred = filepath.Join(root, alternative)
					mustClaudeRenewalMkdir(t, cred)
					bindingService = claude.NativeConfigKeychainNamespace(cred)
				case "managed pin names another account":
					cred = filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("side")), alternative)
				}
				entry := isolationEntry{
					Tool: constants.ToolClaude, Account: name, EnvVar: "CLAUDE_CONFIG_DIR", Dir: app.Paths.SharedDir(pin, constants.ToolClaude),
					CredEnvVar: claude.EnvSecureStorageDir, CredDir: cred,
				}
				fragment := filepath.Join(project, fragmentRelPath)
				mustClaudeRenewalMkdir(t, filepath.Dir(fragment))
				write(fragment, renderDirFragment("", "shared", []isolationEntry{entry}, nil, nil))
			case "managed global shares the selected login":
				st := state.New()
				st.Synced = map[string]string{constants.ToolClaude: name}
				st.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{
					constants.ClaudeManagedBindingGlobal: {Account: name, LoginDir: home},
				}
				if err := state.Save(app.Paths.StateFile(), st); err != nil {
					t.Fatal(err)
				}
				if err := app.regenGlobalFragment(st); err != nil {
					t.Fatal(err)
				}
			case "recorded global alias grant", "incomplete global attribution":
				recorded := *app
				recorded.Paths.DataDir = filepath.Join(t.TempDir(), "recorded")
				if err := os.Symlink(canonicalData, recorded.Paths.DataDir); err != nil {
					t.Fatal(err)
				}
				synced := map[string]string{constants.ToolClaude: name}
				st := state.New()
				st.Synced = synced
				if err := state.Save(app.Paths.StateFile(), st); err != nil {
					t.Fatal(err)
				}
				if tc.name == "recorded global alias grant" {
					if err := recorded.regenGlobalFragment(st); err != nil {
						t.Fatal(err)
					}
					bindingService = claude.NativeConfigKeychainNamespace(recorded.Paths.CredStoreDir(constants.ToolClaude, name))
				}
			}
			var canonicalRead, configuredRead, bindingRead bool
			var steps []string
			var lastReplacementCheck bool
			var readItem func(context.Context, string, string) ([]byte, bool, error)
			app.claudeRenewal = &claudeRenewalStores{
				// The selected item goes only through the owner-check reader
				// and comparison items only through the in-process reader.
				managedLogin: func(ctx context.Context, item, keyAccount string) ([]byte, bool, error) {
					if item != service {
						t.Fatalf("owner-check reader asked for comparison service %q", item)
					}
					if tc.managedReadFails {
						return nil, false, errors.New("fixture timeout")
					}
					raw, found, err := readItem(ctx, item, keyAccount)
					organization := tc.itemOrganization
					if slices.Contains(steps, "wake") && tc.replacementOrganization != "" {
						organization = tc.replacementOrganization
					}
					if organization != "" {
						raw = bytes.ReplaceAll(raw, []byte(`"organizationUuid":"org"`), []byte(`"organizationUuid":"`+organization+`"`))
					}
					return raw, found, err
				},
				keychain: func(ctx context.Context, item, keyAccount string) ([]byte, bool, error) {
					if item == service {
						t.Fatal("in-process reader asked for the selected item")
					}
					return readItem(ctx, item, keyAccount)
				},
				writersStopped: func(_ context.Context, dir string) error {
					if dir != canonicalData {
						t.Fatal("writer check used an unverified data root")
					}
					if tc.name == "lock-free writer may run" {
						return errors.New("fixture older writer")
					}
					return nil
				},
			}
			readItem = func(_ context.Context, item, keyAccount string) ([]byte, bool, error) {
				if swapAfterCursor || tc.name == "Codex consent alone" || tc.name == "revoked at dispatch" || tc.name == "partial reader" {
					t.Fatal("read Claude's managed item without authorization and both readers")
				}
				if keyAccount != "main" {
					t.Fatalf("wrong Keychain account %q", keyAccount)
				}
				if item == service {
					if lastReplacementCheck && tc.name == "fallback appears during final Keychain read" {
						write(filepath.Join(home, ".credentials.json"), "{}")
					}
					return bytes.Clone(selected), true, nil
				}
				if item != claude.KeychainService && item != legacyService && item != canonicalService && item != bindingService {
					t.Fatalf("unexpected Keychain service %q", item)
				}
				canonicalRead = canonicalRead || item == canonicalService
				configuredRead = configuredRead || item == legacyService
				bindingRead = bindingRead || item == bindingService
				if item == bindingService || item == canonicalService && tc.name == "canonical legacy grant under alias" ||
					item == legacyService && configuredLegacyGrant {
					return payload("fixture-other-access", refresh, deadline), true, nil
				}
				if item == legacyService && tc.name == "canonical legacy grant under alias" {
					return payload("fixture-other-access", "fixture-other-refresh", deadline), true, nil
				}
				if item == claude.KeychainService {
					switch tc.name {
					case "unreadable other item":
						return nil, false, errors.New("fixture ACL refusal")
					case "shared global grant":
						return payload("fixture-global-access", refresh, deadline), true, nil
					}
				}
				return nil, false, nil
			}
			app.claudeRenewal.snapshot = func(_ context.Context, dir, key string, _ *guardedSourceRoot) ([]byte, bool, error) {
				if swapAfterCursor && dir == replacement.SecretsDir() {
					t.Fatal("snapshot read reached the replacement data root")
				}
				if dir != filepath.Join(canonicalData, "secrets") {
					t.Fatal("snapshot read used an unpinned data directory")
				}
				if tc.name == "Codex consent alone" || tc.name == "revoked at dispatch" {
					t.Fatal("read Claude's saved login without authorization")
				}
				if key == identityRef && digest == "" {
					return []byte(identity), true, nil
				}
				if key != ref {
					t.Fatalf("unexpected snapshot lookup %q", key)
				}
				token := "fixture-snapshot-refresh"
				if tc.name == "shared snapshot grant" {
					token = refresh
				}
				raw := fmt.Sprintf(`{"accessToken":"fixture-snapshot-access","refreshToken":%q,"expiresAt":%d,"refreshTokenExpiresAt":%d}`,
					token, savedDeadline.Add(-time.Hour).UnixMilli(), savedDeadline.UnixMilli())
				if captureKind == constants.KindKeychain {
					raw = `{"claudeAiOauth":` + raw + `}`
				}
				return []byte(raw), true, nil
			}
			app.claudeRenewal.namespaceVerified = func(_ context.Context, exe, configDir, item, keyAccount string) bool {
				return exe == binary && configDir == home && item == service && keyAccount == "main"
			}
			app.claudeRenewal.replacementIdentityVerified = func(_ context.Context, raw []byte, workspace string) bool {
				if slices.Contains(steps, "wake") {
					lastReplacementCheck = true
					switch tc.name {
					case "data alias changes during replacement verification":
						if err := os.Remove(alias); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(otherData, alias); err != nil {
							t.Fatal(err)
						}
					case "fallback appears during replacement verification":
						write(filepath.Join(home, ".credentials.json"), "{}")
					case "item changes during replacement verification":
						selected = payload("fixture-other-access", "fixture-other-refresh", app.Now().Add(2*time.Hour))
					}
				}
				return workspace == claude.OAuthIdentityDigest([]byte(identity)) &&
					bytes.Contains(raw, []byte(`"accessToken":"fixture-replacement-access"`))
			}
			// A client renewing the store itself holds Claude Code's lock in the
			// config directory. Kae waits without touching it and reads the grant
			// afterwards; in the sibling case the second poll sees the renewal end.
			upstreamLock := filepath.Join(home, claude.UpstreamRefreshLock)
			if tc.upstreamLock {
				mustClaudeRenewalMkdir(t, upstreamLock)
				polls := 0
				app.sleepForTest = func(time.Duration) {
					if tc.preview {
						t.Fatal("a preview waited for the upstream renewal")
					}
					if polls++; polls == 2 && tc.siblingRenews {
						selected = payload("fixture-sibling-access", "fixture-sibling-refresh", app.Now().Add(time.Hour))
						if err := os.Remove(upstreamLock); err != nil {
							t.Fatal(err)
						}
					}
				}
				if tc.name == "upstream lock held past the wait" {
					t.Cleanup(func() {
						if info, err := os.Lstat(upstreamLock); err != nil || !info.IsDir() {
							t.Error("kae removed or replaced the upstream lock")
						}
					})
				}
			}
			if tc.name == "unverified lock-free writers" {
				app.claudeRenewal.writersStopped = nil
			}
			var reads []string
			if tc.localStores {
				fixture := app.claudeRenewal
				app.Config.Security.SecretBackend = secret.BackendKeychain
				if tc.name == "scoped readers and file snapshot" {
					app.Config.Security.SecretBackend = secret.BackendFile
					backend, err := secret.Resolve(secret.BackendFile, "darwin", secret.Stores{Dir: app.Paths.SecretsDir(), LookPath: app.Env.LookPath})
					if err != nil {
						t.Fatal(err)
					}
					raw, _, _ := fixture.snapshot(t.Context(), filepath.Join(canonicalData, "secrets"), ref, nil)
					if err := backend.Set(t.Context(), ref, raw); err != nil {
						t.Fatal(err)
					}
				}
				app.claudeRenewal = app.localClaudeRenewalStores(func() int { return 501 }, func(uid string) (*user.User, error) {
					if uid != "501" {
						t.Fatal("login route was not tied to the effective user")
					}
					loginHome := app.Env.Home
					if tc.name == "login home mismatch" {
						loginHome = filepath.Join(loginHome, "different")
					}
					return &user.User{Uid: uid, Username: "main", HomeDir: loginHome}, nil
				}, func(path, item, account string) ([]byte, bool, error) {
					if path != filepath.Join(app.Env.Home, "Library", "Keychains", "login.keychain-db") {
						t.Fatal("silent reader received the wrong login Keychain path")
					}
					reads = append(reads, item)
					if tc.name == "Keychain read denied" {
						return nil, false, errors.New(refresh)
					}
					if item == secret.Service {
						raw, found, err := fixture.snapshot(t.Context(), filepath.Join(canonicalData, "secrets"), account, nil)
						return []byte(base64.StdEncoding.EncodeToString(raw)), found, err
					}
					raw, found, err := fixture.keychain(t.Context(), item, account)
					if err == nil && !found {
						return payload("fixture-comparison-access", "fixture-comparison-refresh", deadline), true, nil
					}
					return raw, found, err
				}, func(ctx context.Context, path, item, account string) ([]byte, bool, error) {
					if path != filepath.Join(app.Env.Home, "Library", "Keychains", "login.keychain-db") {
						t.Fatal("owner-check reader received the wrong login Keychain path")
					}
					reads = append(reads, item)
					if tc.name == "Keychain read denied" {
						return nil, false, errors.New(refresh)
					}
					return fixture.managedLogin(ctx, item, account)
				})
				if tc.status != "" {
					app.claudeRenewal.namespaceVerified = fixture.namespaceVerified
					app.claudeRenewal.replacementIdentityVerified = fixture.replacementIdentityVerified
					app.claudeRenewal.writersStopped = fixture.writersStopped
				}
			}
			if tc.name == "unsupported platform" {
				app.Env.GOOS = "linux"
			}
			if tc.name == "partial reader" {
				app.claudeRenewal.snapshot = nil
			}
			if tc.withoutNamespaceEvidence {
				app.claudeRenewal.namespaceVerified = nil
			}
			if tc.name == "namespace without replacement identity evidence" {
				app.claudeRenewal.replacementIdentityVerified = nil
			}
			// Open sessions hold the account and native leases shared; a
			// preparing launch and a browser renewal hold them exclusively.
			switch tc.name {
			case "open launch lease", "open launch lease in preview":
				lease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { lease.Release() })
			case "preparing launch":
				lease, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { lease.Release() })
			case "open launch in a different runtime", "browser renewal holds the store":
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				lease, err := other.acquireClaudeNativeLease(t.Context(), name, tc.name == "open launch in a different runtime", false)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(lease.Close)
			}
			fallback := filepath.Join(home, ".credentials.json")
			if tc.name == "fallback file" {
				write(fallback, "{}")
			}
			selectedBefore := bytes.Clone(selected)
			// The attempt's time ending is what stops kae waiting for a client.
			attempt, endAttempt := context.WithCancel(t.Context())
			defer endAttempt()
			var retainedLease *os.File
			saved, leased := runner.RunOwnedStdioGroup, runner.RunLeasedStdioToCompletion
			t.Cleanup(func() {
				runner.RunOwnedStdioGroup, runner.RunLeasedStdioToCompletion = saved, leased
			})
			wake := []string{"auth", "status", "--json"}
			fakeClaude := func(ctx context.Context, exe, work string, env, args []string,
				read func(io.WriteCloser, io.Reader) error,
			) error {
				if exe != binary || work == home || !filepath.IsAbs(work) || !slices.Contains(env, "CLAUDE_CONFIG_DIR="+home) ||
					!slices.Contains(env, "HOME="+app.Env.Home) || !slices.Contains(env, "PATH=/usr/bin:/bin") {
					t.Fatal("unexpected Claude subprocess route")
				}
				// Kae holds the account lease shared, so open sessions continue,
				// but a preparing launch still waits.
				if lease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name)); err != nil {
					t.Fatalf("Claude subprocess blocked an open session: %v", err)
				} else {
					lease.Release()
				}
				if lease, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName(name)); err == nil {
					lease.Release()
					t.Fatal("Claude subprocess ran without the account lease")
				}
				for _, value := range env {
					if strings.HasPrefix(value, claude.EnvOAuthRefreshToken+"=") || strings.HasPrefix(value, claude.EnvOAuthScopes+"=") ||
						strings.Contains(value, refresh) {
						t.Fatal("a Claude subprocess received the grant")
					}
				}
				var output io.Reader
				switch {
				case slices.Equal(args, []string{"--version"}):
					steps = append(steps, "version")
					if tc.name == "data alias changes after selection" {
						if err := os.Remove(alias); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(otherData, alias); err != nil {
							t.Fatal(err)
						}
					}
					if tc.name == "capture FIFO during recheck" {
						replaceMetadataWithFIFO()
					}
					version := "2.1.339 (Claude Code)"
					if tc.version != "" {
						version = tc.version
					}
					if tc.name == "revoked before the client starts" {
						consented = false
					}
					if tc.name == "upstream renewal starts before the client" {
						mustClaudeRenewalMkdir(t, upstreamLock)
					}
					if tc.name == "selection changes before the client starts" {
						mustClaudeRenewalMkdir(t, filepath.Join(root, alternative))
						write(selector, alternative+"\n")
					}
					output = strings.NewReader(version)
				case slices.Equal(args, wake):
					steps = append(steps, "wake")
					reported := home
					if tc.name == "status names another directory" {
						reported = filepath.Join(root, alternative)
					}
					// Claude Code prints its status before it renews and saves.
					status := fmt.Sprintf(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"pro","configDirectory":%q,"loginExpiresAt":null}`, reported)
					switch tc.name {
					case "scheduled interruption and fairness":
						conflictingClaudeWatch(t, app)
						output = io.MultiReader(strings.NewReader(status), iotest.ErrReader(context.DeadlineExceeded))
					case "client still running when kae stops waiting":
						output = io.MultiReader(strings.NewReader(status), attemptEnds{ctx: ctx, end: endAttempt})
					case "client leaves the item unchanged":
					case "provider rejects the grant", "scheduled rejection":
						selected = []byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"scopes":["user:profile","user:inference","user:sessions:claude_code"]}}`)
					case "wrong replacement with original workspace cache":
						selected = payload("fixture-other-access", next, app.Now().Add(time.Hour))
					default:
						selected = payload("fixture-replacement-access", next, app.Now().Add(time.Hour))
					}
					if tc.name == "wrong workspace after renewal" {
						write(configPath, strings.ReplaceAll(`{"oauthAccount":`+identity+`}`, `"org"`, `"other"`))
					}
					if tc.name == "fallback after renewal" {
						write(fallback, "{}")
					}
					if output == nil {
						output = strings.NewReader(status + "\n" + refresh) // Later output must not enter reports.
					}
				default:
					t.Fatal("unexpected Claude subprocess arguments")
				}
				in, err := os.Open(os.DevNull)
				if err != nil {
					t.Fatal(err)
				}
				defer in.Close()
				return read(in, output)
			}
			runner.RunOwnedStdioGroup = func(ctx context.Context, exe, work string, env, args []string,
				read func(io.WriteCloser, io.Reader) error,
			) error {
				if slices.Equal(args, wake) {
					t.Fatal("status that can renew ran without a completion guard")
				}
				return fakeClaude(ctx, exe, work, env, args, read)
			}
			runner.RunLeasedStdioToCompletion = func(ctx context.Context, exe, work string, env, args []string, leases []*lock.Lock,
				limit time.Duration, read func(io.WriteCloser, io.Reader) error,
			) error {
				var names []string
				for _, lease := range leases {
					names = append(names, filepath.Base(lease.GuardFile().Name()))
				}
				slices.Sort(names)
				want := []string{"claude-native-" + name + ".lock", claudeSharedRunLockName(name) + ".lock", isolationLifecycleLockName(constants.ToolClaude) + ".lock"}
				slices.Sort(want)
				if !slices.Equal(args, wake) || !slices.Equal(names, want) {
					t.Fatalf("the client's guard holds %v, want only the shared leases %v", names, want)
				}
				if limit != time.Minute {
					t.Fatalf("the client may be stopped after %s, before Claude Code abandons its renewal lock", limit)
				}
				if tc.name == "client guard never starts" {
					return runner.ErrLeasedStdioNotStarted
				}
				if tc.name == "client still running when kae stops waiting" {
					for _, lease := range leases {
						file := lease.GuardFile()
						if file.Name() != "claude-native-"+name+".lock" {
							continue
						}
						fd, err := unix.Dup(int(file.Fd()))
						if err != nil {
							t.Fatal(err)
						}
						unix.CloseOnExec(fd)
						retainedLease = os.NewFile(uintptr(fd), file.Name())
						t.Cleanup(func() { _ = retainedLease.Close() })
					}
				}
				err := fakeClaude(ctx, exe, work, env, args, read)
				if tc.name == "client still running when kae stops waiting" || tc.name == "scheduled interruption and fairness" {
					return runner.ErrOwnedGroupStillRunning
				}
				return err
			}
			// Only state.json keeps the identity digest of a rejected grant.
			identityDigest := claude.OAuthIdentityDigest([]byte(identity))
			// The rejection is bound to the selected login's item revision.
			previousProbe := probeClaudeLoginRevision
			t.Cleanup(func() { probeClaudeLoginRevision = previousProbe })
			rejectedRevision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: app.Now().Add(-time.Minute).Truncate(time.Second)}
			probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
				return rejectedRevision, nil
			}
			checkRejectionRecord := func(want *claudeRenewalRejection) {
				t.Helper()
				st, err := app.loadState()
				if err != nil {
					t.Fatal(err)
				}
				got, found := st.ClaudeRenewalRejections[name]
				if found != (want != nil) || want != nil && (got.IdentityDigest != identityDigest || !got.At.Equal(app.Now().UTC()) ||
					!got.AccessExpiresAt.Equal(want.AccessExpiresAt) || !got.LoginEndsAt.Equal(want.LoginEndsAt) || got.Binding == "") {
					t.Fatalf("wrong rejection state %+v", st.ClaudeRenewalRejections)
				}
			}
			if tc.watch != "" {
				var swapped bool
				var checkConsent func(context.Context, string) bool
				if tc.name != "Codex consent alone" {
					checkConsent = func(_ context.Context, account string) bool {
						if swapAfterCursor && !swapped {
							raw, err := os.ReadFile(filepath.Join(canonicalData, claudeWatchCursor))
							if err != nil || string(raw) != account || account != name {
								t.Fatalf("alias changed before cursor publication: cursor %q, account %q, error %v", raw, account, err)
							}
							if err := os.Remove(alias); err != nil {
								t.Fatal(err)
							}
							if err := os.Symlink(replacement.DataDir, alias); err != nil {
								t.Fatal(err)
							}
							swapped = true
						}
						return account != name || consented && tc.name != "revoked at dispatch"
					}
				}
				ticks := make(chan time.Time, 2)
				mainIndex := 0
				if tc.name == "scheduled interruption and fairness" {
					for _, sibling := range []string{"alt", "side"} {
						if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, sibling), account.Account{Tool: constants.ToolClaude, Name: sibling}); err != nil {
							t.Fatal(err)
						}
					}
					if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, name), account.Account{Tool: constants.ToolCodex, Name: name}); err != nil {
						t.Fatal(err)
					}
					codexPending, err := app.acquirePreparedCodexLock(t.Context(), name)
					if err != nil {
						t.Fatal(err)
					}
					defer codexPending.Release()
					// A launch preparing alt's store holds its account lease.
					lease, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("alt"))
					if err != nil {
						t.Fatal(err)
					}
					defer lease.Release()
					ticks <- app.Now().Add(time.Minute)
					ticks <- app.Now().Add(2 * time.Minute)
					mainIndex = 1
				}
				close(ticks)
				watch := func() []reloginWatchReport {
					t.Helper()
					code, out := captureStdout(t, func() int {
						return runScheduledClaudeReloginWatch(t.Context(), app, ticks, func(context.Context) bool { return true }, checkConsent)
					})
					if code != constants.ExitOK || strings.Contains(out, refresh) || strings.Contains(out, next) || strings.Contains(out, app.Env.Home) ||
						strings.Contains(out, identityDigest) {
						t.Fatalf("unsafe or unsuccessful watch report, exit %d", code)
					}
					var reports []reloginWatchReport
					decoder := json.NewDecoder(strings.NewReader(out))
					for decoder.More() {
						var report reloginWatchReport
						if err := decoder.Decode(&report); err != nil {
							t.Fatal(err)
						}
						reports = append(reports, report)
					}
					return reports
				}
				reports := watch()
				if swapAfterCursor {
					if !swapped {
						t.Fatal("watch never reached alias swap")
					}
					for _, path := range []string{
						lock.Path(replacement.DataDir, claudeWatchCursor),
						lock.Path(replacement.DataDir, "claude-native-"+name),
						filepath.Join(replacement.DataDir, claudeWatchCursor),
					} {
						if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
							t.Errorf("unexpected replacement root state at %s: %v", filepath.Base(path), err)
						}
					}
				}
				if configuredLegacyGrant && !configuredRead {
					t.Fatal("scheduled renewal missed the configured spelling")
				}
				if len(reports) != mainIndex*2+1 || len(reports[mainIndex].Accounts) <= mainIndex ||
					!reports[mainIndex].CheckedAt.Equal(app.Now()) {
					t.Fatalf("wrong scheduled report count or clock: %+v", reports)
				}
				row := reports[mainIndex].Accounts[mainIndex]
				if row.Tool != constants.ToolClaude || row.Account != name || row.Scope != constants.ReloginScopeSharedRun || row.ManagedRenewalStatus != tc.watch {
					t.Fatalf("wrong scheduled outcome: %+v", row)
				}
				if tc.name == "scheduled refresh with stale capture" &&
					(row.Status != constants.ReloginWatchReloginNeeded || constants.CredentialState(row.SnapshotCredential) != constants.CredentialStale || !row.SnapshotReloginBy.Equal(savedDeadline)) {
					t.Fatalf("managed refresh masked the saved login expiry: %+v", row)
				}
				if tc.name == "scheduled interruption and fairness" {
					if len(reports) != 3 || reports[0].Accounts[0].ManagedRenewalStatus != constants.ReloginWatchRetryLater ||
						reports[0].Accounts[1].ManagedRenewalStatus != "" || reports[1].Accounts[2].ManagedRenewalStatus != "" ||
						reports[2].Accounts[0].ManagedRenewalStatus != constants.ReloginWatchRetryLater {
						t.Fatalf("Claude watch did not rotate one account per tick: %+v", reports)
					}
				}
				if tc.name == "Codex consent alone" || tc.name == "revoked at dispatch" {
					// The browser pass asks for the same account consent before
					// a renewal, and the production pass has none to give.
					for _, consent := range []func(context.Context, string) bool{nil, checkConsent} {
						if _, done := app.claudeBrowserPassRenewal(t.Context(), app.Paths, account.Account{Name: name},
							func(context.Context) bool { return true }, consent); done {
							t.Fatal("a browser pass renewed without account consent")
						}
					}
					if tc.name == "Codex consent alone" {
						// The Keychain reader fails the test if this pass renews.
						if err := scheduledClaudeBrowserPass(t.Context(), app, func() bool { return true }); err != nil {
							t.Fatal(err)
						}
					}
				}
				wantRejection := &claudeRenewalRejection{AccessExpiresAt: deadline.UTC().Truncate(time.Millisecond), LoginEndsAt: loginEnds}
				if tc.name != "scheduled rejection" {
					wantRejection = nil
				}
				if (row.ManagedRenewalRejected == nil) != (wantRejection == nil) ||
					wantRejection != nil && *row.ManagedRenewalRejected != *wantRejection {
					t.Fatalf("wrong rejection record: %+v", row.ManagedRenewalRejected)
				}
				checkRejectionRecord(wantRejection)
				// Claude Code's own renewals are the only changes kae may observe there.
				if tc.watch != constants.ReloginWatchRefreshed && !bytes.Equal(selected, selectedBefore) &&
					(!tc.siblingRenews || !bytes.Contains(selected, []byte("fixture-sibling-access"))) &&
					tc.name != "scheduled rejection" {
					t.Fatal("an unconfirmed or unauthorized watch changed the selected grant")
				}
				if !slices.Equal(steps, tc.steps) {
					t.Fatalf("unexpected subprocess sequence: got %v, want %v", steps, tc.steps)
				}
				return
			}
			args := []string{"claude", name, "--renew-managed", "--json"}
			switch {
			case tc.preview:
				args = append(args, "--dry-run")
			case tc.name == "legacy opt-in cannot confirm":
			default:
				args = append(args, "--yes")
			}
			run := func() (int, string) {
				return captureStdout(t, func() int {
					return cmdRelogin(attempt, args, func(string) *App { return app })
				})
			}
			code, report := run()
			if code != tc.want || strings.Contains(report, refresh) || strings.Contains(report, next) || strings.Contains(report, identityDigest) {
				t.Fatalf("unexpected exit or unsafe report for %s: %d", tc.name, code)
			}
			if tc.reason != "" {
				var refusal errorReport
				if err := json.Unmarshal([]byte(report), &refusal); err != nil || refusal.Reason != tc.reason {
					t.Fatalf("expected typed refusal %s, got %q", tc.reason, refusal.Reason)
				}
			}
			switch tc.name {
			case "canonical legacy grant under alias":
				if !canonicalRead || !configuredRead {
					t.Fatal("legacy lookup did not compare both exact service spellings")
				}
			case "configured legacy grant under alias":
				if !configuredRead {
					t.Fatal("legacy lookup missed the configured spelling")
				}
			case "pre-split pin grant", "recorded pin alias grant", "recorded global alias grant", "managed pin earlier generation grant":
				if !bindingRead {
					t.Fatal("legacy lookup missed the recorded binding spelling")
				}
			case "login home mismatch", "custom credential routing":
				if len(reads) != 0 {
					t.Fatal("unverified routing reached the silent reader")
				}
			case "incomplete provider evidence", "preview with incomplete provider evidence":
				if !slices.Equal(reads, []string{service}) {
					t.Fatal("provider refusal did not follow the selected item's local read")
				}
			case "scoped readers and file snapshot":
				if slices.Contains(reads, secret.Service) || !slices.Contains(reads, service) {
					t.Fatal("file snapshot did not use only file storage and scoped Claude reads")
				}
			case "scoped readers and legacy Keychain identity":
				if len(reads) == 0 || reads[0] != secret.Service || !slices.Contains(reads, service) {
					t.Fatal("legacy identity did not use the scoped Keychain decoder")
				}
			}
			// Open launches created their own lock files.
			if tc.preview && tc.want != constants.ExitLockBusy && !strings.HasPrefix(tc.name, "open launch") {
				if _, err := os.Lstat(app.Paths.LocksDir()); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("preview created runtime lock state")
				}
				if _, err := os.Lstat(lock.Path(app.Paths.DataDir, "claude-native-"+name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("preview created the native lease file")
				}
			}
			if work, err := filepath.Glob(filepath.Join(renewalTemp, "kae-claude-renewal-*")); err != nil ||
				len(work) != 0 && tc.name != "client still running when kae stops waiting" ||
				len(work) != 1 && tc.name == "client still running when kae stops waiting" {
				t.Fatalf("renewal work directories left: %v", work)
			}
			if tc.name == "client still running when kae stops waiting" {
				// The guard's copy keeps a browser renewal from replacing the
				// store while Claude Code finishes, but not open sessions.
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				if lease, err := other.acquireClaudeNativeLease(t.Context(), name, false, true); exitOf(err) != constants.ExitLockBusy {
					if lease != nil {
						lease.Release()
					}
					t.Fatalf("a still-running client lost its native lease: %v", err)
				}
				lease, err := other.acquireClaudeNativeLease(t.Context(), name, true, true)
				if err != nil {
					t.Fatalf("a still-running client blocked open sessions: %v", err)
				}
				lease.Release()
				if err := retainedLease.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(steps, tc.steps) {
				t.Fatalf("unexpected subprocess sequence: got %v, want %v", steps, tc.steps)
			}
			if tc.status != "" {
				var decoded managedClaudeReloginReport
				want := managedClaudeReloginReport{SchemaVersion: 1, Tool: "claude", Account: name, Scope: "shared-config", Status: tc.status}
				if tc.status == constants.ReloginWatchReloginNeeded {
					want.Rejected = &claudeRenewalRejection{AccessExpiresAt: deadline.UTC().Truncate(time.Millisecond), LoginEndsAt: loginEnds}
				}
				checkRejectionRecord(want.Rejected)
				if err := json.Unmarshal([]byte(report), &decoded); err != nil || decoded.Rejected == nil != (want.Rejected == nil) ||
					decoded.Rejected != nil && *decoded.Rejected != *want.Rejected {
					t.Fatalf("incorrect managed renewal report: %s", report)
				}
				decoded.Rejected, want.Rejected = nil, nil
				if decoded != want {
					t.Fatalf("incorrect managed renewal report: %s", report)
				}
			}
		})
	}
}

func conflictingClaudeWatch(t *testing.T, app *App) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type result struct {
		foreground, scheduled       reloginWatchReport
		foregroundErr, scheduledErr error
	}
	done := make(chan result, 1)
	go func() {
		nextCodex := 0
		foreground, foregroundErr := app.foregroundReloginWatchPass(ctx, &nextCodex)
		scheduled, scheduledErr := app.scheduledClaudeWatchPass(ctx, func(context.Context) bool { return true }, func(context.Context, string) bool { return true })
		done <- result{foreground, scheduled, foregroundErr, scheduledErr}
	}()
	select {
	case got := <-done:
		if got.foregroundErr != nil || len(got.foreground.Accounts) != 4 {
			t.Fatalf("foreground watch could not check Codex during Claude exchange: %+v %v", got.foreground, got.foregroundErr)
		}
		for _, row := range got.foreground.Accounts {
			if row.ManagedRenewalStatus != "" || row.Tool == constants.ToolCodex && row.Status != constants.ReloginWatchRetryLater {
				t.Fatalf("wrong foreground result during Claude exchange: %+v", row)
			}
		}
		if got.scheduledErr != nil || len(got.scheduled.Accounts) != 3 ||
			got.scheduled.Accounts[2].ManagedRenewalStatus != constants.ReloginWatchRetryLater {
			t.Fatalf("another Claude watch did not advance and defer during exchange: %+v %v", got.scheduled, got.scheduledErr)
		}
	case <-ctx.Done():
		t.Fatal("concurrent watchers blocked on the Claude exchange")
	}
}

func TestScheduledClaudeWatchOneShotCursor(t *testing.T) {
	base := testApp(t, nil)
	for _, name := range []string{"alt", "main", "side", "zeta"} {
		if err := account.Save(base.Paths.AccountDir(constants.ToolClaude, name), account.Account{Tool: constants.ToolClaude, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := filepath.EvalSymlinks(base.Paths.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(dir, claudeWatchCursor)
	for _, tc := range []struct {
		selected  string
		remove    string
		verified  bool
		disappear bool
	}{
		{},
		{selected: "alt", verified: true},
		{selected: "main", remove: "alt", verified: true, disappear: true},
		{selected: "side", verified: true},
		{selected: "zeta", verified: true},
		{selected: "side", verified: true},
	} {
		if tc.remove != "" {
			if err := os.Remove(filepath.Join(base.Paths.AccountDir(constants.ToolClaude, tc.remove), "account.toml")); err != nil {
				t.Fatal(err)
			}
		}
		worker := testAppAtHome(base.Env.Home, nil)
		worker.Paths.StateDir = t.TempDir()
		worker.Paths.RuntimeDir = t.TempDir()
		worker.Env.GOOS = "darwin"
		worker.claudeRenewal = &claudeRenewalStores{
			managedLogin: func(context.Context, string, string) ([]byte, bool, error) {
				t.Fatal("one-shot cursor fixture reached the managed login")
				return nil, false, nil
			},
			keychain: func(context.Context, string, string) ([]byte, bool, error) {
				t.Fatal("one-shot cursor fixture reached Keychain")
				return nil, false, nil
			},
			snapshot: func(context.Context, string, string, *guardedSourceRoot) ([]byte, bool, error) {
				t.Fatal("one-shot cursor fixture opened a capture")
				return nil, false, nil
			},
		}
		var checked []string
		report, err := worker.scheduledClaudeWatchPass(t.Context(), func(context.Context) bool { return tc.verified },
			func(_ context.Context, name string) bool {
				checked = append(checked, name)
				if tc.disappear {
					if err := os.Remove(filepath.Join(worker.Paths.AccountDir(constants.ToolClaude, name), "account.toml")); err != nil {
						t.Fatal(err)
					}
				}
				return tc.disappear
			})
		if err != nil {
			t.Fatal(err)
		}
		if !tc.verified {
			for _, path := range []string{cursor, lock.Path(dir, claudeWatchCursor)} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unverified worker created cursor state")
				}
			}
			if len(checked) != 0 {
				t.Fatal("unverified worker reached account dispatch")
			}
			continue
		}
		if !slices.Equal(checked, []string{tc.selected}) {
			t.Fatalf("selected %v, want %s", checked, tc.selected)
		}
		raw, err := os.ReadFile(cursor)
		if err != nil || string(raw) != tc.selected {
			t.Fatalf("durable cursor is %q, want %s (%v)", raw, tc.selected, err)
		}
		for _, row := range report.Accounts {
			if (row.ManagedRenewalStatus == constants.ReloginWatchUnavailable) != (row.Account == tc.selected) {
				t.Fatalf("unexpected scheduled outcome %+v", row)
			}
		}
	}
}

func mustClaudeRenewalMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// attemptEnds is a client's output that stays open until the attempt's time
// ends, which closes it.
type attemptEnds struct {
	ctx context.Context
	end context.CancelFunc
}

func (r attemptEnds) Read([]byte) (int, error) {
	r.end()
	<-r.ctx.Done()
	return 0, os.ErrClosed
}
