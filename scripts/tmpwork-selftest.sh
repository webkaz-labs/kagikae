#!/usr/bin/env bash
# Check that scripts/tmpwork.sh and scripts/with-gotmpdir.sh leave no directory behind when
# the script that owns it succeeds, fails or is interrupted. Run from the repository root, or
# via `mise run tmpwork-selftest` (which `mise run check` includes).
#
# What each case would catch, since a green case that cannot go red is worth nothing:
#   * the unwritable-subtree cases (helper and wrapper): rm -rf alone fails on them, so they
#     fail without the chmod retry. This is the leak that actually occurred.
#   * "SIGINT behind a foreground child": fails without the helper's INT trap, under bash 3.2
#     (measured) as well as newer bash: the script would carry on after a child that handled
#     ^C and exited 0.
#   * the GOTMPDIR case: fails if the helper stops preferring a caller-owned GOTMPDIR.
#   * the plain signal cases and the docs-selftest interruptions are guards under macOS's bash
#     3.2: it already runs an EXIT trap when a signal kills it, so they stay green on the older
#     code too (not checked under a newer bash).
#     They pin that, and the interruption cases fail if the signal never reached the run.
# SIGKILL is out of reach of any script and is not tested.
#
# Signals are delivered after a rendezvous over FIFOs, not after a delay: the child announces
# its directory only once it exists, and then sleeps in short steps that only the signal (or a
# bounded count) can end. Every wait has an upper bound so a broken child fails instead of hanging.

set -u
# Job control: a background job of a non-interactive shell starts with SIGINT ignored, and a
# signal ignored at entry cannot be trapped, so without it the SIGINT cases would test nothing.
set -m
# A caller-owned GOTMPDIR would take over the helper's choice of parent below.
unset GOTMPDIR

cd "$(dirname "$0")/.." || exit 2
root=$(pwd -P)
. "$root/scripts/tmpwork.sh"
tmpwork_init kae-tmpwork-selftest || exit 2
failures=0
readonly WAIT=30   # seconds any single wait may take before the case fails

