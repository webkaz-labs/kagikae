#!/usr/bin/env bash
# Extract the fenced bash blocks under a heading in docs/VALIDATION.md and run
# them in isolation. From the repository root:
#
#   bash scripts/smoke-run.sh '## Smoke Checks'
#
# Set SMOKE_KEEP_TRANSCRIPT=1 to retain the full transcript in TMPDIR.
# It records command output and is yours to remove after inspection.
#
# **No section in docs/VALIDATION.md needs SMOKE_WHOLE_FILE=1 today**, so this header
# names no example for it — the last one it named had been converted while the naming
# stayed, leaving two files contradicting each other about one section.
# The flag survives as an escape hatch for a section that acquires a multi-line
# construct (a here-document, a function body spread over lines) the per-line loop
# cannot execute. Prefer rewriting the construct as single lines: that mode has no
# per-line verdict and says so, and the default mode is the one whose exit status
# means something.
#
# `bash scripts/smoke-run-selftest.sh` checks this script's own guards, and
# `mise run check` runs it.
#
# This exists instead of a paragraph telling the reader to be careful, because
# every hand-written harness for this file has leaked, and the leaks write to
# the machine rather than failing. Measured ways, all closed here by
# construction rather than by warning:
#
#   * `. scripts/smoke-env.sh` inside `$(...)` exports nothing — command
#     substitution is a subshell — so the block runs against the real HOME while
#     looking isolated. The preamble's own header warns about this and it still
#     happened twice on 2026-08-09.
#   * A harness that prints progress from an ERR/DEBUG trap has that output
#     captured by any `$(...)` in the block. One such trap corrupted a
#     `test "$(grep -c ...)"` into a non-integer and invented three failures; a
#     second was captured by `HOME=$(mktemp -d)` *inside* the preamble, making
#     HOME a two-line string and creating a directory in the checkout.
#   * A line-by-line runner splits `printf ... \` from its `> file` and
#     silently truncates the fixture, so later assertions fail for the wrong
#     reason.
#   * `kae pin` binds the *current* directory and appends to
#     $GIT_COMMON_DIR/info/exclude, so a block run from the checkout dirties it.
#
# WHAT THE ISOLATION DOES AND DOES NOT COVER. It redirects HOME, every XDG root
# and TMPDIR into a temp HOME and *unsets* the tool-home variables, before the
# block runs, so a block whose own preamble silently fails to take effect still
# cannot reach the real ones. It also forces `KAE_CLAUDE_DRIVER=file` for every
# section, so a section that wants claude's keychain driver cannot be run through
# this script, and `KAE_LANG=en`, because the blocks assert kae's English text and
# KAE_LANG outranks a Japanese locale the shell would otherwise pass on
# (docs/VALIDATION.md § Output language in tests). The tool-home variables are
# not decoration: `CODEX_HOME`,
# `CLAUDE_CONFIG_DIR`, `COPILOT_HOME` and `CLAUDE_SECURESTORAGE_CONFIG_DIR`
# **outrank** the temp HOME, and a preamble-less block inheriting one of them was
# measured writing outside the sandbox while this script reported a clean run.
#
# `MISE_CEILING_PATHS` is the one entry here that has nothing to do with HOME, and
# guessing at it from the others gets it backwards. mise does not reach the
# operator's config through HOME or any XDG root: it walks **up from the current
# directory**, and a block starts in the checkout, which is inside the operator's
# home. So redirecting HOME does nothing for it — measured, from the repo root mise
# loaded two configs outside the sandbox; from a cwd inside the sandbox, none. A
# ceiling stops that walk, and **both** entries earn their place: the real home
# alone still lets the checkout's own `mise.toml` in, since the walk collects
# configs on the way up to the ceiling rather than only at it. `MISE_GLOBAL_CONFIG_FILE`
# and `MISE_IGNORED_CONFIG_PATHS` were both measured *not* closing this, for the
# same reason — the file is not being loaded as the global config in the first place.
#
# It is `pwd -P` and not `$PWD` because mise matches the ceiling against the
# **canonical** cwd: a logical path that differs from it silently does not apply, so a
# checkout reached through a symlink, or a relocated `$HOME`, would lose the isolation.
# No guard can kill that — on a machine whose checkout and home are already canonical
# the two spellings are the same string — so do not "simplify" it back. A `:` in
# either path splits the value on that separator and costs the ceiling one or both of
# its halves. Measured for the **cwd** half only: the walk leaves the checkout and mise
# dies on the untrusted config it finds, which the empty sandbox trust store guarantees
# it never parses — loud, not silent, so it is left as a note rather than handled. The
# `$HOME` half is inert on its own (measured too): the cwd entry survives the split and
# bounds the walk first. That direction generalises — a fragment a split leaves behind
# can only stop the walk earlier, never extend it, so a mangled ceiling is
# over-restrictive rather than leaky. A space is fine (measured).
#
# The reachable failure this prevents is not a stray read. Without the ceiling, a
# block running mise from the checkout fails with `error parsing config file`,
# whose real cause one line down is `not trusted` (this script redirects
# XDG_STATE_HOME, and mise keeps `trusted-configs` there, so the sandbox's trust
# store is empty). The documented cure for that, `MISE_TRUSTED_CONFIG_PATHS=/`,
# makes mise *load* the operator's global config and evaluate its `exec()`
# templates — one of which resolved a live GitHub token into a run transcript on
# 2026-08-09. So: never answer a mise trust error in a smoke block by disabling
# trust. With the ceiling there is nothing untrusted to read and the error does not
# arise (measured: `rc=0`, no trust override).
#
# It cannot isolate **the macOS login keychain**, which ignores `$HOME`
# entirely. `KAE_CLAUDE_DRIVER=file` below keeps claude's own credential in a
# file, but kae's *snapshot* store still follows `secret_backend`, and only the
# block's own config.toml can set that — a block that fails to write one will
# put captured payloads in the `kagikae` keychain item on darwin. That is the
# defect that put 956 items in the operator's login keychain, and no environment
# prefix can prevent it. The leak detector below sees the checkout only: writes
# elsewhere on the machine are not detected. It works by comparing `git status`
# and info/exclude across the run, so **anything** that touches the checkout
# meanwhile is reported as a leak — measured, and the conclusion it invites is the
# wrong one ("this block writes to the checkout"). Your own edits are one source.
# The other is `scripts/smoke-run-selftest.sh`, which perturbs info/exclude on
# purpose to prove this detector works, and so therefore does `mise run check`.
# Run one at a time.
#
# There is also **no wall-clock cap**: a block containing a command that blocks
# stalls this script indefinitely with no diagnostic. Deliberately not added — a
# cap generous enough for the real sections would not catch much, and one tight
# enough to catch a hang would kill a slow legitimate run. Interrupt it yourself;
# the EXIT trap still cleans up. (Observed only in a mutant, never in a real
# block.)

