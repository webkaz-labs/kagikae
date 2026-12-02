// Package bundlehelper verifies pinned executables shipped in a macOS app bundle.
package bundlehelper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

const (
	maxHelperSize = 16 << 20
	maxKaeSize    = 128 << 20
)

var ErrUnsafeExecutable = errors.New("bundled helper unavailable or untrusted")

// Resolve returns the bundle path for a fixed helper name. An optional path
// validator applies the caller's additional restrictions to the executable and directory.
func Resolve(name string, validatePath func(string) bool) (string, error) {
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) || (validatePath != nil && !validatePath(executable)) {
		return "", ErrUnsafeExecutable
	}
	// Resolve launch aliases such as /tmp before requiring symlink-free helper IO.
	macOS, err := filepath.EvalSymlinks(filepath.Dir(executable))
	if err != nil || (validatePath != nil && !validatePath(macOS)) {
		return "", ErrUnsafeExecutable
	}
	contents := filepath.Dir(macOS)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app") {
		return "", ErrUnsafeExecutable
	}
	return filepath.Join(contents, "Helpers", name), nil
}

func ValidPin(expected string) bool {
	if len(expected) != sha256.Size*2 {
		return false
	}
	pin, err := hex.DecodeString(expected)
	return err == nil && expected == hex.EncodeToString(pin)
}

type Verified struct {
	path  string
	stamp ownedfile.Stamp
}

// Verify checks the bounded contents of an owned executable against a build-time pin.
func Verify(ctx context.Context, path, expected string) (Verified, error) {
	return verify(ctx, path, expected, maxHelperSize)
}

func VerifyKae(ctx context.Context, path, expected string) (Verified, error) {
	return verify(ctx, path, expected, maxKaeSize)
}

func verify(ctx context.Context, path, expected string, maxSize int64) (Verified, error) {
	if ctx.Err() != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || !ValidPin(expected) {
		return Verified{}, ErrUnsafeExecutable
	}
	file, before, ok := ownedfile.Open(path, false)
	if !ok {
		return Verified{}, ErrUnsafeExecutable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Mode().Perm()&0o100 == 0 || info.Mode().Perm()&0o022 != 0 ||
		before.Size <= 0 || before.Size > maxSize {
		return Verified{}, ErrUnsafeExecutable
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(file, maxSize+1))
	if err != nil || n != before.Size || hex.EncodeToString(digest.Sum(nil)) != expected || ctx.Err() != nil {
		return Verified{}, ErrUnsafeExecutable
	}
	helper := Verified{path: path, stamp: before}
	if err := helper.Recheck(); err != nil {
		return Verified{}, err
	}
	return helper, nil
}

// Recheck compares the observed stamp. The executable loader opens its own pathname.
func (helper Verified) Recheck() error {
	file, current, ok := ownedfile.Open(helper.path, false)
	if !ok {
		return ErrUnsafeExecutable
	}
	_ = file.Close()
	if current != helper.stamp {
		return ErrUnsafeExecutable
	}
	return nil
}
