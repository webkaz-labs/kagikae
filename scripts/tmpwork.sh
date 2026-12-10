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
# Removal restores owner permissions first: a fixture that deliberately makes a
# directory unreadable and is interrupted before it restores the mode would
# otherwise make `rm -rf` fail and leave the whole copy behind.

tmpwork_cleanup() {
  trap '' HUP INT TERM
  if [ -n "${work:-}" ]; then
    chmod -R u+rwx -- "$work" 2>/dev/null || true
    rm -rf -- "$work"
  fi
}

tmpwork_init() {
  local parent
  parent=$(CDPATH='' cd -P -- "${GOTMPDIR:-${TMPDIR:-/tmp}}" && pwd -P) || return 2
  work=$(mktemp -d "${parent%/}/$1.XXXXXXXX") || return 2
  # An explicit exit status turns a signal into a normal exit, which runs the EXIT trap
  # at once instead of after a foreground child that already ignored the signal.
  trap tmpwork_cleanup EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
}