set -u

heading=${1-'## Smoke Checks'}
# SMOKE_DOC exists so this script's own guards can be tested against fixture
# documents that deliberately leak; without it the leak detector and the
# isolation fallback are two more assertions nothing ever evaluates.
doc=${SMOKE_DOC:-docs/VALIDATION.md}

if [ ! -f "$doc" ] || [ ! -f go.mod ]; then
  printf 'smoke-run: run me from the repository root (no %s)\n' "$doc" >&2
  exit 2
fi

block=
log=
safe=
consumed=
# Go's module cache is written read-only, so a plain `rm -rf` on the sandbox
# fails noisily and leaves it behind.
cleanup() {
  [ -n "${safe:-}" ] && chmod -R u+w "$safe" 2>/dev/null
  rm -rf "${block:-}" "${log:-}" "${safe:-}" "${consumed:-}"
}
trap cleanup EXIT

# The build caches stay OUTSIDE the sandbox, deliberately. A block starts with
# `go build`, and with HOME redirected the module cache lands in the sandbox and
# is re-downloaded on every run. These hold compiler output, not credential
# state, so they are not what the isolation is protecting.
#
# Only exported when `go env` actually answered: setting them EMPTY is not the
# same as not setting them — Go falls back to $HOME/go/pkg/mod, which is inside
# the sandbox, i.e. exactly the re-download this is avoiding. `env` below is not
# given -i, so it inherits these.
go_cache=$(go env GOMODCACHE GOCACHE 2>/dev/null || true)   # one call, in argument order
gomodcache=$(printf '%s\n' "$go_cache" | sed -n 1p)
gocache=$(printf '%s\n' "$go_cache" | sed -n 2p)
if [ -n "$gomodcache" ]; then export GOMODCACHE="$gomodcache"; fi
if [ -n "$gocache" ]; then export GOCACHE="$gocache"; fi

