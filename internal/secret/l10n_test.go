package secret

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// The secret store's errors are message values: Error() keeps the English text
// and a human sink renders the catalog's Japanese, with the sentinel head and
// the upstream stderr snippet in place.
func TestSecretErrorsRenderInJapanese(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	corrupt := fileBackend{dir: dir}
	if err := os.WriteFile(corrupt.path("claude"), []byte("not base64!"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	failing := runnertest.Reply{Stderr: "boom\n", Code: 1}
	const key = "claude"

	cases := []struct {
		name    string
		err     func() error
		english string
		ja      string
	}{
		{
			"keychain off macOS", func() error {
				_, err := Resolve(BackendKeychain, "linux", Stores{Dir: dir, LookPath: lookPathMissing})
				return err
			}, "secret store unavailable: keychain backend requires macOS",
			"シークレットストアを使えません: キーチェーンは macOS でしか使えません",
		},
		{
			"no secret-tool", func() error {
				_, err := Resolve(BackendLibsecret, "linux", Stores{Dir: dir, LookPath: lookPathMissing})
				return err
			}, "secret store unavailable: secret-tool not found in PATH (install libsecret tools)",
			"シークレットストアを使えません: PATH に secret-tool が見つかりません（libsecret のツールをインストールしてください）",
		},
		{
			"no OS store", func() error {
				_, err := Resolve(BackendAuto, "linux", Stores{Dir: dir, LookPath: lookPathMissing})
				return err
			}, `secret store unavailable: no OS credential store found; install libsecret tools or opt in with security.secret_backend = "file"`,
			`シークレットストアを使えません: OS の認証ストアが見つかりません。libsecret のツールをインストールするか、security.secret_backend = "file" を設定してファイルへの保存を選んでください`,
		},
		{"unknown backend", func() error {
			_, err := Resolve("bogus", "linux", Stores{Dir: dir, LookPath: lookPathFound})
			return err
		}, `unknown secret_backend "bogus"`, `secret_backend の値 "bogus" は不明です`},
		{"invalid key", func() error {
			_, _, err := corrupt.Get(ctx, "../x")
			return err
		}, `invalid secret key "../x"`, `シークレットのキー "../x" が不正です`},
		{
			"not kagikae-encoded", func() error {
				_, _, err := corrupt.Get(ctx, "claude")
				return err
			}, "file entry claude is not kagikae-encoded: illegal base64 data at input byte 3",
			"file の項目 claude は kagikae の形式でエンコードされていません: illegal base64 data at input byte 3",
		},
		{
			"create secret dir", func() error {
				return fileBackend{dir: blocker}.Set(ctx, "claude", []byte("x"))
			}, "create secret dir: not a directory: " + blocker,
			"シークレットのディレクトリを作成できません: ディレクトリではありません: " + blocker,
		},
		{
			"keychain get", func() error {
				_, _, err := security(t, failing, "find-generic-password", "-s", Service, "-a", key, "-w").Get(ctx, key)
				return err
			}, "security find-generic-password failed (exit 1)",
			"security find-generic-password が失敗しました（終了コード 1）",
		},
		{
			"keychain set", func() error {
				return security(t, failing, "add-generic-password", "-U", "-s", Service, "-a", key, "-w", encodePayload([]byte("x"))).Set(ctx, key, []byte("x"))
			}, "security add-generic-password failed (exit 1): boom",
			"security add-generic-password が失敗しました（終了コード 1）: boom",
		},
		{
			"keychain delete", func() error {
				return security(t, failing, "delete-generic-password", "-s", Service, "-a", key).Delete(ctx, key)
			}, "security delete-generic-password failed (exit 1)",
			"security delete-generic-password が失敗しました（終了コード 1）",
		},
		{"libsecret lookup", func() error {
			_, _, err := secretTool(t, "", failing, "lookup", "service", Service, "key", key).Get(ctx, key)
			return err
		}, "secret-tool lookup failed (exit 1): boom", "secret-tool lookup が失敗しました（終了コード 1）: boom"},
		{"libsecret store", func() error {
			return secretTool(t, encodePayload([]byte("x")), failing, "store", "--label", Service+"/"+key, "service", Service, "key", key).Set(ctx, key, []byte("x"))
		}, "secret-tool store failed (exit 1): boom", "secret-tool store が失敗しました（終了コード 1）: boom"},
		{"libsecret clear", func() error {
			return secretTool(t, "", failing, "clear", "service", Service, "key", key).Delete(ctx, key)
		}, "secret-tool clear failed (exit 1): boom", "secret-tool clear が失敗しました（終了コード 1）: boom"},
		{"libsecret search", func() error {
			_, err := secretTool(t, "", failing, "search", "--all", "service", Service).Keys(ctx)
			return err
		}, "secret-tool search failed (exit 1): boom", "secret-tool search が失敗しました（終了コード 1）: boom"},
		{
			"libsecret lookup cut short", func() error {
				_, _, err := libsecretBackend{run: answer(proc.Result{Code: 1, PipesCut: true, Stderr: "boom\n"})}.Get(ctx, "claude")
				return err
			}, "secret-tool lookup failed: the subprocess output or input was cut short; its stderr: boom",
			"secret-tool lookup が失敗しました: サブプロセスの出力または入力が途中で切れました。標準エラー出力: boom",
		},
		{
			"keychain delete stopped", func() error {
				return keychainBackend{run: answer(proc.Result{Code: -1, Signaled: true, Signal: 9})}.Delete(ctx, "claude")
			}, "security delete-generic-password failed: the subprocess was stopped before it exited",
			"security delete-generic-password が失敗しました: サブプロセスは終了する前に停止されました",
		},
	}
	l10ntest.UseJapanese(t)
	for _, tc := range cases {
		l10ntest.ErrorText(t, tc.name, tc.err(), tc.english, tc.ja, false)
	}
	_, err := Resolve(BackendAuto, "linux", Stores{Dir: dir, LookPath: lookPathMissing})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("errors.Is must still find ErrUnavailable under Japanese: %v", err)
	}
}

// answer is a proc.Runner whose every run left res: the facts no runner.Runner
// double can produce.
type answer proc.Result

func (a answer) Run(context.Context, proc.Request) proc.Result { return proc.Result(a) }

// A run that gave no exit to read is an error errors.Is reaches, never a
// missing item, even when its stderr says the item could not be found.
func TestOSStoresReadAFailedRunAsAnError(t *testing.T) {
	ctx := context.Background()
	missing := answer(proc.Result{Code: -1, NotStarted: true, Err: proc.ErrNotFound})
	if _, _, err := (keychainBackend{run: missing}).Get(ctx, "claude"); !errors.Is(err, proc.ErrNotFound) {
		t.Errorf("keychain get with no security: %v, want ErrNotFound", err)
	}
	cut := answer(proc.Result{Code: 44, PipesCut: true, Stderr: "security: could not be found"})
	if _, found, err := (keychainBackend{run: cut}).Get(ctx, "claude"); found || !errors.Is(err, runner.ErrIncompleteOutput) {
		t.Errorf("keychain get cut short: found=%v err=%v, want ErrIncompleteOutput", found, err)
	}
	if err := (keychainBackend{run: cut}).Delete(ctx, "claude"); !errors.Is(err, runner.ErrIncompleteOutput) {
		t.Errorf("keychain delete cut short: %v, want ErrIncompleteOutput", err)
	}
	stopped := answer(proc.Result{Code: -1, Signaled: true, Signal: 9})
	if keys, err := (libsecretBackend{run: stopped}).Keys(ctx); keys != nil || !errors.Is(err, runner.ErrStopped) {
		t.Errorf("libsecret search stopped: keys=%v err=%v, want ErrStopped", keys, err)
	}
}
