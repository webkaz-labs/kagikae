#!/usr/bin/env bash
# Rehearse Apple Silicon Desktop release packaging from this checkout without a
# Developer ID. Builds one stripped CLI as GoReleaser does, gives it an ad-hoc
# signature (codesign --sign -, no identity) once, packs those bytes into
# kae_X.Y.Z_darwin_arm64.tar.gz and the MyGo app, then stages the ZIP, the mise
# declaration and the launcher with scripts/releaseverify. Everything is written
# below the given new directory; nothing is tagged, uploaded, installed or
# notarized. docs/DISTRIBUTION-VERIFY.md § Desktop release rehearsal states what
# a pass covers.
set -euo pipefail

usage() {
  printf 'usage: %s /absolute/new-output-directory\n' "$0" >&2
  exit 64
}

script_dir="$(dirname -- "$0")"
repo="$(CDPATH='' cd -- "$script_dir/.." && pwd)"

# Internal second phase: the work below runs once, under scripts/with-gotmpdir.sh,
# which owns the private GOTMPDIR and forwards an interrupt to the whole tree.
if [[ "${1:-}" != __in-scope ]]; then
  if [[ $# -ne 1 || "$1" != /* ]]; then
    usage
  fi
  platform="$(uname -s)"
  if [[ "$platform" != Darwin ]]; then
    printf 'the Desktop release rehearsal requires macOS and an installed Apple SDK\n' >&2
    exit 69
  fi
  host_arch="$(go env GOHOSTARCH)"
  if [[ "$host_arch" != arm64 ]]; then
    printf 'the Desktop release rehearsal requires an Apple Silicon Go toolchain\n' >&2
    exit 69
  fi
  # mkdir refuses an existing entry, a dangling link included.
  mkdir -m 700 -- "$1"
  mkdir -m 700 -- "$1/tmp"
  # Go, codesign, ditto and releaseverify keep their temporary work inside the
  # run. A caller's GOTMPDIR would otherwise be the wrapper's parent.
  export TMPDIR="$1/tmp"
  unset GOTMPDIR
  exec bash "$repo/scripts/with-gotmpdir.sh" bash "$0" __in-scope "$1"
fi
if [[ $# -ne 2 || "$2" != /* || "${TMPDIR:-}" != "$2/tmp" || -z "${GOTMPDIR:-}" ]]; then
  usage
fi

out="$2"
cd -- "$repo"
files="$out/release-files"
home="$out/home"
mkdir -m 700 -- "$out/stage" "$out/bin" "$home" "$home/runtime" "$files"
mkdir -- "$files/completions"

kae="$files/kae"
# Keep in step with .goreleaser.yaml builds: CGO disabled, -trimpath, -s -w.
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 \
  go build -mod=readonly -trimpath -ldflags='-s -w' -o "$kae" .
/usr/bin/codesign --force --sign - "$kae"
sha_line="$(/usr/bin/shasum -a 256 "$kae")"
kae_digest="${sha_line%% *}"

# The built CLI runs only against empty HOME and XDG roots below the run.
run_kae() {
  env HOME="$home" XDG_CONFIG_HOME="$home/.config" XDG_DATA_HOME="$home/.local/share" \
    XDG_STATE_HOME="$home/.local/state" XDG_CACHE_HOME="$home/.cache" \
    XDG_RUNTIME_DIR="$home/runtime" "$kae" "$@"
}
version_line="$(run_kae --version)"
if [[ ! "$version_line" =~ ^kae\ v([0-9]+\.[0-9]+\.[0-9]+)$ ]]; then
  printf 'the built CLI reports %s, not exactly kae vX.Y.Z\n' "$version_line" >&2
  exit 65
fi
version="${BASH_REMATCH[1]}"

verifier="$out/bin/releaseverify"
# No -trimpath: the build shares its cache with `go run ./scripts/releaseverify`.
go build -mod=readonly -o "$verifier" ./scripts/releaseverify

# The archive holds exactly the members releaseverify requires of this version
# (its archiveMembers). The completions come from the built CLI, as
# scripts/release-completions.sh makes them; every other member but the binary
# is the checkout's file at that path, as .goreleaser.yaml packs it.
members_text="$("$verifier" --archive-members "v$version")"
members=()
while IFS= read -r member; do
  members+=("$member")
done <<< "$members_text"
for member in "${members[@]}"; do
  case "$member" in
    kae) ;;
    completions/kae.*)
      run_kae completion "${member#completions/kae.}" --no-function > "$files/$member"
      ;;
    *)
      mkdir -p -- "$files/$(dirname -- "$member")"
      cp -- "$member" "$files/$member"
      ;;
  esac
done
archive="$out/kae_${version}_darwin_arm64.tar.gz"
COPYFILE_DISABLE=1 /usr/bin/tar -C "$files" -czf "$archive" "${members[@]}"
sha_line="$(/usr/bin/shasum -a 256 "$archive")"
archive_digest="${sha_line%% *}"

bash desktop/native/index/build.sh --release "$version" "$out/bundle" "$kae"

# Runs one releaseverify mode with stdout to its JSON file. On failure, names the
# mode, its status and reason on stderr and exits with releaseverify's status;
# the JSON file stays as written.
verify() {
  local mode="$1" json="$2"
  shift 2
  local rc=0
  "$verifier" "--$mode" "$@" > "$json" || rc=$?
  if [[ "$rc" -ne 0 ]]; then
    local status reason
    status="$(/usr/bin/plutil -extract status raw -o - "$json" 2>/dev/null)" || status=unknown
    reason="$(/usr/bin/plutil -extract reason raw -o - "$json" 2>/dev/null)" || reason="no reason in $json"
    printf 'releaseverify --%s %s (exit %s): %s\n' "$mode" "$status" "$rc" "$reason" >&2
    exit "$rc"
  fi
}
verify desktop-stage "$out/stage.json" "v$version" "$archive_digest" "$archive" \
  "$out/bundle/kagikae.app" "$out/stage"
verify desktop-declaration "$out/declaration.json" "$out/stage.json" "$out/stage"
verify desktop-launcher "$out/launcher.json" "$out/declaration.json" "$out/stage"

# The pairing checks compare the bundle with the archive. Tie both to the one
# signed build: the CLI the stage result reports must be these bytes.
staged_cli="$(/usr/bin/plutil -extract desktop_cli_sha256 raw -o - "$out/stage.json")"
if [[ "$staged_cli" != "$kae_digest" ]]; then
  printf 'staged CLI %s is not the signed build %s\n' "$staged_cli" "$kae_digest" >&2
  exit 1
fi
out_mode="$(/usr/bin/stat -f %Lp "$out")"
if [[ "$out_mode" != 700 ]]; then
  printf '%s has mode %s, want 700\n' "$out" "$out_mode" >&2
  exit 1
fi
printf 'rehearsed kae v%s: CLI %s, archive %s\n' "$version" "$kae_digest" "$archive_digest"
printf '%s\n' "$out/stage"
