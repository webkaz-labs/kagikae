package claude

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

func openPluginStore(data, store string) (*os.Root, error) {
	relative, err := filepath.Rel(data, store)
	if err != nil || !strings.HasPrefix(relative, "isolation"+string(filepath.Separator)) {
		return nil, errPluginLayout
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openPluginDirs(root, relative)
}

func openHomePluginDir(root *os.Root, path string) (*os.Root, error) {
	relative, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsAbs(path) || !filepath.IsLocal(relative) || relative == "." {
		return nil, errPluginLayout
	}
	return openPluginDirs(root, relative)
}

func openPluginDirs(root *os.Root, path string) (*os.Root, error) {
	if !filepath.IsLocal(path) || path == "." || filepath.Clean(path) != path {
		return nil, errPluginLayout
	}
	base := root
	for leaf := range strings.SplitSeq(path, string(filepath.Separator)) {
		next, err := openPluginDir(base, leaf)
		if base != root {
			_ = base.Close()
		}
		if err != nil {
			return nil, err
		}
		base = next
	}
	return base, nil
}

func openPluginDir(root *os.Root, leaf string) (*os.Root, error) {
	info, err := root.Lstat(leaf)
	if err != nil {
		return nil, err
	}
	if !trustedPluginNode(info, true) {
		return nil, errPluginLayout
	}
	dir, err := root.OpenRoot(leaf)
	if err != nil {
		return nil, err
	}
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, current) || !trustedPluginNode(current, true) {
		_ = dir.Close()
		return nil, errPluginLayout
	}
	return dir, nil
}

func readOptionalPluginFile(root *os.Root, path, empty string) (pinPluginFile, error) {
	file, err := readPluginFile(root, path, pluginMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return pinPluginFile{path: path, data: []byte(empty), mode: 0o600}, nil
	}
	return file, err
}

func readPluginFile(root *os.Root, path string, limit int64) (pinPluginFile, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return pinPluginFile{}, err
	}
	if !trustedPluginNode(info, false) || info.Size() > limit {
		return pinPluginFile{}, errPluginLayout
	}
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return pinPluginFile{}, err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || !trustedPluginNode(current, false) {
		return pinPluginFile{}, errPluginLayout
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return pinPluginFile{}, errPluginLayout
	}
	return pinPluginFile{path: path, data: data, mode: current.Mode().Perm(), exists: true}, nil
}

func trustedPluginNode(info fs.FileInfo, dir bool) bool {
	if info.Mode().Perm()&0o022 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && (dir && info.IsDir() ||
		!dir && info.Mode().IsRegular() && stat.Nlink == 1)
}

type pinPluginEdit struct {
	original pinPluginFile
	data     []byte
}

// publishPluginEdit rechecks the mixed-state file because Claude's own writers
// do not hold kae's pin lock.
func publishPluginEdit(root *os.Root, edit pinPluginEdit) error {
	original := edit.original
	if !original.exists {
		return patch.WriteFileAtomicNewRoot(root, original.path, edit.data, original.mode)
	}
	current, err := readPluginFile(root, original.path, pluginMetadataLimit)
	if err != nil || current.mode != original.mode || !bytes.Equal(current.data, original.data) {
		return errPluginLayout
	}
	return patch.WriteFileAtomicRoot(root, original.path, edit.data, original.mode)
}

func mkdirPluginDirs(root *os.Root, path string) (*os.Root, error) {
	base := root
	for leaf := range strings.SplitSeq(path, string(filepath.Separator)) {
		err := base.Mkdir(leaf, 0o700)
		if err == nil || errors.Is(err, fs.ErrExist) {
			var next *os.Root
			next, err = openPluginDir(base, leaf)
			if err == nil {
				if base != root {
					_ = base.Close()
				}
				base = next
				continue
			}
		}
		if base != root {
			_ = base.Close()
		}
		return nil, err
	}
	return base, nil
}

func writePluginPayload(root *os.Root, file pinPluginFile) error {
	parent, leaf := filepath.Split(file.path)
	if parent != "" {
		dir, err := mkdirPluginDirs(root, strings.TrimSuffix(parent, string(filepath.Separator)))
		if err != nil {
			return err
		}
		defer dir.Close()
		root = dir
	}
	return patch.WriteFileAtomicNewRoot(root, leaf, file.data, 0o600|file.mode&0o100)
}
