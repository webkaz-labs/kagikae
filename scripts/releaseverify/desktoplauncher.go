package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"time"
)

const (
	desktopLauncherUsage = "usage: releaseverify --desktop-launcher /absolute/desktop-declaration-result.json /absolute/staging-directory-with-the-declaration"
	// desktopLauncherBin is the command the launcher archive provides.
	desktopLauncherBin = "kagikae-desktop-install"
	// desktopLauncherProject is the Packslip project the launcher archive is
	// signed under, beside the CLI's github.com/webkaz-labs/kagikae.
	desktopLauncherProject = "github.com/webkaz-labs/kagikae/desktop"
	// desktopDeclarationMaxBytes bounds the declaration read; a real one is
	// under 2 KiB.
	desktopDeclarationMaxBytes = 64 << 10
	// desktopLaunchedPrefix begins the desktop field of a launcher result; the
	// signing preflight requires it.
	desktopLaunchedPrefix = "launcher composed from the declaration;"
)

// desktopLauncherJob composes the launcher archive from the JSON result of a
// successful --desktop-declaration run and the declaration it wrote, and
// publishes it in the same staging directory with the ZIP publication rules.
// The archive is a staging output: it becomes distributed trust only once it
// is signed as desktopLauncherProject.
func desktopLauncherJob(ctx context.Context, args []string) (result, int) {
	if len(args) != 2 || !filepath.IsAbs(args[0]) || !filepath.IsAbs(args[1]) {
		return result{Status: "failed", Reason: desktopLauncherUsage}, 1
	}
	got, err := stageDesktopLauncher(ctx, args[0], args[1])
	if err != nil {
		return result{Status: "failed", Tag: got.Tag, Reason: err.Error()}, 1
	}
	return got, 0
}

// desktopDeclarationWire holds the only members a successful
// --desktop-declaration result carries.
type desktopDeclarationWire struct {
	desktopStageWire         `json:",inline"`
	DesktopDeclarationSHA256 map[string]string `json:"desktop_declaration_sha256"`
}

func stageDesktopLauncher(ctx context.Context, receipt, staging string) (result, error) {
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	var declared desktopDeclarationWire
	err := readDesktopResult(receipt, &declared)
	if err == nil {
		err = desktopStageReceiptValid(declared.desktopStageWire, desktopDeclaredPrefix, "not a Desktop declaration result")
	}
	if err != nil {
		return result{}, fmt.Errorf("declaration result: %w", err)
	}
	// The shared check accepted only an explicit vX.Y.Z tag.
	tag := declared.Tag
	name := desktopDeclarationName(tag)
	if !slices.Equal(slices.Collect(maps.Keys(declared.DesktopDeclarationSHA256)), []string{name}) || !desktopHexDigest(declared.DesktopDeclarationSHA256[name]) {
		return result{}, fmt.Errorf("declaration result: expected only the %s SHA-256 as 64 lowercase hex characters", name)
	}
	root, err := desktopOpenStaging(staging)
	if err != nil {
		return result{Tag: tag}, err
	}
	defer root.Close()
	archive := desktopLauncherArchiveName(tag)
	if err := desktopNameFree(root, archive); err != nil {
		return result{Tag: tag}, err
	}
	// The declaration must be the file the result names and exactly what
	// --desktop-declaration composes from the same values.
	in, err := root.OpenFile(name, desktopOpenFlags, 0)
	if err != nil {
		return result{Tag: tag}, fmt.Errorf("declaration: %w", err)
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return result{Tag: tag}, errors.New("declaration: not a regular file")
	}
	declaration, err := io.ReadAll(io.LimitReader(in, desktopDeclarationMaxBytes+1))
	if err != nil {
		return result{Tag: tag}, fmt.Errorf("declaration: %w", err)
	}
	sum := declared.DesktopDeclarationSHA256[name]
	want := desktopDeclaration(tag, declared.DesktopZipSHA256[desktopZipName(tag)], declared.DesktopCLISHA256)
	if desktopSHA256(declaration) != sum || string(declaration) != want {
		return result{Tag: tag}, fmt.Errorf("%s differs from the declaration the result describes", name)
	}
	payload, err := desktopLauncherArchive(tag, declaration, sum)
	if err != nil {
		return result{Tag: tag}, err
	}
	archiveSum, err := desktopPublish(ctx, root, bytes.NewReader(payload), archive)
	if err != nil {
		return result{Tag: tag}, err
	}
	return result{
		Status: resultSuccess, Tag: tag, Archives: declared.Archives, ArchiveSHA256: declared.ArchiveSHA256,
		DesktopZipSHA256: declared.DesktopZipSHA256, DesktopCLISHA256: declared.DesktopCLISHA256,
		DesktopDeclarationSHA256: declared.DesktopDeclarationSHA256,
		DesktopLauncherSHA256:    map[string]string{archive: archiveSum},
		Desktop:                  desktopLaunchedPrefix + " sign it as Packslip project " + desktopLauncherProject + " before publication",
	}, nil
}