# --- extract ---------------------------------------------------------------
# The heading is matched as a prefix: the real ones carry a parenthetical
# ("## Smoke Checks (built binary, isolated env)") that a caller should not have
# to reproduce, and requiring equality silently found nothing. A prefix can
# match several headings, though, and concatenating four sections into one run
# and calling it one block is the silent-subset failure this tool exists to
# stop — so that is an error, not a merge.
matches=$(awk -v h="$heading" 'index($0, h) == 1 && /^## / { print }' "$doc")
count=$(printf '%s' "$matches" | grep -c . || true)
if [ "$count" -gt 1 ]; then
  printf 'smoke-run: %s headings start with %s; name one of them:\n' "$count" "$heading" >&2
  printf '%s\n' "$matches" >&2
  exit 2
fi

# Strip trailing separators before adding the template; an all-slash parent
# becomes empty here so the template still starts at the filesystem root.
temp_parent=${TMPDIR:-/tmp}
while [ "${temp_parent%/}" != "$temp_parent" ]; do temp_parent=${temp_parent%/}; done
block=$(mktemp "$temp_parent/kae-smoke-run.XXXXXXXX") || exit 2
awk -v h="$heading" '
  index($0, h) == 1 && /^## / { insec = 1; next }
  insec && /^## /             { insec = 0 }
  insec && /^```bash/         { inblk = 1; next }
  insec && /^```$/            { inblk = 0; next }
  insec && inblk              { print }
' "$doc" > "$block"

if [ ! -s "$block" ]; then
  printf 'smoke-run: no bash block found under %s\n' "$heading" >&2
  exit 2
fi
block_lines=$(wc -l < "$block" | tr -d ' ')
printf 'smoke-run: %s lines extracted from %s under %s\n' \
  "$block_lines" "$doc" "$heading"

