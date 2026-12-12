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
	readManagedLogin func(ctx context.Context, path, service, account string) ([]byte, bool, error),
) *claudeRenewalStores {
	if app.Env.GOOS != "darwin" {
		return nil
	}
	readKeychain := func(ctx context.Context, service, account string) ([]byte, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		login, err := app.ordinaryClaudeLoginUser(loginUID, lookupUser)
		if err != nil {
			return nil, false, err
		}
		if service != secret.Service && account != login.Username {
			return nil, false, l10n.Errorf("ordinary login Keychain route is unverified")
		}
		raw, found, err := readLogin(ordinaryLoginKeychainPath(login), service, account)
		if ctx.Err() != nil {
			clear(raw)
			return nil, false, ctx.Err()
		}
		return raw, found, err
	}
	// The selected managed login's owner check reads through /usr/bin/security
	// (SECURITY.md § Unattended Keychain reads). The address is the exact
	// login Keychain of the ordinary login user and that user's account.
	readManaged := func(ctx context.Context, service, account string) ([]byte, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		login, err := app.ordinaryClaudeLoginUser(loginUID, lookupUser)
		if err != nil {
			return nil, false, err
		}
		if account != login.Username {
			return nil, false, l10n.Errorf("ordinary login Keychain route is unverified")
		}
		raw, found, err := readManagedLogin(ctx, ordinaryLoginKeychainPath(login), service, account)
		if ctx.Err() != nil {
			clear(raw)
			return nil, false, ctx.Err()
		}
		return raw, found, err
	}
	return &claudeRenewalStores{
		managedLogin: readManaged,
		keychain:     readKeychain,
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

func ordinaryLoginKeychainPath(login *user.User) string {
	return filepath.Join(login.HomeDir, "Library", "Keychains", "login.keychain-db")
}

func (app *App) ordinaryClaudeLoginUser(loginUID func() int, lookupUser func(string) (*user.User, error)) (*user.User, error) {
	uid := loginUID()
	unverified := l10n.Errorf("ordinary login Keychain route is unverified")
	if uid <= 0 {
		return nil, unverified
	}
	id := strconv.Itoa(uid)
	login, err := lookupUser(id)
	if err != nil || login == nil || login.Uid != id || login.Username == "" ||
		login.HomeDir != app.Env.Home || !filepath.IsAbs(login.HomeDir) || filepath.Clean(login.HomeDir) != login.HomeDir ||
		login.HomeDir == "/" || login.Username != app.Env.Username {
		return nil, unverified
	}
	for _, name := range []string{"USER", "LOGNAME"} {
		if value := app.Env.Getenv(name); value != "" && value != login.Username {
			return nil, unverified
		}
	}
	return login, nil
}
