package cmd

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

func ordinaryLoginUID() int {
	if uid := os.Geteuid(); uid == os.Getuid() {
		return uid
	}
	return -1
}

func (app *App) localClaudeRenewalStores(
	loginUID func() int,
	lookupUser func(string) (*user.User, error),
	readLogin func(path, service, account string) ([]byte, bool, error),
) *claudeRenewalStores {
	if app.Env.GOOS != "darwin" {
		return nil
	}
	readKeychain := func(ctx context.Context, service, account string) ([]byte, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		uid := loginUID()
		unverified := l10n.Errorf("ordinary login Keychain route is unverified")
		if uid <= 0 {
			return nil, false, unverified
		}
		id := strconv.Itoa(uid)
		login, err := lookupUser(id)
		if err != nil || login == nil || login.Uid != id || login.Username == "" ||
			login.HomeDir != app.Env.Home || !filepath.IsAbs(login.HomeDir) || filepath.Clean(login.HomeDir) != login.HomeDir ||
			login.HomeDir == "/" || login.Username != app.Env.Username {
			return nil, false, unverified
		}
		for _, name := range []string{"USER", "LOGNAME"} {
			if value := app.Env.Getenv(name); value != "" && value != login.Username {
				return nil, false, unverified
			}
		}
		if service != secret.Service && account != login.Username {
			return nil, false, unverified
		}
		raw, found, err := readLogin(filepath.Join(login.HomeDir, "Library", "Keychains", "login.keychain-db"), service, account)
		if ctx.Err() != nil {
			clear(raw)
			return nil, false, ctx.Err()
		}
		return raw, found, err
	}
	return &claudeRenewalStores{
		keychain: readKeychain,
		snapshot: func(ctx context.Context, dir, ref string, root *guardedSourceRoot) ([]byte, bool, error) {
			return secret.ReadSnapshotSilently(ctx, app.Config.Security.SecretBackend, dir, ref,
				readKeychain, func(ctx context.Context, path string) ([]byte, error) {
					source := quotaSourceFile{root: root, allowMissingParent: true}
					return source.read(ctx, path, true)
				})
		},
		// Ordinary local routing and a readable item leave the stock Claude
		// exchange destination unverified. Historical state roots also need
		// independent verification. See ROADMAP's live acceptance.
	}
}