verdict() { # verdict <name> <command...>: ok when the command succeeds
  local name=$1
  shift
  if "$@"; then printf 'ok    %s [%ss]\n' "$name" "$SECONDS"; else printf 'FAIL  %s [%ss]\n' "$name" "$SECONDS"; failures=$((failures + 1)); fi
}
gone() { [ ! -e "$1" ]; }
empty_dir() { [ -z "$(ls -A "$1")" ]; }
status_is() { [ "$1" -eq "$2" ]; }
under() { case $1 in "$2"/*) return 0 ;; esac; return 1; }

mkfifo "$work/ready" || exit 2
# Read-write opens never block on the other end, so a child that dies early cannot wedge us.
exec 3<> "$work/ready"
export TMPWORK_HELPER="$root/scripts/tmpwork.sh" TMPWORK_READY="$work/ready" TMPWORK_WAIT=$WAIT
mkdir "$work/parent" "$work/gotmp" || exit 2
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
announce() { printf '%s\n' "$work" >> "$TMPWORK_READY"; }
case $mode in
  ok) announce; exit 0 ;;
  fail) announce; exit 3 ;;
  hold)
    announce
    # Short sleeps, not a blocking read: bash 3.2 can sit in `read -t` until it times out
    # with a trapped signal pending, and a trapped signal runs between two sleeps.
    while [ "$SECONDS" -lt "$TMPWORK_WAIT" ]; do sleep 0.05; done
    exit 0 ;;
  foreground)
    # A foreground child that handles SIGINT itself and exits 0, as an interactive tool does
    # on ^C: bash would carry on after it, so only the helper's trap makes the script
    # end. The child announces only once its trap is set, and ends within 50 ms of the signal
    # (a read -t would hold a trapped INT until it timed out under bash 3.2).
    bash -c 'trap "exit 0" INT; printf "%s\n" "$1" >> "$TMPWORK_READY"
      while [ "$SECONDS" -lt "$TMPWORK_WAIT" ]; do sleep 0.05; done' _ "$work"
    exit 0 ;;
esac
CHILD

# await_line <name>: the announced directory, or a FAIL when nothing arrives within WAIT.
announced=
await_line() {
  announced=
  if ! read -r -t "$WAIT" -u 3 announced; then
    verdict "$1: the child announced its directory" false
    return 1
  fi
}

# run_child <name> <mode> <signal|-> <expected status> [GOTMPDIR for the child]
run_child() {
  local name=$1 mode=$2 sig=$3 want=$4 gotmp=${5:-} dir rc parent
  parent=$work/parent; [ -n "$gotmp" ] && parent=$gotmp
  TMPDIR="$work/parent" GOTMPDIR="$gotmp" bash "$work/child.sh" "$mode" &
  local pid=$!
  if ! await_line "$name"; then kill -s KILL "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; return; fi
  dir=$announced
  verdict "$name: directory is under the expected parent" under "$dir" "$parent"
  # ok and fail modes exit (and remove the directory) right after announcing: nothing to read.
  case $mode in ok | fail) ;; *) verdict "$name: directory records its owner" test -s "$dir/.tmpwork-owner" ;; esac
  if [ "$mode" = foreground ]; then
    # Like ^C, the signal goes to the whole process group (the job's pid, under job control).
    kill -s "$sig" -- "-$pid"
  elif [ "$sig" != - ]; then
    kill -s "$sig" "$pid"
  fi
  wait "$pid"; rc=$?
  verdict "$name: exit status $want (got $rc)" status_is "$rc" "$want"
  verdict "$name: directory is gone" gone "$dir"
}
run_child 'success' ok - 0
run_child 'failure' fail - 3
run_child 'failure with an unwritable subdirectory' readonly - 3
run_child 'SIGTERM' hold TERM 143
run_child 'SIGINT' hold INT 130
run_child 'SIGHUP' hold HUP 129
run_child 'SIGINT behind a foreground child' foreground INT 130
run_child 'caller-owned GOTMPDIR is preferred' ok - 0 "$work/gotmp"
verdict 'owned parents are empty afterwards' empty_dir "$work/parent"
verdict 'owned GOTMPDIR is empty afterwards' empty_dir "$work/gotmp"

# Reclaiming what SIGKILL left. Owners are this script's own children, killed here and nowhere
# else; the helper only ever reads their pids. A record is (pid, start time).
sweep=$work/sweep
mkdir "$sweep" "$work/outside"
: > "$work/outside/keep"
sleep 60 & live_pid=$!
sleep 60 & dead_pid=$!
dead_started=$(tmpwork_start_time "$dead_pid")
live_started=$(tmpwork_start_time "$live_pid")
kill -s KILL "$dead_pid"; wait "$dead_pid" 2>/dev/null
mkrecord() { # mkrecord <dirname> <pid> <start time>
  mkdir -p "$sweep/$1/sub"; : > "$sweep/$1/sub/file"
  printf '%s\n%s\n' "$2" "$3" > "$sweep/$1/.tmpwork-owner"
}
mkrecord kae-dead.AAAAAAAA "$dead_pid" "$dead_started"
chmod 555 "$sweep/kae-dead.AAAAAAAA/sub"            # rm -rf alone cannot remove it
ln -s "$work/outside" "$sweep/kae-dead.AAAAAAAA/escape"   # must not be followed
mkrecord kae-alive.BBBBBBBB "$live_pid" "$live_started"
mkrecord kae-reused.CCCCCCCC "$live_pid" 'Thu Jan  1 00:00:00 1970'   # live pid, other start
mkrecord other-dead.DDDDDDDD "$dead_pid" "$dead_started"
mkdir "$sweep/kae-norecord.EEEEEEEE"
mkdir "$work/linktarget"; : > "$work/linktarget/keep"
printf '%s\n%s\n' "$dead_pid" "$dead_started" > "$work/linktarget/.tmpwork-owner"
ln -s "$work/linktarget" "$sweep/kae-link.FFFFFFFF"
TMPDIR="$sweep" bash "$work/child.sh" ok
verdict 'sweep: a directory whose owner is gone is removed (unwritable subtree, symlink not followed)' gone "$sweep/kae-dead.AAAAAAAA"
verdict 'sweep: the symlink target inside it survives' test -e "$work/outside/keep"
verdict 'sweep: a directory whose owner is alive stays' test -d "$sweep/kae-alive.BBBBBBBB"
verdict 'sweep: a reused pid (other start time) does not keep a directory' gone "$sweep/kae-reused.CCCCCCCC"
verdict 'sweep: another prefix stays' test -d "$sweep/other-dead.DDDDDDDD"
verdict 'sweep: a directory without a record stays' test -d "$sweep/kae-norecord.EEEEEEEE"
verdict 'sweep: a symlink to a directory is not followed' test -e "$work/linktarget/keep"
verdict 'sweep: the symlink itself stays' test -L "$sweep/kae-link.FFFFFFFF"
kill -s KILL "$live_pid"; wait "$live_pid" 2>/dev/null

# The wrapper owns GOTMPDIR; a read-only tree inside it must not survive the wrapper.
mkdir "$work/wrapped"
TMPDIR="$work/wrapped" bash scripts/with-gotmpdir.sh bash -c '
  mkdir -p "$GOTMPDIR/ro/sub" && : > "$GOTMPDIR/ro/sub/file" && chmod 555 "$GOTMPDIR/ro/sub"'
verdict 'with-gotmpdir.sh removes a tree with an unwritable subdirectory' empty_dir "$work/wrapped"

# The docs selftest copies the tree per case. Interrupt it once its first fixture exists and
# require nothing to remain under the parent it was given. Polling at an interval, bounded.
interrupt_selftest() { # interrupt_selftest <script> <signal> <expected status>
  local script=$1 sig=$2 want=$3 parent rc waited=0 started=false
  parent="$work/$(basename "$script").$sig"
  mkdir "$parent"
  TMPDIR="$parent" bash "$script" > "$parent.out" 2>&1 &
  local pid=$!
  while [ "$waited" -lt $((WAIT * 20)) ]; do
    if [ -n "$(find "$parent" -mindepth 2 -maxdepth 2 ! -name '.tmpwork-owner*' -print -quit 2>/dev/null)" ]; then started=true; break; fi
    kill -s 0 "$pid" 2>/dev/null || break
    sleep 0.05
    waited=$((waited + 1))
  done
  verdict "$(basename "$script") still running when its first fixture appeared" "$started"
  # `started` is true/false, both builtins.
  if "$started"; then kill -s "$sig" "$pid"; else kill -s TERM "$pid" 2>/dev/null; fi
  wait "$pid"; rc=$?
  verdict "$(basename "$script") interrupted by $sig exits $want (got $rc)" status_is "$rc" "$want"
  verdict "$(basename "$script") interrupted by $sig leaves nothing" empty_dir "$parent"
}
interrupt_selftest scripts/check-docs-selftest.sh TERM 143
interrupt_selftest scripts/check-docs-selftest.sh INT 130

if [ "$failures" -gt 0 ]; then
  printf 'tmpwork-selftest: %s case(s) failed\n' "$failures" >&2
  exit 1
fi
printf 'tmpwork-selftest: all cases hold\n'
