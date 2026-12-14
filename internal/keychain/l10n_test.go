package keychain

import (
	"context"
	"errors"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// A failed `security` call is a message value: Error() keeps the English text,
// and a human sink renders the catalog's Japanese with the command, the item
// names, the exit code and the stderr snippet verbatim.
func TestSecurityFailuresRenderInJapanese(t *testing.T) {
	ctx := context.Background()
	exit1 := Keychain{Run: &fixedProc{res: proc.Result{Stderr: "boom\n", Code: 1}}}
	notStarted := Keychain{Run: &fixedProc{res: proc.Result{Code: -1, NotStarted: true, Err: errors.New("start refused")}}}
	deleteSvc := func(kc Keychain) error { return kc.DeleteItem(ctx, "svc") }
	cases := []struct {
		name    string
		kc      Keychain
		call    func(kc Keychain) error
		english string
		ja      string
	}{
		{
			"read", exit1, func(kc Keychain) error { _, _, err := kc.ReadItem(ctx, "svc"); return err },
			`security find-generic-password "svc" failed (exit 1)`,
			`security find-generic-password "svc" が失敗しました（終了コード 1）`,
		},
		{
			"exists for account", exit1, func(kc Keychain) error { _, err := kc.ItemExistsForAccount(ctx, "svc", "main"); return err },
			`security find-generic-password "svc" (account "main") failed (exit 1)`,
			`security find-generic-password "svc"（アカウント "main"）が失敗しました（終了コード 1）`,
		},
		{
			"item account", exit1, func(kc Keychain) error { _, _, err := kc.ItemAccount(ctx, "svc"); return err },
			`security find-generic-password "svc" failed (exit 1)`,
			`security find-generic-password "svc" が失敗しました（終了コード 1）`,
		},
		{
			"write", exit1, func(kc Keychain) error { return kc.WriteItem(ctx, "svc", "main", []byte("x")) },
			`security add-generic-password "svc" failed (exit 1): boom`,
			`security add-generic-password "svc" が失敗しました（終了コード 1）: boom`,
		},
		{
			"delete", exit1, deleteSvc,
			`security delete-generic-password "svc" failed (exit 1): boom`,
			`security delete-generic-password "svc" が失敗しました（終了コード 1）: boom`,
		},
		{
			"run without an exit", notStarted, deleteSvc,
			"security delete-generic-password failed: start refused",
			"security delete-generic-password が失敗しました: start refused",
		},
		{
			"no runner",
			Keychain{},
			deleteSvc,
			"the Keychain has no program runner",
			"Keychain にプログラムを実行する手段がありません",
		},
	}
	l10ntest.UseJapanese(t)
	for _, tc := range cases {
		l10ntest.ErrorText(t, tc.name, tc.call(tc.kc), tc.english, tc.ja, false)
	}
}
