// Command externcheck verifies a bundled extern tree against its MANIFEST.json
// and scans it for material that must not be distributed.
//
//	externcheck [-allow-absent] DIR
//
// The manifest format is dotfiles' tools/extern/README.md § Manifest, and the
// verification follows that section's checking paragraph; this command reads only
// DIR and never the private source. It lives in tools/devtools because that format
// is not specific to kae: the product's tree is the DIR argument.
// docs/VALIDATION.md § Bundled extern tree check is the contract: what each check
// refuses, what the scan matches and what a clean run does not prove.
//
// DIR is required. -allow-absent turns an absent DIR into a line on stderr
// beginning "externcheck: SKIPPED" and exit 0. Any failure exits 1, including a
// DIR that exists but is not a directory; usage errors exit 2.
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
	allowAbsent := flags.Bool("allow-absent", false, "report a skip and exit 0 when DIR does not exist")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: externcheck [-allow-absent] DIR")
		return 2
	}
	root := flags.Arg(0)

	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		if *allowAbsent {
			fmt.Fprintf(stderr, "externcheck: SKIPPED: %s is absent; no manifest, file or scan check ran\n", root)
			return 0
		}
		fmt.Fprintf(stderr, "externcheck: %s is absent (pass -allow-absent only before the bundle exists)\n", root)
		return 1
	}

	in, err := inspect(root)
	if err != nil {
		fmt.Fprintf(stderr, "externcheck: %s: %v\n", root, err)
		return 1
	}
	code := 0
	if in.verifyErr != nil {
		code = 1
		fmt.Fprintf(stderr, "externcheck: %s does not match its %s:\n%v\n", root, manifestName, in.verifyErr)
	} else {
		fmt.Fprintf(stdout, "externcheck: %s matches %s: format %d, %d files, tree_sha256 %s\n",
			root, manifestName, knownFormat, len(in.manifest.Files.entries), in.manifest.TreeSHA256)
	}
	if len(in.findings) > 0 {
		code = 1
		fmt.Fprintf(stderr, "externcheck: scan of %s has %d findings that must not be distributed (matched text withheld):\n", root, len(in.findings))
		for _, f := range in.findings {
			fmt.Fprintln(stderr, "  "+f.String())
		}
	} else {
		fmt.Fprintf(stdout, "externcheck: scan of %s found nothing in %d files\n", root, in.scanned)
	}
	return code
}
