package cmd

import (
	"errors"
	"flag"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
)

// registerInstallFlags registers the flags of the hidden `kae __install`.
func registerInstallFlags(fs *flag.FlagSet, destination, sourceKind, expectedVersion, expectedSHA256 *string) {
	fs.StringVar(destination, "destination", "", "absolute direct executable destination")
	fs.StringVar(sourceKind, "source-kind", "", "release or local_build")
	fs.StringVar(expectedVersion, "expected-version", "", "required release version")
	fs.StringVar(expectedSHA256, "expected-sha256", "", "stable placement: required staged SHA-256; replaces only an empty or receipt-owned destination")
}

// cmdInstall is the staged binary's hidden installer seam. Release transport and
// checksums are verified by the invoking installer before this binary is run.
func cmdInstall(args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args, "--destination", "--source-kind", "--expected-version", "--expected-sha256")
	var destination, sourceKind, expectedVersion, expectedSHA256 string
	var parsed *flag.FlagSet
	opts, ok := parseCommon("__install", flags, false, func(fs *flag.FlagSet) {
		registerInstallFlags(fs, &destination, &sourceKind, &expectedVersion, &expectedSHA256)
		parsed = fs
	})
	if !ok || parsed.NArg() != 0 || len(positionals) != 0 || !opts.Yes || !filepath.IsAbs(destination) {
		return usageError("__install requires --yes --destination <absolute path> --source-kind <release|local_build>")
	}
	if sourceKind == constants.InstallSourceRelease && expectedVersion != toolVersion {
		return finish(opts, errf(constants.ExitUnsafeRefused, "staged binary version differs from requested release"))
	}
	if sourceKind != constants.InstallSourceRelease && sourceKind != constants.InstallSourceLocal {
		return usageError("unsupported installation source")
	}
	source, err := os.Executable()
	if err != nil {
		return finish(opts, err)
	}
	app := newApp(opts.ConfigPath)
	stable := false
	parsed.Visit(func(f *flag.Flag) {
		if f.Name == "expected-sha256" {
			stable = true
		}
	})
	var r installation.Receipt
	if stable {
		r, err = installation.InstallExpected(app.Paths.InstallationsDir(), source, destination, toolVersion, sourceKind, expectedSHA256)
	} else {
		r, err = installation.Install(app.Paths.InstallationsDir(), source, destination, toolVersion, sourceKind)
	}
	switch {
	case errors.Is(err, installation.ErrDestinationNotOwned):
		err = errf(constants.ExitUnsafeRefused, "stable placement refused: the destination is neither empty nor owned by a matching installation receipt")
	case errors.Is(err, installation.ErrExpectedDigest):
		err = errf(constants.ExitUnsafeRefused, "stable placement refused: the staged binary differs from --expected-sha256")
	case errors.Is(err, installation.ErrUnsafe):
		err = errf(constants.ExitUnsafeRefused, "direct installation ownership could not be verified")
	}
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(r)
	}
	if stable {
		reportf("Installed kae %s to %s; bytes matched --expected-sha256 (removal receipt recorded)", toolVersion, app.displayPath(destination))
		return constants.ExitOK
	}
	reportf("Installed kae %s to %s (removal receipt recorded)", toolVersion, app.displayPath(destination))
	return constants.ExitOK
}
