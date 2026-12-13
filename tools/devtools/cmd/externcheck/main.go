// Command externcheck verifies a bundled extern tree against its MANIFEST.json
// and scans it for material that must not be distributed.
//
//	externcheck [-require] DIR
//
// The manifest format is dotfiles' tools/extern/README.md § Manifest, and the
// verification follows that section's checking paragraph; this command reads only
// DIR and never the private source. docs/VALIDATION.md § Bundled extern tree check
// is the contract: what each check refuses, what the scan matches and what a clean
// run does not prove.
//
// An absent DIR prints a line beginning "externcheck: SKIPPED" and exits 0 unless
// -require is given, so a gate can run before the bundle exists without reporting
// a verification that did not happen. Any other failure, including a DIR that
// exists but is not a directory, exits 1; usage errors exit 2.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("externcheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	require := flags.Bool("require", false, "fail when DIR is absent instead of reporting a skip")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: externcheck [-require] DIR")
		return 2
	}
	root := flags.Arg(0)

	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		if *require {
			fmt.Fprintf(stderr, "externcheck: %s is absent and -require was given\n", root)
			return 1
		}
		fmt.Fprintf(stdout, "externcheck: SKIPPED: %s is absent; no manifest, file or scan check ran\n", root)
		return 0
	}

	failed := false
	m, err := verifyTree(root)
	if err != nil {
		failed = true
		fmt.Fprintf(stderr, "externcheck: %s does not match its %s:\n%v\n", root, manifestName, err)
	} else {
		fmt.Fprintf(stdout, "externcheck: %s matches %s: format %d, %d files, tree_sha256 %s\n",
			root, manifestName, knownFormat, len(m.Files), m.TreeSHA256)
	}

	if checkRoot(root) != nil {
		// verifyTree が既に報告した。directory でない path は走査しない。
		return 1
	}
	scanned, found, err := scanTree(root)
	switch {
	case err != nil:
		failed = true
		fmt.Fprintf(stderr, "externcheck: scan of %s failed: %v\n", root, err)
	case len(found) > 0:
		failed = true
		fmt.Fprintf(stderr, "externcheck: scan of %s has %d findings that must not be distributed (matched text withheld):\n", root, len(found))
		for _, f := range found {
			fmt.Fprintln(stderr, "  "+f.String())
		}
	default:
		fmt.Fprintf(stdout, "externcheck: scan of %s found nothing in %d files\n", root, scanned)
	}
	if failed {
		return 1
	}
	return 0
}
