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
empty_file() { [ ! -s "$1" ]; }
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
if [ -n "${TMPWORK_PROC:-}" ]; then
  # A fake /proc: this child's own entry, so that it has a stamp to record.
  mkdir -p "$TMPWORK_PROC/$$" || exit 2
  printf '%s (child) S %s 777 0 0\n' "$$" "$TMPWORK_FILL" > "$TMPWORK_PROC/$$/stat"
fi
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
  # ok, fail and readonly (which turns into fail) exit and remove the directory right after
  # announcing: nothing to read.
  case $mode in ok | fail | readonly) ;; *) verdict "$name: directory records its owner" test -s "$dir/.tmpwork-owner" ;; esac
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
# else; the helper only ever reads their pids. A record is (pid, stamp); stamps are built with
# the helper's own tmpwork_stamp so the cases hold on whichever host kind runs them.
sweep=
newsweep() { sweep=$work/sweep.$1; mkdir "$sweep"; }
mkrecord() { # mkrecord <dirname> <pid> <stamp>
  mkdir -p "$sweep/$1/sub"; : > "$sweep/$1/sub/file"
  printf '%s\n%s\n' "$2" "$3" > "$sweep/$1/.tmpwork-owner"
}
sweep_child() { TMPDIR="$sweep" bash "$work/child.sh" ok; }
kids=
reap() { [ -z "$kids" ] || { kill -s KILL $kids 2>/dev/null; wait $kids 2>/dev/null; }; }
trap 'reap; tmpwork_cleanup' EXIT
sleep 60 & live_pid=$!; kids="$kids $live_pid"
sleep 60 & dead_pid=$!
live_stamp=$(tmpwork_stamp "$live_pid")
dead_stamp=$(tmpwork_stamp "$dead_pid")
kill -s KILL "$dead_pid"; wait "$dead_pid" 2>/dev/null
case $live_stamp in
  linux*) reused_stamp="${live_stamp% *} 1" ;;
  *) reused_stamp='lstart Thu Jan  1 00:00:00 1970' ;;
esac
verdict 'sweep: the fixture processes have stamps' test -n "$live_stamp" -a -n "$dead_stamp"
mkdir "$work/outside" "$work/linktarget"; : > "$work/outside/keep"; : > "$work/linktarget/keep"

newsweep main
mkrecord kae-dead.AAAAAAAA "$dead_pid" "$dead_stamp"
chmod 555 "$sweep/kae-dead.AAAAAAAA/sub"            # rm -rf alone cannot remove it
ln -s "$work/outside" "$sweep/kae-dead.AAAAAAAA/escape"   # must not be followed
mkrecord kae-alive.BBBBBBBB "$live_pid" "$live_stamp"
mkrecord kae-reused.CCCCCCCC "$live_pid" "$reused_stamp"   # live pid, other start
mkrecord other-dead.DDDDDDDD "$dead_pid" "$dead_stamp"
mkdir "$sweep/kae-norecord.EEEEEEEE"
printf '%s\n%s\n' "$dead_pid" "$dead_stamp" > "$work/linktarget/.tmpwork-owner"
ln -s "$work/linktarget" "$sweep/kae-link.FFFFFFFF"
mkrecord kae-badpid.GGGGGGGG abc "$dead_stamp"
mkrecord kae-blank.HHHHHHHH "$live_pid" ''
# macOS ps prints nothing when any pid is this large, and bash complains about one this long.
# Written in the ps form so that every host keeps them (a /proc host judges its own kind only).
mkrecord kae-bigpid.IIIIIIII 999999 'lstart Thu Jan  1 00:00:00 2000'
mkrecord kae-hugepid.KKKKKKKK 9999999999999999999999999 'lstart Thu Jan  1 00:00:00 2000'
mkrecord kae-oldform.JJJJJJJJ "$dead_pid" 'Thu Dec 10 19:27:17 2026'   # no kind: not ours to judge
sweep_child 2> "$work/sweep.err"
verdict 'sweep: a directory whose owner is gone is removed (unwritable subtree, symlink not followed)' gone "$sweep/kae-dead.AAAAAAAA"
verdict 'sweep: the symlink target inside it survives' test -e "$work/outside/keep"
verdict 'sweep: a directory whose owner is alive stays' test -d "$sweep/kae-alive.BBBBBBBB"
verdict 'sweep: a reused pid (other start) does not keep a directory' gone "$sweep/kae-reused.CCCCCCCC"
verdict 'sweep: another prefix stays' test -d "$sweep/other-dead.DDDDDDDD"
verdict 'sweep: a directory without a record stays' test -d "$sweep/kae-norecord.EEEEEEEE"
verdict 'sweep: a symlink to a directory is not followed' test -e "$work/linktarget/keep"
verdict 'sweep: the symlink itself stays' test -L "$sweep/kae-link.FFFFFFFF"
verdict 'sweep: a record whose pid is not a number stays' test -d "$sweep/kae-badpid.GGGGGGGG"
verdict 'sweep: a record with a blank stamp stays' test -d "$sweep/kae-blank.HHHHHHHH"
verdict 'sweep: a record with no kind stays' test -d "$sweep/kae-oldform.JJJJJJJJ"
verdict 'sweep: a pid too large for ps neither goes nor blocks the others' test -d "$sweep/kae-bigpid.IIIIIIII"
verdict 'sweep: a pid too long for a number stays' test -d "$sweep/kae-hugepid.KKKKKKKK"
verdict 'sweep: says nothing on stderr (records are missing mid-creation)' empty_file "$work/sweep.err"

