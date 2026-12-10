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
# parent. Each directory holds .tmpwork-owner: the owner's pid and a stamp of when that
# process started (a pid alone is reused). The stamp is `linux <boot_id> <ticks>` from
# /proc/<pid>/stat field 22 (unmoved by a clock step) where /proc exists, else
# `lstart <ps lstart>` (macOS). tmpwork_sweep removes a `kae-*` directory there only when
# its record parses, its stamp is of this host's kind, and the process with that pid has no
# row with that stamp. Everything it cannot prove abandoned stays: symlinks, directories
# not owned by the caller, directories without a readable record, records of the other kind,
# and every directory when this process's own stamp cannot be read (ps failed, or has no
# row for the caller). The scan costs one `ps` on macOS and none on Linux. The proof holds
# on one host and one pid namespace: a parent shared with another container, whose
# processes this one cannot see, is not safe to sweep. A directory made by
# scripts/with-gotmpdir.sh has no record and is never swept. Names given to tmpwork_init
# must therefore start with `kae-`. TMPWORK_PROC replaces /proc, for the selftest only.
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

# tmpwork_proc_stamp <pid>: `linux <boot_id> <ticks>`, empty when /proc cannot say.
tmpwork_proc_stamp() {
  local root=${TMPWORK_PROC:-/proc} boot stat rest
  local -a w
  [ -r "$root/sys/kernel/random/boot_id" ] && [ -r "$root/$1/stat" ] || return 0
  read -r boot 2>/dev/null < "$root/sys/kernel/random/boot_id" || return 0
  read -r stat 2>/dev/null < "$root/$1/stat" || return 0
  # The command name may hold spaces and parentheses: the fields restart after the last ") ".
  rest=${stat##*) }
  [ "$rest" != "$stat" ] || return 0
  read -r -a w <<< "$rest"
  case ${w[19]:-} in '' | *[!0-9]*) return 0 ;; esac
  printf 'linux %s %s\n' "$boot" "${w[19]}"
}

# tmpwork_ps_row <table> <pid>: the lstart in a `ps -o pid=,lstart=` table, normalised.
tmpwork_ps_row() {
  local p a b c d e
  while read -r p a b c d e; do
    if [ "$p" = "$2" ]; then
      printf '%s %s %s %s %s\n' "$a" "$b" "$c" "$d" "$e"
      return 0
    fi
  done <<< "$1"
  return 0
}

# tmpwork_stamp <pid>: the stamp of one process on this host; the selftest builds records
# with it. Empty when the process does not exist or cannot be read.
tmpwork_stamp() {
  local row
  if [ -r "${TMPWORK_PROC:-/proc}/sys/kernel/random/boot_id" ]; then
    tmpwork_proc_stamp "$1"
  else
    row=$(tmpwork_ps_row "$(TZ=UTC LC_ALL=C ps -o pid=,lstart= -p "$1" 2>/dev/null)" "$1")
    [ -z "$row" ] || printf 'lstart %s\n' "$row"
  fi
}

# tmpwork_read_record <dir>: prints "<pid> <stamp>" for a well-formed record, else nothing.
tmpwork_read_record() {
  local pid stamp
  [ -f "$1/.tmpwork-owner" ] || return 0
  { read -r pid && read -r stamp; } 2>/dev/null < "$1/.tmpwork-owner" || return 0
  case $pid in '' | *[!0-9]*) return 0 ;; esac
  printf '%s %s\n' "$pid" "$stamp"
}

# tmpwork_sweep <parent>: remove abandoned kae-* directories directly under parent. Sets
# tmpwork_self_stamp, this process's stamp, which stays empty when nothing could be proven.
# The directories and records are read once, before ps runs: a directory that appears (or
# gets its record) later is not in ps's answer, so judging it would call its live owner gone.
tmpwork_sweep() {
  local d rec pid stamp cur i host=lstart pids=$$ table=
  local -a dirs=() recs=()
  tmpwork_self_stamp=
  [ -r "${TMPWORK_PROC:-/proc}/sys/kernel/random/boot_id" ] && host=linux
  for d in "$1"/kae-*; do
    [ -d "$d" ] && [ ! -L "$d" ] && [ -O "$d" ] || continue
    rec=$(tmpwork_read_record "$d")
    [ -n "$rec" ] || continue
    dirs[${#dirs[@]}]=$d
    recs[${#recs[@]}]=$rec
  done
  if [ "$host" = linux ]; then
    tmpwork_self_stamp=$(tmpwork_proc_stamp "$$")
  else
    # One ps for the caller and every candidate. A missing pid makes ps exit 1 yet still
    # print the others, and a pid above 99999 (more than 5 digits) makes macOS print
    # nothing at all: so the exit status says nothing, and the caller's own row is what
    # proves ps worked.
    i=0
    while [ "$i" -lt "${#dirs[@]}" ]; do
      rec=${recs[$i]}
      pid=${rec%% *} stamp=${rec#* }
      case $stamp in 'lstart '*) [ "${#pid}" -le 5 ] && pids=$pids,$pid ;; esac
      i=$((i + 1))
    done
    table=$(TZ=UTC LC_ALL=C ps -o pid=,lstart= -p "$pids" 2>/dev/null) || true
    cur=$(tmpwork_ps_row "$table" "$$")
    [ -z "$cur" ] || tmpwork_self_stamp="lstart $cur"
  fi
  [ -n "$tmpwork_self_stamp" ] || return 0
  i=0
  while [ "$i" -lt "${#dirs[@]}" ]; do
    d=${dirs[$i]} rec=${recs[$i]} cur=''
    i=$((i + 1))
    pid=${rec%% *} stamp=${rec#* }
    [ "${stamp%% *}" = "$host" ] || continue
    if [ "$host" = linux ]; then
      # Gone only when /proc has no entry; an entry that cannot be read or parsed stays.
      if [ -e "${TMPWORK_PROC:-/proc}/$pid" ]; then
        cur=$(tmpwork_proc_stamp "$pid")
        [ -n "$cur" ] || continue
      fi
    else
      [ "${#pid}" -le 5 ] || continue
      cur=$(tmpwork_ps_row "$table" "$pid")
      [ -z "$cur" ] || cur="lstart $cur"
    fi
    [ "$cur" = "$stamp" ] && continue
    tmpwork_rm "$d" || true
  done
  return 0
}

# tmpwork_write_owner <dir>: record this process. Written aside and renamed so a sweeper
# never reads half a record. Nothing is written when its own stamp is unknown.
tmpwork_write_owner() {
  [ -n "${tmpwork_self_stamp:-}" ] || return 0
  printf '%s\n%s\n' "$$" "$tmpwork_self_stamp" > "$1/.tmpwork-owner.new" &&
    mv -f -- "$1/.tmpwork-owner.new" "$1/.tmpwork-owner"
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
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
  tmpwork_write_owner "$work"
}
