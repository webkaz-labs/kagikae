#!/usr/bin/env bash
# Check that scripts/tmpwork.sh and scripts/with-gotmpdir.sh leave no directory behind when
# the script that owns it succeeds, fails or is interrupted, and that the two fixture-heavy
# selftests that use the helper do the same when killed mid-run. Run from the repository root,
# or via `mise run tmpwork-selftest` (which `mise run check` includes).
#
# Signals are delivered after a rendezvous over FIFOs, not after a delay: the child announces
# its directory only once it exists, and blocks on a read that only the signal can end.
# SIGKILL is out of reach of any script and is not tested.

set -u
# Job control: a background job of a non-interactive shell starts with SIGINT ignored, and a
# signal ignored at entry cannot be trapped, so without it the SIGINT cases would test nothing.
set -m

cd "$(dirname "$0")/.." || exit 2
root=$(pwd -P)
. "$root/scripts/tmpwork.sh"
tmpwork_init kae-tmpwork-selftest || exit 2
failures=0

verdict() { # verdict <name> <command...>: ok when the command succeeds
  local name=$1
  shift
  if "$@"; then printf 'ok    %s\n' "$name"; else printf 'FAIL  %s\n' "$name"; failures=$((failures + 1)); fi
}
gone() { [ ! -e "$1" ]; }
empty_dir() { [ -z "$(ls -A "$1")" ]; }
status_is() { [ "$1" -eq "$2" ]; }
under() { case $1 in "$2"/*) return 0 ;; esac; return 1; }

mkfifo "$work/ready" "$work/hold" || exit 2
export TMPWORK_HELPER="$root/scripts/tmpwork.sh" TMPWORK_READY="$work/ready" TMPWORK_HOLD="$work/hold"
mkdir "$work/parent" || exit 2
cat > "$work/child.sh" <<'CHILD'
#!/usr/bin/env bash
set -u
. "$TMPWORK_HELPER"
tmpwork_init kae-tmpwork-child || exit 2
mkdir -p "$work/fixture/sub" || exit 2
printf 'x\n' > "$work/fixture/sub/file"
mode=$1
if [ "$mode" = readonly ]; then
  # An interrupt before a fixture restores its mode leaves a tree rm -rf alone cannot remove.
  chmod 555 "$work/fixture/sub"
  mode=fail
fi
printf '%s\n' "$work" > "$TMPWORK_READY"
case $mode in
  ok) exit 0 ;;
  fail) exit 3 ;;
  hold) read -r _ 2>/dev/null < "$TMPWORK_HOLD"; exit 0 ;;
esac
CHILD

# run_child <name> <mode> <signal|-> <expected status>
run_child() {
  local name=$1 mode=$2 sig=$3 want=$4 dir rc
  TMPDIR="$work/parent" bash "$work/child.sh" "$mode" &
  local pid=$!
  read -r dir < "$work/ready"
  verdict "$name: directory is under the owned parent" under "$dir" "$work/parent"
  if [ "$sig" != - ]; then kill -s "$sig" "$pid"; fi
  wait "$pid"; rc=$?
  verdict "$name: exit status $want" status_is "$rc" "$want"
  verdict "$name: directory is gone" gone "$dir"
}
run_child 'success' ok - 0
run_child 'failure' fail - 3
run_child 'failure with an unwritable subdirectory' readonly - 3
run_child 'SIGTERM' hold TERM 143
run_child 'SIGINT' hold INT 130
run_child 'SIGHUP' hold HUP 129
verdict 'owned parent is empty afterwards' empty_dir "$work/parent"

# The wrapper owns GOTMPDIR; a read-only tree inside it must not survive the wrapper.
mkdir "$work/wrapped"
TMPDIR="$work/wrapped" bash scripts/with-gotmpdir.sh bash -c '
  mkdir -p "$GOTMPDIR/ro/sub" && : > "$GOTMPDIR/ro/sub/file" && chmod 555 "$GOTMPDIR/ro/sub"
  printf "%s\n" "$GOTMPDIR" > "$1"' _ "$work/wrapped.path"
verdict 'with-gotmpdir.sh removes a tree with an unwritable subdirectory' empty_dir "$work/wrapped"

# The real leaker: the docs selftest copies the tree per case. Interrupt it once its first
# fixture exists and require nothing to remain under the parent it was given.
interrupt_selftest() { # interrupt_selftest <script> <signal>
  local script=$1 sig=$2 parent rc
  parent="$work/$(basename "$1").$2"
  mkdir "$parent"
  TMPDIR="$parent" bash "$script" > "$parent.out" 2>&1 &
  local pid=$!
  until [ -n "$(find "$parent" -mindepth 2 -maxdepth 2 -print -quit 2>/dev/null)" ]; do
    kill -0 "$pid" 2>/dev/null || break
  done
  kill -s "$sig" "$pid" 2>/dev/null
  wait "$pid"; rc=$?
  verdict "$(basename "$script") interrupted by $sig leaves nothing (status $rc)" empty_dir "$parent"
}
interrupt_selftest scripts/check-docs-selftest.sh TERM
interrupt_selftest scripts/check-docs-selftest.sh INT

if [ "$failures" -gt 0 ]; then
  printf 'tmpwork-selftest: %s case(s) failed\n' "$failures" >&2
  exit 1
fi
printf 'tmpwork-selftest: all cases hold\n'
