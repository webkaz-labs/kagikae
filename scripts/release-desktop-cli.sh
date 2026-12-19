#!/usr/bin/env bash
# GoReleaser post-build hook (.goreleaser.yaml builds.hooks.post), run once per
# target with: OS ARCH PATH IS_SNAPSHOT VERSION. The darwin/arm64 kae a release
# publishes must be the exact ad-hoc signed executable its Desktop app bundles,
# so this replaces GoReleaser's darwin/arm64 build with the one the release
# workflow's desktop job built and signed, found in KAE_DESKTOP_RELEASE, after
# checking it, the app ZIP and the launcher archive there against that job's
# stage and launcher results. Those two files are what checksum.extra_files and
# release.extra_files then publish. Other targets keep their build. A snapshot
# without KAE_DESKTOP_RELEASE keeps GoReleaser's darwin/arm64 build and
# publishes no Desktop file; a release without it fails here.
# docs/DISTRIBUTION-VERIFY.md § Desktop release publication.
set -euo pipefail

if [[ $# -ne 5 ]]; then
  printf 'usage: %s OS ARCH PATH IS_SNAPSHOT VERSION\n' "$0" >&2
  exit 64
fi
os="$1" arch="$2" path="$3" snapshot="$4" version="$5"
if [[ "$os/$arch" != darwin/arm64 ]]; then
  exit 0
fi
dir="${KAE_DESKTOP_RELEASE:-}"
if [[ -z "$dir" ]]; then
  if [[ "$snapshot" == true ]]; then
    exit 0
  fi
  printf 'KAE_DESKTOP_RELEASE must name the desktop job output for a release\n' >&2
  exit 1
fi

fail() {
  printf 'Desktop release input: %s\n' "$1" >&2
  exit 1
}

sha256_of() {
  local line
  if command -v sha256sum >/dev/null; then
    line="$(sha256sum -- "$1")"
  else
    line="$(shasum -a 256 -- "$1")"
  fi
  printf '%s\n' "${line%% *}"
}

# The results are releaseverify's compact one-line JSON; each value read here is
# a fixed key followed by 64 lowercase hex characters.
json_digest() {
  local file="$1" key="$2" value
  value="$(sed -n "s/.*\"${key//./\\.}\":\"\([0-9a-f]\{64\}\)\".*/\1/p" "$file")"
  if [[ ! "$value" =~ ^[0-9a-f]{64}$ ]]; then
    fail "$(basename -- "$file") has no $key digest"
  fi
  printf '%s\n' "$value"
}

zip="kagikae-$version.zip"
launcher="kagikae-desktop_${version}_darwin_arm64.tar.gz"
for name in kae "$zip" "$launcher" stage.json launcher.json; do
  if [[ ! -f "$dir/$name" || -L "$dir/$name" ]]; then
    fail "$dir/$name is missing or not a regular file"
  fi
done
for result in stage.json launcher.json; do
  if ! grep -q "\"status\":\"success\",\"tag\":\"v$version\"," "$dir/$result"; then
    fail "$result is not a successful result for v$version"
  fi
done

cli="$(json_digest "$dir/stage.json" desktop_cli_sha256)"
[[ "$(json_digest "$dir/launcher.json" desktop_cli_sha256)" == "$cli" ]] || fail "the stage and launcher results name different CLIs"
[[ "$(sha256_of "$dir/kae")" == "$cli" ]] || fail "kae is not the CLI the app bundles"
zip_sum="$(json_digest "$dir/stage.json" "$zip")"
[[ "$(json_digest "$dir/launcher.json" "$zip")" == "$zip_sum" ]] || fail "the stage and launcher results name different ZIPs"
[[ "$(sha256_of "$dir/$zip")" == "$zip_sum" ]] || fail "$zip is not the staged ZIP"
[[ "$(sha256_of "$dir/$launcher")" == "$(json_digest "$dir/launcher.json" "$launcher")" ]] || fail "$launcher is not the staged launcher"

# An artifact download drops the mode, so set it on the copy before the rename.
cp -- "$dir/kae" "$path.desktop"
chmod 0755 "$path.desktop"
mv -f -- "$path.desktop" "$path"
[[ "$(sha256_of "$path")" == "$cli" ]] || fail "the placed darwin/arm64 kae is not the signed CLI"
