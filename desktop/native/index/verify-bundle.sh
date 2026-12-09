#!/usr/bin/env bash
# Verify that a macOS app's main executable contains each helper's SHA-256 as a
# byte literal and, when given, that its kae helper equals the paired CLI bytes.
# The literal check does not show which variable holds the digest; the app's
# startup check of the bundled helpers is its runtime proof.
# --public VERSION also requires the release version and refuses the
# checkout-install metadata that build.sh writes for a local install.
set -euo pipefail

usage() {
  printf 'usage: %s [--public X.Y.Z] /absolute/app.app [/absolute/kae]\n' "$0" >&2
  exit 64
}
refuse() {
  printf '%s\n' "$1" >&2
  exit 1
}

version=""
if [[ "${1:-}" == --public ]]; then
  if [[ $# -lt 2 || ! "$2" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    usage
  fi
  version="$2"
  shift 2
fi
if [[ $# -lt 1 || $# -gt 2 || "$1" != /* || ( $# -eq 2 && "$2" != /* ) ]]; then
  usage
fi
if [[ "$(uname -s)" != Darwin ]]; then
  printf 'app bundle verification requires macOS\n' >&2
  exit 69
fi
bundle="$1"
kae="${2:-}"
if [[ -n "$version" && -z "$kae" ]]; then
  usage
fi
case "$bundle" in
  *.app) ;;
  *) refuse 'the bundle path must name an .app directory' ;;
esac
for path in "$bundle" "$bundle/Contents" "$bundle/Contents/MacOS" "$bundle/Contents/Helpers"; do
  if [[ -L "$path" || ! -d "$path" ]]; then
    refuse "missing or symlinked bundle directory: $path"
  fi
done
if [[ -n "$kae" && ( -L "$kae" || ! -f "$kae" ) ]]; then
  refuse 'the paired kae must be a regular file'
fi
plist="$bundle/Contents/Info.plist"
if [[ -L "$plist" || ! -f "$plist" ]]; then
  refuse 'missing or symlinked bundle metadata'
fi
executable_name="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$plist")"
case "$executable_name" in
  ''|.|..|*/*) refuse 'invalid bundle executable name' ;;
esac
executable="$bundle/Contents/MacOS/$executable_name"
if [[ -L "$executable" || ! -f "$executable" ]]; then
  refuse 'missing or symlinked main executable'
fi
/usr/bin/codesign --verify --deep --strict "$bundle"

require_digest_literal() {
  if ! LC_ALL=C /usr/bin/grep -aFq -- "$1" "$executable"; then
    refuse "main executable does not contain the SHA-256 literal of $2"
  fi
}

found_index=false
found_kae=false
shopt -s nullglob dotglob
for helper in "$bundle/Contents/Helpers/"*; do
  name="${helper##*/}"
  case "$name" in
    codex-index-reader) found_index=true ;;
    kagikae-topic-helper) ;;
    kae) found_kae=true ;;
    *) refuse "unexpected bundle helper: $name" ;;
  esac
  if [[ -L "$helper" || ! -f "$helper" || ! -x "$helper" ]]; then
    refuse "bundle helper is not a regular executable: $name"
  fi
  /usr/bin/codesign --verify --strict "$helper"
  sha_line="$(/usr/bin/shasum -a 256 "$helper")"
  helper_digest="${sha_line%% *}"
  if [[ ! "$helper_digest" =~ ^[a-f0-9]{64}$ ]]; then
    refuse "could not determine the digest of $name"
  fi
  require_digest_literal "$helper_digest" "$name"
done
shopt -u nullglob dotglob
if [[ "$found_index" != true ]]; then
  refuse 'missing bundle helper: codex-index-reader'
fi
if [[ -n "$kae" ]]; then
  if [[ "$found_kae" != true ]]; then
    refuse 'missing bundle helper: kae'
  fi
  if ! cmp -s -- "$kae" "$bundle/Contents/Helpers/kae"; then
    refuse 'the bundled kae differs from the paired CLI'
  fi
elif [[ "$found_kae" == true ]]; then
  refuse 'the bundled kae has no paired CLI to compare'
fi

if [[ -n "$version" ]]; then
  for key in KagikaeLocalInstall KagikaeXDGConfigHome KagikaeXDGDataHome KagikaeXDGStateHome \
    KagikaeXDGRuntimeDir KagikaeMiseConfigDir; do
    if /usr/libexec/PlistBuddy -c "Print :$key" "$plist" >/dev/null 2>&1; then
      refuse "public bundle carries local install metadata: $key"
    fi
  done
  bundle_version="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$plist" 2>/dev/null)" || bundle_version=""
  if [[ "$bundle_version" != "$version" ]]; then
    refuse "bundle version does not match the CLI release $version"
  fi
fi
