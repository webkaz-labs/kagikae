#!/usr/bin/env bash
set -euo pipefail

python_cache=$(git diff --cached --diff-filter=ACMRT --no-renames --no-relative --name-only -- \
  ':(top,glob)**/__pycache__/**' ':(top,glob)**/*.pyc')
if [[ -n "$python_cache" ]]; then
  printf '%s\n' 'Staged Python cache files found. Unstage them before committing.' >&2
  exit 1
fi

git -c core.quotePath=true diff --cached --no-color --no-ext-diff --no-textconv \
  --no-renames --no-relative --unified=0 -- |
  LC_ALL=C awk '
    /^diff --git / { file = ""; in_hunk = 0; next }
    !in_hunk && /^\+\+\+ / { file = substr($0, 5); next }
    /^@@ / { in_hunk = 1; next }
    in_hunk && /^\+/ {
      # Scan the home paths left to right and skip only an exact /users/shared,
      # the shared directory; any other name, including one after it, is a hit.
      rest = tolower(substr($0, 2))
      hit = 0
      while (match(rest, /\/users\/[[:alnum:]_\200-\377][[:alnum:]_.\200-\377-]*/)) {
        if (substr(rest, RSTART, RLENGTH) != "/users/shared") { hit = 1; break }
        rest = substr(rest, RSTART + RLENGTH)
      }
      if (hit) {
        if (!reported[file]++) {
          label = file
          if (tolower(label) ~ /\/users\//) {
            label = "[filename redacted]"
          }
          print label ": added line contains a macOS home path. Use a relative path, ~/, or a placeholder." > "/dev/stderr"
        }
        found = 1
      }
    }
    END { exit found }
  '