# --- refuse a block that asserts nothing ------------------------------------
# The loop below skips comment lines, so a column-0 `#   assert:` comment is a
# claim nothing evaluates: the block prints output, checks none of it, and reaches
# the report as "every line exited 0". Five defects accumulated in § Smoke Checks
# exactly that way: its checks were comments, and stayed comments, from the initial
# commit until 2026-08-09. That is the claim worth making and the only one measured.
# Two release counts were tried here first and both were wrong — "eight versions",
# which is sourceable nowhere, and then "14 releases carry the unchanged block",
# which counts releases *since* the initial commit and says nothing true about the
# block: it is byte-identical to v0.9.0's for only six tags, and was edited at
# v0.13.0 and v0.15.3 as well as repeatedly before v0.9.0. The defects survived the
# convention, not byte-identity. Until this guard, that convention rested on doc-review discipline,
# which this file's history shows does not survive unrelated edits.
#
# Refused before anything runs, and with the caller-error status the other
# extraction refusals use: a block that cannot check itself is not a run that
# failed, it is a document that has to be fixed first.
#
# Matched on the properties below rather than on a count of them, because a marker is a
# *label*, the label is the part an author invents, and every count written here has been
# wrong: "three dimensions" stood while the guards pinned more than three, and patching
# it by calling the anchor a second half of the whitespace dimension was a relabel, not a
# correction. The selftest is the enumeration that stays honest; this list must match it.
# Leading whitespace: the 56 markers deleted with the v0.8.x sections used two spellings
# (`#   assert:` and `# assert:`), so a pattern keyed on the three-space form would have
# let one through. Whitespace before the colon: dropping that quantifier was a measured
# silent survivor, so the selftest pins it with a space line *and* a tab line rather than
# one example ("both space and tab before the marker colon are refused"). Anchor — the
# label is the first thing after the `#`, and *only* whitespace may precede it: relaxing
# to `^#.*` was measured surviving every other guard while refusing a legitimate block,
# because a column-0 comment can narrate about an assertion without being one (guard 25
# pins that with the live harvest line). Completeness here has stakes beyond this file:
# other Go CLI tools implement this rule from the exported standard's prose alone, with
# no working code to read.
# Case: `# Assert:` passed until `-i`.
# And the word itself: `#   expect:` was measured passing a version of this
# guard that only knew `assert:`, which is the repository's own recorded defect
# class — grepping for the literal you retired — reached by substituting one word.
# The deletion above makes that likelier rather than less: no column-0 `assert:`
# marker survives anywhere in the file, so the next author has no example to copy
# and is the one inventing the label.
#
# The alternation is an explicit vocabulary and not `[A-Za-z]+:`, which was measured
# catching a legitimate line in the harvest block (`#           copy: the store now
# being written is side's own`). Explicit words: 0 matches across all six live
# blocks; generic: 1 false positive. Add a word here rather than generalising.
#
# Column 0 only, deliberately. An INDENTED comment carrying `assert:` is how a
# live block spells out what the command above it proves, either trailing that
# command or continuing onto the next line, and refusing those would refuse every
# converted section. What that costs: an indented comment-only assertion following
# no command is a lie this does not catch.
markers=$(grep -Ein '^#[[:space:]]*(assert|expect|verify|check|confirm|ensure)[[:space:]]*:' "$block" || true)
if [ -n "$markers" ]; then
  printf 'smoke-run: this block ASSERTS NOTHING on %s line(s). A column-0\n' \
    "$(printf '%s\n' "$markers" | grep -c .)" >&2
  printf '           "# assert:"-style comment is skipped by the runner, so the check\n' >&2
  printf '           it names never runs and the block reports green. Make the\n' >&2
  printf '           assertion the command itself — test "$(...)" -eq N, grep -q,\n' >&2
  printf '           or <cmd>; test $? -eq N. Block line(s):\n' >&2
  printf '%s\n' "$markers" | sed 's/^/           /' >&2
  exit 2
fi

# --- record what the checkout looks like now --------------------------------
# Content, not size: `kae pin` appends so a size check would catch the realistic
# case, but the printed claim would be stronger than the check.
gitdir=$(git rev-parse --git-common-dir 2>/dev/null || true)
if [ -z "$gitdir" ]; then
  printf 'smoke-run: not inside a git repository; the leak detector needs one\n' >&2
  exit 2
fi
excl="$gitdir/info/exclude"
status_before=$(git status --porcelain 2>/dev/null)
excl_before=$([ -f "$excl" ] && cat "$excl" || echo missing)

# Explicit templates respect TMPDIR on darwin and GNU mktemp.
# --- run, pre-isolated ------------------------------------------------------
safe=$(mktemp -d "$temp_parent/kae-smoke-run.XXXXXXXX") || exit 2
log=$(mktemp "$temp_parent/kae-smoke-run.XXXXXXXX") || exit 2
consumed=$(mktemp "$temp_parent/kae-smoke-run.XXXXXXXX") || exit 2
transcript=/dev/null
if [ "${SMOKE_KEEP_TRANSCRIPT:-0}" = 1 ]; then
  transcript=$(mktemp "$temp_parent/kae-smoke-run.XXXXXXXX") || exit 2
fi

