package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func codexSharedSymlinkRefused(path string) error {
	return errf(constants.ExitUnsafeRefused, "unsafe Codex shared-config path is a symlink: %q", path)
}

func (app *App) checkCodexSharedInstructionSource(source string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return checkCodexSharedEntry(source, info, false, false)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: the current user must own the link", source)
	}
	home := filepath.Clean(app.Env.Home)
	homeRoot, homeErr := filepath.EvalSymlinks(home)
	dataRoot, dataErr := os.Stat(app.Paths.DataDir)
	if !filepath.IsAbs(home) || homeErr != nil || dataErr != nil {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: could not resolve the user home or kae data directory", source)
	}
	link, err := os.Readlink(source)
	if err != nil {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: cannot read the link", source)
	}
	target, ok := codexSharedInstructionTarget(source, link, homeRoot)
	if !ok || filepath.Ext(target) != ".md" {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: use a direct link to a Markdown file inside the user home and outside the kae data directory", source)
	}
	if !codexSharedInstructionParents(homeRoot, filepath.Dir(source), dataRoot) || !codexSharedInstructionParents(homeRoot, filepath.Dir(target), dataRoot) {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: use real parent directories in the user home outside the kae data directory, owned by the current user without group or other write permission", source)
	}
	info, err = codexSharedEntry(target, false, false)
	if errors.Is(err, fs.ErrNotExist) {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: the target is missing", source)
	}
	if err != nil || info.Mode().Perm()&0o400 == 0 {
		return errf(constants.ExitUnsafeRefused, "cannot share Codex instruction symlink %q: the target must be a readable regular file owned by the current user without additional hard links or group or other write permission", source)
	}
	return nil
}

func codexSharedInstructionTarget(source, link, homeRoot string) (string, bool) {
	// Cleaning an interior ".." can erase an unchecked symlink or directory.
	// A clean relative target can still have leading ".." components.
	isAbsolute := filepath.IsAbs(link)
	link = strings.TrimPrefix(link, "."+string(filepath.Separator))
	if filepath.IsAbs(link) != isAbsolute || filepath.Clean(link) != link {
		return "", false
	}
	target := link
	if !isAbsolute {
		dir := filepath.Dir(source)
		for strings.HasPrefix(link, ".."+string(filepath.Separator)) {
			if dir == homeRoot {
				return "", false
			}
			dir = filepath.Dir(dir)
			link = strings.TrimPrefix(link, ".."+string(filepath.Separator))
		}
		target = filepath.Join(dir, link)
	}
	return target, target != homeRoot && pathWithin(target, homeRoot)
}

func codexSharedInstructionParents(home, dir string, dataRoot fs.FileInfo) bool {
	if !pathWithin(dir, home) || (dir != home && !codexSharedInstructionParents(home, filepath.Dir(dir), dataRoot)) {
		return false
	}
	info, err := codexSharedEntry(dir, true, false)
	return err == nil && !os.SameFile(info, dataRoot)
}

func (app *App) checkLinkedCodexSharedInstructions(home string) error {
	for _, name := range []string{codexSharedInstructionsFile, codexSharedInstructionOverride} {
		destination := filepath.Join(home, name)
		info, err := os.Lstat(destination)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		shared, err := app.codexSharedSourceHome()
		link, linkErr := os.Readlink(destination)
		if err != nil || linkErr != nil || link != filepath.Join(shared, name) {
			return codexSharedSymlinkRefused(destination)
		}
		if err := app.checkCodexSharedInstructionSource(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
