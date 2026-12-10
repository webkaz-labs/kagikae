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

tmpwork_cleanup() {
  trap '' HUP INT TERM
  if [ -n "${work:-}" ]; then
    tmpwork_rm "$work"
  fi
}

tmpwork_init() {
  local parent
  parent=$(CDPATH='' cd -P -- "${GOTMPDIR:-${TMPDIR:-/tmp}}" && pwd -P) || return 2
  work=$(mktemp -d "${parent%/}/$1.XXXXXXXX") || return 2
  # Bash defers a trapped signal until the foreground child ends, then exits with the
  # status below. Newer bash, without these traps, carries on after a foreground child that
  # handled the signal and exited normally (scripts/tmpwork-selftest.sh, "SIGINT behind a
  # foreground child"); bash 3.2 ends either way.
  trap tmpwork_cleanup EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
}