# A ps that fails proves nothing about anyone: every directory stays.
newsweep psfail
mkdir "$work/stubbin"; printf '#!/bin/sh\nexit 1\n' > "$work/stubbin/ps"; chmod +x "$work/stubbin/ps"
mkrecord kae-dead.AAAAAAAA "$dead_pid" 'lstart Thu Jan  1 00:00:00 2000'
PATH="$work/stubbin:$PATH" sweep_child
verdict 'sweep: a failing ps keeps a directory whose owner is gone' test -d "$sweep/kae-dead.AAAAAAAA"

# A directory whose record appears while ps runs is not in ps's answer: its live owner must
# not be called gone. The stub's first ps call plays that creator, then runs the real ps.
newsweep late
mkdir "$work/latebin"
cat > "$work/latebin/ps" <<'STUB'
#!/bin/sh
if [ ! -e "$LATE_DONE" ]; then
  : > "$LATE_DONE"
  mkdir "$LATE_DIR"
  printf '%s\n%s\n' "$LATE_PID" "$LATE_STAMP" > "$LATE_DIR/.tmpwork-owner"
fi
exec "$REAL_PS" "$@"
STUB
chmod +x "$work/latebin/ps"
real_ps=$(command -v ps)
PATH="$work/latebin:$PATH" REAL_PS=$real_ps LATE_DONE="$work/late.done" LATE_DIR="$sweep/kae-late.LLLLLLLL" \
  LATE_PID=$live_pid LATE_STAMP=$live_stamp sweep_child
# A /proc host never runs ps, so the stub never fires there and nothing is at stake.
verdict 'sweep: a directory whose record appears during ps stays' sh -c '[ ! -e "$1" ] || [ -d "$2" ]' _ "$work/late.done" "$sweep/kae-late.LLLLLLLL"

# The same live owner seen from another TZ and locale is still the same process.
newsweep tz
mkrecord kae-alive.BBBBBBBB "$live_pid" "$(TZ=Pacific/Auckland LC_ALL=ja_JP.UTF-8 tmpwork_stamp "$live_pid")"
TZ=America/Los_Angeles LC_ALL=ja_JP.UTF-8 sweep_child
verdict 'sweep: a live owner stays under another TZ and locale' test -d "$sweep/kae-alive.BBBBBBBB"

# The Linux stamp, against a fake /proc so it runs on any host. Field 22 follows a command
# name that holds a space and a parenthesis.
newsweep linux
export TMPWORK_PROC="$work/proc" TMPWORK_FILL='0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0'
mkdir -p "$TMPWORK_PROC/sys/kernel/random" "$TMPWORK_PROC/$live_pid"
printf 'boot-1\n' > "$TMPWORK_PROC/sys/kernel/random/boot_id"
printf '%s (a b) c) S %s 222 0 0\n' "$live_pid" "$TMPWORK_FILL" > "$TMPWORK_PROC/$live_pid/stat"
mkrecord kae-alive.BBBBBBBB "$live_pid" 'linux boot-1 222'
mkrecord kae-ticks.CCCCCCCC "$live_pid" 'linux boot-1 223'
mkrecord kae-boot.DDDDDDDD "$live_pid" 'linux boot-0 222'
mkrecord kae-dead.AAAAAAAA "$dead_pid" 'linux boot-1 222'
mkrecord kae-lstart.EEEEEEEE "$dead_pid" 'lstart Thu Jan  1 00:00:00 2000'
mkrecord kae-badpid.FFFFFFFF abc 'linux boot-1 222'
mkrecord kae-bigpid.GGGGGGGG 999999 'lstart Thu Jan  1 00:00:00 2000'
# An entry that is there but cannot be read, or whose name breaks the line, proves nothing.
mkdir "$TMPWORK_PROC/424242" "$TMPWORK_PROC/424243"
printf '424242 (a) S %s 222 0 0\n' "$TMPWORK_FILL" > "$TMPWORK_PROC/424242/stat"; chmod 000 "$TMPWORK_PROC/424242/stat"
printf '424243 (a\nb) S %s 222 0 0\n' "$TMPWORK_FILL" > "$TMPWORK_PROC/424243/stat"
mkrecord kae-noread.HHHHHHHH 424242 'linux boot-1 222'
mkrecord kae-newline.IIIIIIII 424243 'linux boot-1 222'
sweep_child
unset TMPWORK_PROC TMPWORK_FILL
verdict 'sweep (/proc): the same ticks stay' test -d "$sweep/kae-alive.BBBBBBBB"
verdict 'sweep (/proc): other ticks of a live pid go' gone "$sweep/kae-ticks.CCCCCCCC"
verdict 'sweep (/proc): another boot goes' gone "$sweep/kae-boot.DDDDDDDD"
verdict 'sweep (/proc): a missing pid goes' gone "$sweep/kae-dead.AAAAAAAA"
verdict 'sweep (/proc): a ps-form record stays' test -d "$sweep/kae-lstart.EEEEEEEE"
verdict 'sweep (/proc): a ps-form record with a big pid stays' test -d "$sweep/kae-bigpid.GGGGGGGG"
verdict 'sweep (/proc): a record whose pid is not a number stays' test -d "$sweep/kae-badpid.FFFFFFFF"
verdict 'sweep (/proc): an unreadable stat stays' test -d "$sweep/kae-noread.HHHHHHHH"
verdict 'sweep (/proc): a stat whose command name has a newline stays' test -d "$sweep/kae-newline.IIIIIIII"
reap; kids=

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
