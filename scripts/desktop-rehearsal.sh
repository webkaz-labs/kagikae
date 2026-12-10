#!/usr/bin/env bash
# Rehearse the unsigned Apple Silicon Desktop release packaging from this checkout.
# Builds one stripped CLI as GoReleaser does, ad-hoc signs it once, packs those
# bytes into kae_X.Y.Z_darwin_arm64.tar.gz and the MyGo app, then stages the ZIP,
# the mise declaration and the launcher with scripts/releaseverify. Everything is
# written below the given new directory; nothing is tagged, uploaded, installed,
# notarized or signed with a Developer ID. docs/DISTRIBUTION-VERIFY.md
# § Desktop release rehearsal states what a pass covers.
set -euo pipefail

usage() {
  printf 'usage: %s /absolute/new-output-directory\n' "$0" >&2
  exit 64
}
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

out="$1"
script_dir="$(dirname -- "$0")"
repo="$(CDPATH='' cd -- "$script_dir/.." && pwd)"
cd -- "$repo"
# mkdir refuses an existing entry, a dangling link included.
mkdir -m 700 -- "$out"
files="$out/release-files"
home="$out/home"
mkdir -m 700 -- "$out/tmp" "$out/stage" "$out/bin" "$home" "$files"
mkdir -- "$files/completions"
# Go, codesign, ditto and releaseverify keep their temporary work inside the run.
export TMPDIR="$out/tmp"

kae="$files/kae"
# .goreleaser.yaml builds: CGO disabled, -trimpath, -s -w.
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 \
  go build -mod=readonly -trimpath -ldflags='-s -w' -o "$kae" .
/usr/bin/codesign --force --sign - "$kae"
sha_line="$(/usr/bin/shasum -a 256 "$kae")"
kae_digest="${sha_line%% *}"

# The built CLI runs only against an empty HOME and XDG roots below the run.
run_kae() {
  env HOME="$home" XDG_CONFIG_HOME="$home/.config" XDG_DATA_HOME="$home/.local/share" \
    XDG_STATE_HOME="$home/.local/state" XDG_CACHE_HOME="$home/.cache" "$kae" "$@"
}
version_line="$(run_kae --version)"
version="${version_line#kae v}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'the built CLI reports %s, not a release version kae vX.Y.Z\n' "$version_line" >&2
  exit 65
fi

# scripts/release-completions.sh and .goreleaser.yaml's archive members.
cp -- LICENSE README.md "$files/"
for shell in bash zsh fish; do
  run_kae completion "$shell" --no-function > "$files/completions/kae.$shell"
done
archive="$out/kae_${version}_darwin_arm64.tar.gz"
COPYFILE_DISABLE=1 /usr/bin/tar -C "$files" -czf "$archive" \
  kae LICENSE README.md completions/kae.bash completions/kae.zsh completions/kae.fish
sha_line="$(/usr/bin/shasum -a 256 "$archive")"
archive_digest="${sha_line%% *}"

bash desktop/native/index/build.sh --release "$version" "$out/bundle" "$kae"

verifier="$out/bin/releaseverify"
go build -mod=readonly -trimpath -o "$verifier" ./scripts/releaseverify
"$verifier" --desktop-stage "v$version" "$archive_digest" "$archive" \
  "$out/bundle/kagikae.app" "$out/stage" > "$out/stage.json"
"$verifier" --desktop-declaration "$out/stage.json" "$out/stage" > "$out/declaration.json"
"$verifier" --desktop-launcher "$out/declaration.json" "$out/stage" > "$out/launcher.json"

# The pairing checks compare the bundle with the archive. Tie both to the one
# signed build: the CLI the stage result reports must be these bytes.
staged_cli="$(/usr/bin/plutil -extract desktop_cli_sha256 raw -o - "$out/stage.json")"
if [[ "$staged_cli" != "$kae_digest" ]]; then
  printf 'staged CLI %s is not the signed build %s\n' "$staged_cli" "$kae_digest" >&2
  exit 1
fi
printf 'rehearsed kae v%s: CLI %s, archive %s\n' "$version" "$kae_digest" "$archive_digest"
printf '%s\n' "$out/stage"
