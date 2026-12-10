#!/usr/bin/env bash
set -e

GOTMPDIR=$(go env GOTMPDIR)
export GOTMPDIR

exec /usr/bin/time -p bash scripts/with-gotmpdir.sh --stable bash -ec '
  go build -trimpath -o "$GOTMPDIR/testshard" ./scripts/testshard
  exec "$GOTMPDIR/testshard" "$@"
' test-shards "$@"
