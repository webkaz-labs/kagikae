# shellcheck shell=bash
# Owned scratch directory for a script that builds fixtures. Source it, then:
#
#   . "$(dirname "$0")/tmpwork.sh"
#   tmpwork_init kae-<script-name>     # sets $work, a fresh directory
#
# The directory is removed on success, failure and HUP/INT/TERM. It lives under
# GOTMPDIR when a caller such as scripts/with-gotmpdir.sh owns one (so that wrapper
# also reclaims it if this script is killed outright), else under TMPDIR, and its
# name starts with the given prefix so a leftover is attributable to its script
# instead of being an anonymous tmp.XXXXXXXXXX. SIGKILL cannot be handled by any
# script; scripts/tmpwork-selftest.sh pins everything that can.
#
# What SIGKILL leaves behind is reclaimed by the next tmpwork_init that looks at the same
# parent. Each directory holds .tmpwork-owner: the owner's pid and its start time (a pid
# alone is reused). tmpwork_sweep removes a `kae-*` directory there only when that record
# parses and no process with that pid and start time exists. It skips symlinks, directories
# without a readable record (a record is written right after mktemp, atomically) and every directory
# when `ps` cannot report a start time, so anything it cannot prove abandoned stays. A
# directory made by scripts/with-gotmpdir.sh has no record and is never swept. Names given to
# tmpwork_init must therefore start with `kae-`.
#
# Callers own no other EXIT/HUP/INT/TERM trap: tmpwork_init replaces them, and a trap set
# after it replaces these.
#
# Removal retries after restoring owner permissions: a fixture that deliberately makes a
# directory unreadable and is interrupted before it restores the mode would otherwise make
# `rm -rf` fail and leave the whole copy behind. The chmod pass is only paid on failure.
# `tmpwork_rm <dir>...` is that removal, for a script that discards a directory early.

tmpwork_rm() {
  local d
  for d in "$@"; do
    rm -rf -- "$d" 2>/dev/null && continue
    chmod -R u+rwx -- "$d" 2>/dev/null || true
    rm -rf -- "$d"
  done
}

# tmpwork_start_time <pid>: the process's start time, empty when it does not exist or ps cannot
# say. TZ is fixed because the sweeper may run under another TZ than the owner did.
tmpwork_start_time() {
  TZ=UTC LC_ALL=C ps -o lstart= -p "$1" 2>/dev/null | awk '{$1 = $1; print}' || true
}

# tmpwork_write_owner <dir> <pid>: record the owner. Written aside and renamed so a sweeper
# never reads half a record.
tmpwork_write_owner() {
  local started
  started=$(tmpwork_start_time "$2")
  [ -n "$started" ] || return 0
  printf '%s\n%s\n' "$2" "$started" > "$1/.tmpwork-owner.new" &&
    mv -f -- "$1/.tmpwork-owner.new" "$1/.tmpwork-owner"
}

# tmpwork_sweep <parent>: remove abandoned kae-* directories directly under parent.
tmpwork_sweep() {
  local d pid started
  [ -n "$(tmpwork_start_time "$$")" ] || return 0
  for d in "$1"/kae-*; do
    [ -d "$d" ] && [ ! -L "$d" ] || continue
    { read -r pid && read -r started; } < "$d/.tmpwork-owner" 2>/dev/null || continue
    case $pid in '' | *[!0-9]*) continue ;; esac
    [ -n "$started" ] || continue
    [ "$(tmpwork_start_time "$pid")" = "$started" ] && continue
    tmpwork_rm "$d" || true
  done
  return 0
}

tmpwork_cleanup() {
  trap '' HUP INT TERM
  if [ -n "${work:-}" ]; then
    tmpwork_rm "$work"
  fi
}

tmpwork_init() {
  local parent
  case $1 in kae-*) ;; *) return 2 ;; esac
  parent=$(CDPATH='' cd -P -- "${GOTMPDIR:-${TMPDIR:-/tmp}}" && pwd -P) || return 2
  tmpwork_sweep "$parent"
  work=$(mktemp -d "${parent%/}/$1.XXXXXXXX") || return 2
  # Bash defers a trapped signal until the foreground child ends, then exits with the
  # status below. Without these traps bash carries on after a foreground child that handled
  # the signal and exited normally (scripts/tmpwork-selftest.sh, "SIGINT behind a foreground
  # child", fails without the INT trap).
  trap tmpwork_cleanup EXIT
  tmpwork_write_owner "$work" "$$"
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
}
