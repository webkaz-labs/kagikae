package currentactivity

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

const (
	indexMaxPath   = 4096
	indexMaxLine   = 19 + 1 + indexMaxPath + 1 // signed decimal version, tab, path, newline
	indexMaxHelper = 16 << 20
)

const indexProfile = `(version 1)
(allow default)
(deny network*)
(deny file-write*)
(deny process-fork)
(deny process-exec)
(allow process-exec (literal (param "HELPER")))
(deny file-read-data
  (subpath "/Users") (subpath "/private/tmp") (subpath "/private/var/folders")
  (subpath (param "HOME")) (subpath (param "STORE")))
(allow file-read-data (literal (param "HELPER"))
  (literal (param "DB")) (literal (param "WAL")) (literal (param "SHM")))`

type verifiedIndexHelper struct {
	path  string
	stamp ownedfile.Stamp
}

func verifyIndexHelper(ctx context.Context, path, expected string) (verifiedIndexHelper, error) {
	if len(expected) != sha256.Size*2 || !cleanIndexPath(path) || ctx.Err() != nil {
		return verifiedIndexHelper{}, errors.New("index helper configuration unavailable")
	}
	pin, err := hex.DecodeString(expected)
	if err != nil || expected != hex.EncodeToString(pin) {
		return verifiedIndexHelper{}, errors.New("invalid index helper digest")
	}

	file, before, ok := ownedfile.Open(path, false)
	if !ok {
		return verifiedIndexHelper{}, errors.New("index helper unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Mode().Perm()&0o100 == 0 || info.Mode().Perm()&0o022 != 0 ||
		before.Size <= 0 || before.Size > indexMaxHelper {
		return verifiedIndexHelper{}, errors.New("index helper not an owned executable within bounds")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, indexMaxHelper+1))
	if err != nil || n != before.Size || ctx.Err() != nil || expected != hex.EncodeToString(hash.Sum(nil)) {
		return verifiedIndexHelper{}, errors.New("index helper digest mismatch")
	}
	helper := verifiedIndexHelper{path: path, stamp: before}
	if err := helper.verify(); err != nil {
		return verifiedIndexHelper{}, err
	}
	return helper, nil
}

func (helper verifiedIndexHelper) verify() error {
	// Execution still opens a pathname. The stamps verify observed identity,
	// not a descriptor shared with the operating system's executable loader.
	file, current, ok := ownedfile.Open(helper.path, false)
	if !ok {
		return errors.New("index helper unavailable")
	}
	_ = file.Close()
	if current != helper.stamp {
		return errors.New("index helper changed")
	}
	return nil
}

type indexSample struct {
	version uint64
	path    string
}

func parseIndexSample(line string) (indexSample, error) {
	if len(line) >= indexMaxLine {
		return indexSample{}, errors.New("oversized index sample")
	}
	raw, path, ok := strings.Cut(line, "\t")
	version, err := strconv.ParseUint(raw, 10, 63)
	if !ok || err != nil || raw != strconv.FormatUint(version, 10) || !cleanIndexPath(path) {
		return indexSample{}, errors.New("invalid index sample")
	}
	return indexSample{version: version, path: path}, nil
}

type indexChild struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
}

// The lease requires an interactive Q/X exchange on one connection, while
// runner.StdinCommand closes input after sending its single request.
func launchIndexHelper(ctx context.Context, config Config, home, helper string) (indexProtocol, error) {
	db := filepath.Join(config.Store, "state_5.sqlite")
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", indexProfile,
		"-D", "HELPER="+helper, "-D", "HOME="+home, "-D", "STORE="+config.Store,
		"-D", "DB="+db, "-D", "WAL="+db+"-wal", "-D", "SHM="+db+"-shm",
		helper, config.SessionID, db)
	cmd.Dir = config.Store
	cmd.Env = []string{"HOME=/var/empty", "LC_ALL=C"}
	return startIndexChild(cmd)
}

func startIndexChild(cmd *exec.Cmd) (*indexChild, error) {
	cmd.WaitDelay = 150 * time.Millisecond
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	child := &indexChild{cmd: cmd, input: input, output: bufio.NewReaderSize(output, indexMaxLine)}
	line, err := child.line()
	if err != nil || line != "READY" {
		_ = child.finish(false)
		return nil, errors.New("index helper unavailable")
	}
	return child, nil
}

func (c *indexChild) line() (string, error) {
	line, err := c.output.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	return string(line[:len(line)-1]), nil
}

func (c *indexChild) sample() (indexSample, error) {
	if _, err := io.WriteString(c.input, "Q\n"); err != nil {
		return indexSample{}, err
	}
	line, err := c.line()
	if err != nil {
		return indexSample{}, err
	}
	return parseIndexSample(line)
}

func (c *indexChild) finish(complete bool) error {
	if !complete {
		_ = c.input.Close()
		_ = c.cmd.Process.Kill()
		return c.cmd.Wait()
	}
	_, writeErr := io.WriteString(c.input, "X\n")
	closeErr := c.input.Close()
	_, readErr := c.output.ReadByte()
	if readErr != io.EOF {
		_ = c.cmd.Process.Kill()
		readErr = errors.New("unexpected index helper output")
	} else {
		readErr = nil
	}
	return errors.Join(writeErr, closeErr, readErr, c.cmd.Wait())
}
