#!/usr/bin/env bash
# Vet, test and build the separate Desktop module, which the root ./... skips
# (docs/VALIDATION.md § Standard Suite). Run it through mise run desktop-check,
# which supplies the scratch GOTMPDIR.
#
# The tests run with a scratch HOME, a PATH holding only the system directories,
# and a `security` that refuses and records its call, so a test that misses a stub
# reaches neither the installed kae nor the keychain.
set -eu

: "${GOTMPDIR:?run it through mise run desktop-check}"
repo=$(CDPATH='' cd -P -- "$(dirname -- "$0")/.." && pwd -P)
go="$(go env GOROOT)/bin/go"
# Resolved before HOME moves, so the shared caches and Go settings stay in use.
GOCACHE=$("$go" env GOCACHE)
GOMODCACHE=$("$go" env GOMODCACHE)
GOPATH=$("$go" env GOPATH)
GOENV=$("$go" env GOENV)

# Fixed names under the stable GOTMPDIR, so Go can reuse cached test results.
scratch="$GOTMPDIR/desktop"
log="$scratch/security-calls"
mkdir -p "$scratch/home" "$scratch/bin"
rm -f -- "$log"
cat >"$scratch/bin/security" <<EOF
#!/bin/sh
echo "security \$1" >>'$log'
echo "security shim: unstubbed security call refused" >&2
exit 1
EOF
chmod +x "$scratch/bin/security"

export GOCACHE GOMODCACHE GOPATH GOENV
export HOME="$scratch/home" PATH="$scratch/bin:${go%/go}:/usr/bin:/bin"
export TZ=UTC LC_ALL=C.UTF-8 GOFLAGS=-mod=readonly
unset CODEX_HOME CLAUDE_CONFIG_DIR XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME XDG_RUNTIME_DIR

cd "$repo/desktop"
"$go" vet ./...
"$go" build ./...
status=0
# The tests are admitted on macOS only, as in .github/workflows/platforms.yml.
if [ "$(uname -s)" = Darwin ]; then
  # The tests read the CLI's report schema from outside their module, where Go's
  # test cache does not look. Its checksum in an unused linker variable changes
  # the test binaries, so a changed schema runs them again; -trimpath would leave
  # the flag out of them. Add any other input from outside the module here too.
  schema=$(cksum <"$repo/internal/reportschema/kae-1.json")
  "$go" test -ldflags="-X 'main.kaeReportSchema=$schema'" ./... || status=$?
else
  printf 'desktop check: tests run on macOS only\n'
fi

if [ -s "$log" ]; then
  printf 'desktop check: tests invoked security:\n' >&2
  sort "$log" | uniq -c >&2
  # A test that ignored the refusal passed, and Go would answer the next run from
  # its cache without the call.
  "$go" clean -testcache
  exit 1
fi
exit "$status"
