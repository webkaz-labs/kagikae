package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const statuslineInputByteLimit = 1 << 20

func CmdStatusline(_ context.Context, args []string) int {
	if len(args) != 1 || args[0] != "claude" {
		return usageLine("statusline claude")
	}
	input, err := io.ReadAll(io.LimitReader(os.Stdin, statuslineInputByteLimit+1))
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if len(input) > statuslineInputByteLimit {
		return finish(commonOpts{}, l10n.Errorf("Claude statusline input exceeds the size limit"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return finish(commonOpts{}, l10n.Errorf("cannot find the home directory"))
	}
	configDir := (claudeadapter.Claude{}).UsageHome(adapter.Env{Home: home, Getenv: os.Getenv})
	summary, err := captureClaudeStatusline(input, configDir, time.Now())
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if summary != "" {
		fmt.Fprintln(os.Stdout, summary)
	}
	return constants.ExitOK
}

func captureClaudeStatusline(input []byte, configDir string, now time.Time) (string, error) {
	record, windows, ok := claudeadapter.UsageFromStatusline(input)
	if !ok {
		return "", nil
	}
	const name = "usage-exact.json"
	if !samePrivateStatuslineRecord(configDir, name, record) {
		path := filepath.Join(configDir, name)
		if err := patch.WriteFileAtomic(path, record, patch.CredentialFileMode); err != nil {
			return "", l10n.Errorf("cannot write Claude statusline usage")
		}
	}
	return usagelimit.FormatAt(windows, now), nil
}

// This no-op is valid only while the open file is still the current private
// regular record. Other callbacks may atomically replace it at any time.
func samePrivateStatuslineRecord(dir, name string, next []byte) bool {
	dirFD, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(dirFD)
	var parent, listed unix.Stat_t
	if unix.Fstat(dirFD, &parent) != nil || int(parent.Uid) != os.Geteuid() || parent.Mode&0o022 != 0 ||
		unix.Fstatat(dirFD, name, &listed, unix.AT_SYMLINK_NOFOLLOW) != nil || !privateStatuslineFile(listed, len(next)) {
		return false
	}
	fd, err := unix.Openat(dirFD, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !privateStatuslineFile(opened, len(next)) ||
		listed.Dev != opened.Dev || listed.Ino != opened.Ino {
		return false
	}
	before, err := f.Stat()
	if err != nil {
		return false
	}
	prev, err := io.ReadAll(io.LimitReader(f, int64(len(next))+1))
	if err != nil || !bytes.Equal(prev, next) {
		return false
	}
	after, err := f.Stat()
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return false
	}
	var latest, currentDir unix.Stat_t
	return unix.Lstat(dir, &currentDir) == nil && currentDir.Dev == parent.Dev && currentDir.Ino == parent.Ino &&
		int(currentDir.Uid) == os.Geteuid() && currentDir.Mode&0o022 == 0 &&
		unix.Fstatat(dirFD, name, &latest, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		privateStatuslineFile(latest, len(next)) && latest.Dev == opened.Dev && latest.Ino == opened.Ino
}

func privateStatuslineFile(stat unix.Stat_t, size int) bool {
	return stat.Mode&(unix.S_IFMT|0o7777) == unix.S_IFREG|0o600 &&
		int(stat.Uid) == os.Geteuid() && stat.Nlink == 1 && stat.Size == int64(size)
}
