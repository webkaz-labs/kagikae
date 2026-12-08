package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// A nil entry excludes a provider's writes when this pass holds no lease for it.
type quotaAcquisition map[string]*lock.Lock

func (a quotaAcquisition) take(ctx context.Context, app *App, accounts []account.Account) bool {
	var selected bool
	for _, tool := range [...]string{constants.ToolCodex, constants.ToolClaude} {
		a[tool] = nil
		if slices.ContainsFunc(accounts, func(acc account.Account) bool { return acc.Tool == tool }) {
			selected = true
			a[tool] = app.acquireQuotaProvider(ctx, tool)
		}
	}
	return selected
}

func (a quotaAcquisition) blocked(tool string) bool {
	held, attempted := a[tool]
	return attempted && held == nil
}

func (a quotaAcquisition) release() {
	for _, held := range a {
		held.Release()
	}
}

func (app *App) acquireQuotaProvider(ctx context.Context, tool string) *lock.Lock {
	if tool != constants.ToolClaude && tool != constants.ToolCodex {
		return nil
	}
	if ctx.Err() != nil || os.MkdirAll(app.Paths.StateDir, 0o700) != nil {
		return nil
	}
	dir, err := filepath.EvalSymlinks(app.Paths.StateDir)
	if err != nil {
		return nil
	}
	var source quotaSourceFile
	file, err := source.open(ctx, lock.Path(dir, tool+"-quota"), true, nil, true)
	if err != nil {
		return nil
	}
	held, err := lock.AcquireFile(file)
	if err != nil {
		return nil
	}
	if !source.current(ctx) {
		held.Release()
		return nil
	}
	return held
}

func (app *App) lockQuotaCapture(ctx context.Context, acc account.Account) (held *lock.Lock, busy bool) {
	name := credentialArtifactName(acc.Tool)
	if name == "" || !config.ValidFileName(acc.Name) || acc.CapturedAt.IsZero() || ctx.Err() != nil {
		return nil, false
	}
	held, err := lock.AcquireShared(app.Paths.LocksDir(), acc.Tool)
	if err != nil {
		return nil, errors.Is(err, lock.ErrBusy)
	}
	current, err := app.readAccountMetadata(ctx, acc.Tool, acc.Name)
	auth := current.Artifacts[name]
	if err != nil || current.Tool != acc.Tool || current.Name != acc.Name || !current.CapturedAt.Equal(acc.CapturedAt) ||
		auth != acc.Artifacts[name] || auth.Present && auth.SecretRef != account.SecretRef(acc.Tool, acc.Name, name) {
		held.Release()
		return nil, false
	}
	return held, false
}