func desktopLauncherArchiveName(tag string) string {
	return "kagikae-desktop_" + tag[1:] + "_darwin_arm64.tar.gz"
}

// desktopLauncherArchive packs the launcher script beside the declaration
// whose SHA-256 it pins. The same inputs give the same bytes: fixed times,
// owners and modes, and a gzip header without name or time.
func desktopLauncherArchive(tag string, declaration []byte, sum string) ([]byte, error) {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	tw := tar.NewWriter(z)
	for _, f := range []struct {
		name string
		mode int64
		data []byte
	}{
		{desktopLauncherBin, 0o755, []byte(desktopLauncherScript(tag, sum))},
		{desktopDeclarationName(tag), 0o644, declaration},
	} {
		header := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// desktopLauncherScript renders the launcher from validated values only. It
// resolves its own links to find the adjacent declaration, copies it into a
// new private directory, named by its physical path so that a relative TMPDIR
// still names it after the cd, and checks the copy against the pinned SHA-256
// before any mise command reads it. The inner mise also gets that directory as
// TMPDIR: a relative caller TMPDIR would name another place after the cd.
// Only the inner mise gets the measured fixed-file combination, run from that
// directory: the copy as the global configuration,
// a nonexistent system configuration and the directory as the ceiling. HOME
// and the XDG roots stay the user's.
func desktopLauncherScript(tag, sum string) string {
	return fmt.Sprintf(`#!/bin/sh
# kagikae Desktop %[1]s installer, composed by releaseverify --desktop-launcher.
# It lets mise read only a private copy of the adjacent %[2]s
# whose SHA-256 matches the value below.
set -eu
self=$0
hops=0
while [ -L "$self" ]; do
  hops=$((hops + 1))
  if [ "$hops" -gt 16 ]; then
    echo "%[4]s: too many symbolic links to $0" >&2
    exit 1
  fi
  link=$(/usr/bin/readlink "$self")
  case $link in
  /*) self=$link ;;
  *) case $self in */*) self=${self%%/*}/$link ;; *) self=$link ;; esac ;;
  esac
done
case $self in */*) dir=${self%%/*} ;; *) dir=. ;; esac
work=
trap '[ -z "$work" ] || /bin/rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
work=$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/kagikae-desktop.XXXXXX")
copy=$dir/%[2]s
case $copy in /*) ;; *) copy=$(pwd)/$copy ;; esac
cd "$work"
work=$(pwd -P)
config=$work/%[2]s
(umask 077 && /bin/cp "$copy" "$config")
sum=$(/usr/bin/shasum -a 256 < "$config")
if [ "${sum%%%% *}" != "%[3]s" ]; then
  echo "%[4]s: %[2]s differs from the pinned SHA-256; mise did not read it" >&2
  exit 1
fi
TMPDIR=$work MISE_GLOBAL_CONFIG_FILE=$config MISE_SYSTEM_CONFIG_FILE=$work/no-system-config.toml MISE_CEILING_PATHS=$work mise run install
`, tag[1:], desktopDeclarationName(tag), sum, desktopLauncherBin)
}
