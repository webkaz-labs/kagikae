package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func (app *App) readManagedCodexQuotaSource(ctx context.Context, name string) ([]byte, error) {
	data := app.Paths.DataDir
	home := app.codexSharedRunHome(name)
	relative, err := filepath.Rel(data, home)
	if err != nil {
		return nil, quotaSourceUnsafe
	}
	dataRoot, err := openCodexRoot(data)
	if err != nil {
		return nil, err
	}
	defer dataRoot.Close()
	root, homeInfo, err := openCodexRootDir(dataRoot, data, relative, openCodexDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if homeInfo.Mode() != os.ModeDir|0o700 {
		return nil, quotaSourceUnsafe
	}

	var marker quotaSourceFile
	markerFile, err := marker.openInRoot(ctx, root, filepath.Join(home, codexSharedSeededFile), true, false)
	seed, err := marker.readOpened(ctx, markerFile, err)
	if err != nil || len(seed) != 0 {
		return nil, quotaSourceUnsafe
	}
	record := quotaSourceFile{maxBytes: codexSharedSourceLimit}
	recordFile, err := record.openInRoot(ctx, root, filepath.Join(home, codexSharedSourceFile), true, false)
	recorded, err := record.readOpened(ctx, recordFile, err)
	if err != nil {
		return nil, err
	}
	source, err := resolveCodexReloginSourceHome(string(recorded), home, data, true)
	if err != nil {
		return nil, err
	}

	settingsPath := filepath.Join(home, codexSharedConfigFile)
	effectiveSettings := settingsPath
	settingsRoot := root
	info, err := root.Lstat(codexSharedConfigFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	linked := info != nil && info.Mode()&os.ModeSymlink != 0
	if linked {
		effectiveSettings = filepath.Join(source.resolved, codexSharedConfigFile)
		settingsRoot = nil
		if !managedCodexQuotaConfigLinkCurrent(root, info, effectiveSettings) {
			return nil, quotaSourceUnsafe
		}
	}
	var settings quotaSourceFile
	spec, err := codexSharedFileSpecAt(ctx, home, effectiveSettings, &settings, settingsRoot)
	auth := filepath.Join(home, codexSharedAuthFile)
	if err != nil || spec.Kind != constants.KindFile || spec.Target != auth || linked && !settings.exists {
		return nil, quotaSourceUnsupportedStore
	}
	// A source home must not reach the dedicated credential through an alias.
	globalAuth := filepath.Join(source.resolved, codexSharedAuthFile)
	if sharedCodexSameFile(globalAuth, auth) {
		return nil, quotaSourceUnsafe
	}
	var credential quotaSourceFile
	authFile, err := credential.openInRoot(ctx, root, auth, true, false)
	payload, err := credential.readOpened(ctx, authFile, err)
	if err != nil {
		return nil, err
	}
	if !codexSharedAuthAllowed(payload) {
		return nil, quotaSourceUnsafe
	}
	currentHome, err := codexSharedEntry(home, true, false)
	if err != nil || currentHome.Mode() != os.ModeDir|0o700 || !os.SameFile(homeInfo, currentHome) ||
		!source.current() || !marker.current(ctx) || !record.current(ctx) || !settings.current(ctx) ||
		linked && !managedCodexQuotaConfigLinkCurrent(root, info, effectiveSettings) ||
		!credential.current(ctx) || sharedCodexSameFile(globalAuth, auth) {
		return nil, quotaSourceBindingChanged
	}
	return payload, nil
}

func managedCodexQuotaConfigLinkCurrent(root *os.Root, before fs.FileInfo, expected string) bool {
	target, err := root.Readlink(codexSharedConfigFile)
	if err != nil || target != expected {
		return false
	}
	info, err := root.Lstat(codexSharedConfigFile)
	return err == nil && info.Mode()&os.ModeSymlink != 0 && os.SameFile(info, before)
}