# Line by line, joining backslash continuations, because the exit status has to
# mean something. Sourcing the whole file reports only its *last* command: a
# first attempt did that and returned 0 for a block with a failing assertion in
# the middle — the same "green means nothing" defect as the block it runs. An
# ERR trap does not fix it either, since it also fires for the command half of a
# deliberate `<cmd>; test $? -eq <n>` pair and cannot tell that from a real
# failure.
# MISE_CONFIG_DIR is not decoration either: `kae completion --install` and
# `kae mise init --auto --write` locate mise's *global* config.toml through it,
# so an operator who exports it has those written outside the sandbox.
env -u CODEX_HOME -u CLAUDE_CONFIG_DIR -u COPILOT_HOME \
    -u CLAUDE_SECURESTORAGE_CONFIG_DIR -u OPENCODE_AUTH_CONTENT \
    -u MISE_CONFIG_DIR -u KAE_PROFILE -u KAE_FINGERPRINT \
  HOME="$safe" \
  XDG_CONFIG_HOME="$safe/.config" \
  XDG_DATA_HOME="$safe/.local/share" \
  XDG_STATE_HOME="$safe/.local/state" \
  XDG_RUNTIME_DIR="$safe/.local/run" \
  TMPDIR="$safe/tmp" \
  NO_COLOR=1 \
  KAE_CLAUDE_DRIVER=file \
  KAE_LANG=en \
  MISE_CEILING_PATHS="$(pwd -P):$(cd "$HOME" && pwd -P)" \
  SMOKE_WHOLE_FILE="${SMOKE_WHOLE_FILE:-0}" \
  bash -c '
  # Explicit templates honour the owned TMPDIR on both darwin and GNU mktemp.
  # Create the directory before allocating the per-command output file.
  mkdir -p "$TMPDIR" || exit 2
  block=$1; log=$2; tr=$3; lines=$4; out=$(mktemp "${TMPDIR:-/tmp}/kae-smoke-run.XXXXXXXX") || exit 2; acc=""; start=0; n=0; failed=0
  printf "smoke-run transcript: HOME=%s\n\n" "$HOME" >"$tr"
  if [ "$SMOKE_WHOLE_FILE" = 1 ]; then
    # shellcheck disable=SC1090
    . "$block" >>"$tr" 2>&1; exit $?
  fi
  # How far the loop got, rewritten every iteration rather than set on the way out.
  # The report needs this rather than the exit status: a block that ends itself with
  # `exit 0` — idiomatic at the end of a fixture script — leaves a zero status and an
  # empty log, which is the "green" shape exactly, so keying the check on a non-zero
  # status closed only half the hole (found in review, 2026-08-09). An EXIT trap would
  # be tidier and is deliberately not used: this whole script is a single-quoted
  # argument to `bash -c`, so a trap body needs `'"'"'` quoting to survive, and getting
  # that wrong expands the counter in the OUTER shell instead.
  while IFS= read -r line <&3; do
    n=$((n + 1)); printf "%s\n" "$n" > "$lines"
    if [ -n "$acc" ]; then acc="$acc $line"
    else
      # Strip leading whitespace and test the FIRST character. Matching "#"
      # anywhere in an indented line drops indented *commands* that merely carry
      # a trailing comment — a silent subset, inside the tool built to stop
      # silent subsets.
      stripped=${line#"${line%%[! 	]*}"}
      case $stripped in ""|"#"*) continue ;; esac
      acc=$line; start=$n
    fi
    case $acc in *\\) acc=${acc%\\}; continue ;; esac
    eval "$acc" >"$out" 2>&1; rc=$?
    if [ "$tr" != /dev/null ]; then
      printf "\$ %s\n" "$acc" >>"$tr"; cat "$out" >>"$tr"
    fi
    if [ "$rc" -ne 0 ]; then
      failed=$((failed + 1))
      printf "  line %-4s rc=%-3s %s\n" "$start" "$rc" "$acc" >>"$log"
      sed "s/^/          | /" "$out" | head -3 >>"$log"
    fi
    acc=""
  done 3< "$block"
  # The sentinel, not the count. The counter above is written BEFORE its line runs —
  # deliberately, so a trailing comment or a backslash continuation cannot read as an
  # early end — which means a block ending on its LAST line leaves the count equal to
  # the total and passes the completeness check. Measured in review (2026-08-09): a
  # three-line fixture ending `exit 9` reported "every line exited 0" while exiting 9.
  # "Did the loop finish" is what the check actually means.
  #
  # Guarded on an empty $acc, because reaching EOF is not the same as running
  # everything: a last line ending in a backslash leaves a command pending in $acc
  # that the loop then discards without evaluating. Unguarded, the sentinel called
  # that green (measured, same review) — the trailing half of the third leak class
  # named in the header above, whose split half guard 11 already covers.
  # (No apostrophes in this comment on purpose: everything from `bash -c` down is one
  # single-quoted argument, so one would end the string. It did, once, here.)
  if [ -z "$acc" ]; then printf "complete\n" > "$lines"; fi
  # Clamped: an exit status is mod 256, so 256 failing lines exited 0 and the
  # report called it 0 failures. Reachable — the harvest block is ~400 lines and
  # an unbuilt /tmp/kae fails nearly all of them.
  [ "$failed" -gt 0 ] && exit 1
  exit 0
