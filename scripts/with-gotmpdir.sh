#!/usr/bin/env bash
set -e

stable=false
if [ "${1:-}" = --stable ]; then
  stable=true
  shift
fi
if [ "$#" -eq 0 ]; then
  printf 'usage: with-gotmpdir.sh [--stable] <command> [args...]\n' >&2
  exit 2
fi

gotmp=
task_group=

cleanup() {
  trap '' TERM INT HUP
  if [ -n "$gotmp" ]; then
    # A test that leaves a directory unwritable would otherwise survive the removal.
    # (Not scripts/tmpwork.sh's tmpwork_rm: this wrapper has to stay standalone.)
    rm -rf -- "$gotmp" 2>/dev/null || {
      chmod -R u+rwx -- "$gotmp" 2>/dev/null || true
      rm -rf -- "$gotmp"
    }
  fi
}

stop() {
  trap '' TERM INT HUP
  # $! is empty until the command starts.
  local child=$!
  if [ -n "$child" ]; then
    local group=${task_group:-$child}
    kill -s TERM -- "-$group" 2>/dev/null || kill -s TERM "$child" 2>/dev/null || true
    kill -s CONT -- "-$group" 2>/dev/null || true
    wait "$child" 2>/dev/null || true
  fi
  exit "$1"
}

trap cleanup EXIT
trap 'stop 143' TERM
trap 'stop 130' INT
trap 'stop 129' HUP

parent=$(CDPATH='' cd -P -- "${GOTMPDIR:-${TMPDIR:-/tmp}}" && pwd -P)
workdir=$(pwd -P)
gotmp=$(
  trap '' TERM INT HUP
  if "$stable"; then
    # Go caches a t.TempDir result against the GOTMPDIR read by the test.
    key=$(printf '%s\n' "$workdir" "$@" | cksum)
    candidate="${parent%/}/kae-gotmp.${key%% *}.stable"
    if mkdir -m 700 -- "$candidate" 2>/dev/null; then
      printf '%s\n' "$candidate"
      exit 0
    fi
  fi
  mktemp -d "${parent%/}/kae-gotmp.XXXXXX"
)
export GOTMPDIR="$gotmp"

# Keep the group mise can kill on timeout. With a shared caller group, create a
# private group so forwarding reaches only the task and its descendants.
if kill -s 0 -- "-$$" 2>/dev/null; then
  task_group=$$
else
  set -m
fi

# Bash defers traps during a foreground command and may redirect an async
# command's stdin to /dev/null. Wait explicitly and pass stdin through.
if ! { exec 3<&0; } 2>/dev/null; then
  exec 3</dev/null
fi
"$@" <&3 3<&- &
set +m
status=0
wait "$!" || status=$?
exit "$status"
