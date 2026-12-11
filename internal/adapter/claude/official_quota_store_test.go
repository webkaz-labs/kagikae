package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestReadStoreQuotaUsesProfileFetchedInTheRead(t *testing.T) {
	const selected = `{"accountUuid":"user-main","emailAddress":"you@example.com","organizationUuid":"org-main"}`
	const other = `{"accountUuid":"user-side","emailAddress":"you@example.com","organizationUuid":"org-side"}`
	const meters = `{"five_hour":{"utilization":21,"resets_at":"2099-01-01T00:00:00Z"},"seven_day":{"utilization":48,"resets_at":"2099-01-03T00:00:00Z"}}`
	usage := `{"type":"control_response","response":{"subtype":"success","request_id":"initialize","response":{}}}` + "\n" +
		`{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"max","rate_limits_available":true,"rate_limits":` + meters + `}}}` + "\n"
	for _, tc := range []struct {
		name, version, account, wantDigest  string
		plaintext, existing, noMeters       bool
		replaced, failedLaunch, defaultFile bool
		homePlaintext, relinked, otherHome  bool
		escapedCredential                   bool
		// unverified names the login item check that fails: 1 before the
		// client starts, 2 after it exits.
		unverified int
		wantErr    error
		calls      int
	}{
		{name: "selected login", version: "2.1.339", account: selected, wantDigest: OAuthIdentityDigest([]byte(selected)), calls: 2},
		{name: "later patch", version: "2.1.340", account: selected, wantDigest: OAuthIdentityDigest([]byte(selected)), calls: 2},
		{name: "later minor", version: "2.2.0", account: selected, wantDigest: OAuthIdentityDigest([]byte(selected)), calls: 2},
		{name: "below minimum", version: "2.1.338", wantErr: ErrQuotaVersionUnsupported, calls: 1},
		{name: "release with a known account override", version: "2.1.332", wantErr: ErrQuotaVersionUnsupported, calls: 1},
		{name: "other login with equal meters", version: "2.1.339", account: other, wantDigest: OAuthIdentityDigest([]byte(other)), calls: 2},
		{name: "no profile fetched", version: "2.1.339", wantErr: errOfficialQuota, calls: 2},
		{name: "profile without organization", version: "2.1.339", account: `{"accountUuid":"user-main","emailAddress":"you@example.com"}`, wantErr: errOfficialQuota, calls: 2},
		{name: "plaintext credential written", version: "2.1.339", account: selected, plaintext: true, wantErr: ErrStoreQuotaCredentialFallback, calls: 2},
		{name: "credential left when SDK returns no reading", version: "2.1.339", plaintext: true, noMeters: true, wantErr: ErrStoreQuotaCredentialFallback, calls: 2},
		{name: "credential left before SDK initializes", version: "2.1.339", plaintext: true, failedLaunch: true, wantErr: ErrStoreQuotaCredentialFallback, calls: 2},
		{name: "credential path points outside private work", version: "2.1.339", account: selected, escapedCredential: true, wantErr: errOfficialQuota, calls: 2},
		{name: "unavailable meters", version: "2.1.339", account: selected, noMeters: true, wantErr: errOfficialQuota, calls: 2},
		{name: "release without bound-read evidence", version: "2.1.337", wantErr: ErrQuotaVersionUnsupported, calls: 1},
		{name: "reused configuration", version: "2.1.339", existing: true, wantErr: errOfficialQuota},
		{name: "binary replaced after preflight", version: "2.1.339", replaced: true, wantErr: ErrQuotaClientUnavailable, calls: 1},
		{name: "helper starts but SDK does not", version: "2.1.339", failedLaunch: true, wantErr: errOfficialQuota, calls: 2},
		{name: "default home plaintext stays outside the client", version: "2.1.339", account: selected, defaultFile: true, wantDigest: OAuthIdentityDigest([]byte(selected)), calls: 2},
		{name: "plaintext credential in the private home", version: "2.1.339", account: selected, homePlaintext: true, wantErr: ErrStoreQuotaCredentialFallback, calls: 2},
		{name: "home is not the login user's", version: "2.1.339", account: selected, otherHome: true, wantErr: ErrStoreQuotaKeychainUnverified, calls: 1},
		{name: "login item unverified before the start", version: "2.1.339", account: selected, unverified: 1, wantErr: ErrStoreQuotaKeychainUnverified, calls: 1},
		{name: "login item unverified after the exit", version: "2.1.339", account: selected, unverified: 2, wantErr: errOfficialQuota, calls: 2},
		{name: "login link replaced during the read", version: "2.1.339", account: selected, relinked: true, wantErr: errOfficialQuota, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortStoreRefreshWait(t)
			home, work, store := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "store-0123")
			binDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			binaryPath := filepath.Join(binDir, "claude")
			if err := os.WriteFile(binaryPath, []byte("fixture"), 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.defaultFile {
				defaultConfig := filepath.Join(home, ".claude")
				if err := os.Mkdir(defaultConfig, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(defaultConfig, ".credentials.json"), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			config := filepath.Join(work, "config")
			if tc.existing {
				if err := os.Mkdir(config, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			env := adapter.Env{
				Home: home, GOOS: "darwin",
				LookPath: func(string) (string, error) { return "/fixture/claude", nil },
				Getenv: func(key string) string {
					return map[string]string{
						"PATH": "/fixture/bin", "USER": "fixture-user", "CLAUDE_CONFIG_DIR": "/private-project",
						"XDG_CONFIG_HOME": "/private-config", "ANTHROPIC_API_KEY": "fixture-key",
					}[key]
				},
			}
			login := storeQuotaLoginKeychain(home)
			verified := stubStoreLoginItem(t, func(call int) bool { return call != tc.unverified })
			stubStoreLoginHome(t, !tc.otherHome)
			calls := 0
			lockDir := t.TempDir()
			lease, err := lock.AcquireShared(lockDir, NativeLeasePrefix+"main")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(lease.Release)
			reader, err := lock.Acquire(lockDir, StoreQuotaLeasePrefix+"main")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(reader.Release)
			original := runner.RunLeasedStdio
			t.Cleanup(func() { runner.RunLeasedStdio = original })
			inProcessStoreWorker(t, func(ctx context.Context, binary, dir string, childEnv, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				return runner.RunLeasedStdio(ctx, binary, dir, childEnv, args, []*lock.Lock{lease, reader}, exchange)
			})
			runner.RunLeasedStdio = func(_ context.Context, binary, dir string, childEnv, args []string, leases []*lock.Lock, exchange func(io.WriteCloser, io.Reader) error) error {
				calls++
				if !slices.Equal(leases, []*lock.Lock{lease, reader}) || binary != binaryPath || (calls == 1) != (dir == work) ||
					!slices.Contains(childEnv, "CLAUDE_CONFIG_DIR="+filepath.Join(dir, "config")) || !slices.Contains(childEnv, EnvSecureStorageDir+"="+store) ||
					!slices.Contains(childEnv, "HOME="+filepath.Join(dir, "home")) || !slices.Contains(childEnv, "USER=fixture-user") ||
					slices.ContainsFunc(childEnv, func(entry string) bool {
						return strings.HasPrefix(entry, "ANTHROPIC_API_KEY=") || strings.HasPrefix(entry, "XDG_CONFIG_HOME=") ||
							entry == "HOME="+home || entry == "HOME="+work || entry == "PATH=/fixture/bin" || entry == "CLAUDE_CONFIG_DIR=/private-project"
					}) {
					t.Fatalf("child did not select the store from a new configuration: %s %v", dir, childEnv)
				}
				// The preflight needs no Keychain; the SDK client sees only the login link.
				if calls == 1 {
					assertStoreQuotaHomeEntries(t, filepath.Join(dir, "home"), "")
				} else {
					assertStoreQuotaHomeEntries(t, filepath.Join(dir, "home"), login)
				}
				if calls == 1 {
					if tc.replaced {
						if err := os.Rename(binaryPath, binaryPath+".old"); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(binaryPath, []byte("replacement"), 0o700); err != nil {
							t.Fatal(err)
						}
					}
					return exchange(&sdkQuotaTestInput{}, strings.NewReader(tc.version+" (Claude Code)\n"))
				}
				if !slices.Contains(args, "--input-format") || !slices.Contains(childEnv, "CLAUDE_CODE_ENTRYPOINT=sdk-ts") {
					t.Fatalf("store read did not use the SDK exchange: %v", args)
				}
				if tc.account != "" {
					if err := os.WriteFile(filepath.Join(dir, "config", ".claude.json"), []byte(`{"oauthAccount":`+tc.account+`}`), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.plaintext {
					if err := os.WriteFile(filepath.Join(dir, "config", ".credentials.json"), []byte("{}"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.homePlaintext {
					if err := os.Mkdir(filepath.Join(dir, "home", ".claude"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "home", ".claude", ".credentials.json"), []byte("{}"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.escapedCredential {
					outside := t.TempDir()
					if err := os.WriteFile(filepath.Join(outside, ".credentials.json"), []byte("{}"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(outside, filepath.Join(dir, "home", ".claude")); err != nil {
						t.Fatal(err)
					}
				}
				if tc.failedLaunch {
					return exchange(&sdkQuotaTestInput{}, strings.NewReader(""))
				}
				if tc.relinked {
					link := filepath.Join(dir, "home", "Library", "Keychains", "login.keychain-db")
					if err := os.Remove(link); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filepath.Join(t.TempDir(), "login.keychain-db"), link); err != nil {
						t.Fatal(err)
					}
				}
				reply := usage
				if tc.noMeters {
					reply = strings.Replace(reply, `"rate_limits_available":true`, `"rate_limits_available":false`, 1)
				}
				return exchange(&sdkQuotaTestInput{}, strings.NewReader(reply))
			}
			leases := StoreQuotaLeases{Dir: lockDir, Account: "main", Native: lease, Reader: reader}
			got, err := (Claude{}).ReadStoreQuota(t.Context(), env, binaryPath, work, store, leases)
			if calls != tc.calls {
				t.Fatalf("child calls = %d, want %d", calls, tc.calls)
			}
			// The worker checks the exact login route of the user's HOME, for the
			// store's service and the session's account, before and after the client.
			address := login + "|" + NativeConfigKeychainNamespace(store) + "|fixture-user"
			for _, seen := range *verified {
				if seen != address {
					t.Fatalf("verified %q, want %q", seen, address)
				}
			}
			if (tc.wantErr == nil && len(*verified) != 2) || (tc.unverified != 0 && len(*verified) != tc.unverified) {
				t.Fatalf("login item checks = %d", len(*verified))
			}
			if got.Started != (calls == 2 && !tc.failedLaunch) {
				t.Fatalf("SDK started = %v after %d child calls", got.Started, calls)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || got.Windows != nil || got.IdentityDigest != "" {
					t.Fatalf("accepted an unbound reading: %+v, %v", got, err)
				}
				return
			}
			if err != nil || got.IdentityDigest != tc.wantDigest || len(got.Windows) != 2 ||
				got.Windows[0].UsedPercent != 21 || got.Windows[1].UsedPercent != 48 {
				t.Fatalf("store reading = %+v, %v", got, err)
			}
		})
	}
}
