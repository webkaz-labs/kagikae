package patch

import (
	"crypto/rand"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// CredentialFileMode is the mode for newly created credential files.
const CredentialFileMode fs.FileMode = 0o600

// SyncFile flushes a written temp file before it is renamed into place. It is a
// variable only so a test binary can replace it; production code never
// reassigns it. A test cannot observe power-loss durability, so a no-op
// replacement does not weaken what a test proves.
var SyncFile = func(f *os.File) error { return f.Sync() }

// WriteFileAtomic writes data via a temp file + rename in the same directory.
// The given mode is always enforced, even when the destination existed with
// looser permissions (credential files must end up 0600). Parent directories
// are not created implicitly.
func WriteFileAtomic(path string, data []byte, mode fs.FileMode) error {
	return writeFileAtomic(path, data, mode, os.Rename)
}

// WriteFileAtomicChecked is WriteFileAtomic that calls ready after the data is
// on disk and right before the rename, and leaves path as it is when ready
// returns an error, which it returns as it is.
func WriteFileAtomicChecked(path string, data []byte, mode fs.FileMode, ready func() error) error {
	var readyErr error
	err := writeFileAtomic(path, data, mode, func(from, to string) error {
		if readyErr = ready(); readyErr != nil {
			return readyErr
		}
		return os.Rename(from, to)
	})
	if readyErr != nil {
		return readyErr
	}
	return err
}

// WriteFileAtomicNew publishes a complete file without replacing an existing one.
func WriteFileAtomicNew(path string, data []byte, mode fs.FileMode) error {
	return writeFileAtomic(path, data, mode, renameFileNew)
}

func writeFileAtomic(path string, data []byte, mode fs.FileMode, publish func(string, string) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, pathTempPrefix(path)+"*")
	if err != nil {
		return l10n.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := flushAtomicFile(tmp, data, mode); err != nil {
		return err
	}
	if err := publish(tmpName, path); err != nil {
		return l10n.Errorf("rename temp file: %w", err)
	}
	sweepStaleTemps(os.DirFS(dir), []string{pathTempPrefix(path)}, func(name string) error {
		return os.Remove(filepath.Join(dir, name))
	})
	return nil
}

// staleTempAge is how old an orphaned temp file must be before a later write
// removes it. A live writer renames within milliseconds; the margin covers a
// stalled fsync.
const staleTempAge = time.Hour

// secretTempPrefix names the temp files of the held-directory writers.
const secretTempPrefix = ".kae-secret-"

// pathTempPrefix is the temp-file name prefix of the path-form writer for path.
func pathTempPrefix(path string) string { return "." + filepath.Base(path) + ".tmp-" }

// sweepStaleTemps removes regular files named with any prefix, older than
// staleTempAge, from dir. A writer killed between create and rename (SIGKILL, or SIGTERM
// without a handler) cannot run its deferred remove; this is the only cleanup
// for that case. Errors are ignored: the write that triggered the sweep has
// already succeeded.
func sweepStaleTemps(dir fs.FS, prefixes []string, remove func(name string) error) {
	entries, err := fs.ReadDir(dir, ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !hasAnyPrefix(e.Name(), prefixes) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < staleTempAge {
			continue
		}
		_ = remove(e.Name())
	}
}

// WriteFileAtomicRoot replaces a leaf through the held directory during the entire write.
func WriteFileAtomicRoot(root *os.Root, leaf string, data []byte, mode fs.FileMode) error {
	return writeFileAtomicRoot(root, leaf, data, mode, root.Rename)
}

// WriteFileAtomicNewRoot publishes a complete file without replacing an existing leaf.
func WriteFileAtomicNewRoot(root *os.Root, leaf string, data []byte, mode fs.FileMode) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeFileAtomicRoot(root, leaf, data, mode, func(from, to string) error {
		return RenameNewAt(int(dir.Fd()), from, to)
	})
}

func writeFileAtomicRoot(root *os.Root, leaf string, data []byte, mode fs.FileMode, publish func(string, string) error) error {
	if filepath.Base(leaf) != leaf || !filepath.IsLocal(leaf) || leaf == "." {
		return fs.ErrInvalid
	}
	name := secretTempPrefix + rand.Text()
	tmp, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	if err := flushAtomicFile(tmp, data, mode); err != nil {
		return err
	}
	if err := publish(name, leaf); err != nil {
		return err
	}
	sweepStaleTemps(root.FS(), []string{secretTempPrefix, pathTempPrefix(leaf)}, root.Remove)
	return nil
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func flushAtomicFile(tmp *os.File, data []byte, mode fs.FileMode) error {
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return l10n.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return l10n.Errorf("write temp file: %w", err)
	}
	if err := SyncFile(tmp); err != nil {
		tmp.Close()
		return l10n.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return l10n.Errorf("close temp file: %w", err)
	}
	return nil
}