' _ "$block" "$log" "$transcript" "$consumed"
rc=$?

# --- report -----------------------------------------------------------------
if [ "${SMOKE_WHOLE_FILE:-0}" = 1 ]; then
  # No per-line verdict exists in this mode, so do not print one. Saying
  # "every line exited 0" here (which an earlier version did, unconditionally)
  # reproduces the defect the per-line loop was written to fix.
  printf 'smoke-run: whole-file mode — block exit status %s, NO per-line verdict\n' "$rc"
  if [ "$transcript" = /dev/null ] && [ "$rc" -ne 0 ]; then
    printf 'smoke-run: set SMOKE_KEEP_TRANSCRIPT=1 to capture block output\n'
  fi
else
  # Completeness and per-line failures are INDEPENDENT questions, and an earlier
  # version made the second outrank the first with an `elif`: a block that failed a
  # line *and* then ended early printed the failing line and nothing else, so the
  # verdict implied every other line had run. Both are reported (found in review,
  # 2026-08-09).
  total=$block_lines
  got=$(cat "$consumed" 2>/dev/null || echo 0)
  [ -n "$got" ] || got=0
  if [ -s "$log" ]; then
    printf 'smoke-run: %s line(s) exited non-zero:\n' "$(grep -c '^  line ' "$log")"
    cat "$log"
    printf 'smoke-run: a section whose prose allows non-zero lines has to say which\n'
  fi
  if [ "$got" != complete ]; then
  # The loop itself only ever returns 0 or 1, and the 1 is always accompanied by a
  # log entry — so an empty log beside a non-zero status means the block ended
  # *itself* and the lines after that point never ran. Reporting "every line exited
  # 0" here is the exact defect this tool exists to stop, and it did exactly that
  # until 2026-08-09: an unterminated here-document (`cat > f <<'EOF'` is one line
  # to this loop, so the body that follows gets evaluated as commands) reached an
  # `exit 9` in that body, which killed the inner shell after 35 of 146 lines. The
  # run printed "every line exited 0" and exited 9, and nothing reads the exit code
  # of a line that already told you it was green.
    printf 'smoke-run: the block ENDED EARLY — the loop stopped at line %s of %s (block\n' "$got" "$total"
    printf '           exit status %s). Nothing after that line ran, whatever the status\n' "$rc"
    printf '           says. A multi-line construct (here-document, function body) is\n'
    printf '           the usual cause: this loop evaluates one line at a time; so is a\n'
    printf '           last line ending in a backslash, whose command is never run. Use\n'
    printf '           SMOKE_WHOLE_FILE=1 for such a section, or rewrite it as single lines.\n'
    rc=1
  elif [ ! -s "$log" ]; then
    printf 'smoke-run: every line exited 0\n'
  fi
fi
if [ "$transcript" != /dev/null ]; then
  printf 'smoke-run: full transcript in %s\n' "$transcript"
fi

# --- did anything escape? ---------------------------------------------------
leak=0
status_after=$(git status --porcelain 2>/dev/null)
excl_after=$([ -f "$excl" ] && cat "$excl" || echo missing)

if [ "$status_before" != "$status_after" ]; then
  printf 'smoke-run: LEAK — the checkout changed while the block ran:\n' >&2
  diff <(printf '%s\n' "$status_before") <(printf '%s\n' "$status_after") >&2
  leak=1
fi
if [ "$excl_before" != "$excl_after" ]; then
  printf 'smoke-run: LEAK — %s changed while the block ran\n' "$excl" >&2
  leak=1
fi
if [ "$leak" -eq 1 ]; then
  printf 'smoke-run: the block wrote to this repository; treat the run as void\n' >&2
  exit 1
fi

printf 'smoke-run: checkout unchanged (git status and info/exclude only — a write\n'
printf '           elsewhere on this machine, including the login keychain, is not\n'
printf '           something this check can see)\n'
exit "$rc"
