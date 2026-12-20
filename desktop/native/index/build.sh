#!/usr/bin/env bash
# Build a locally signed MyGo app with pinned native helpers.
# --release X.Y.Z stages a release-shaped app instead of a checkout install:
# the paired kae is required and copied unchanged, the app carries version
# X.Y.Z, no local install or build-machine settings keys are written, and the
# result must pass verify-bundle.sh --public. It is ad-hoc signed and is not
# a release.
set -euo pipefail

usage() {
  printf 'usage: %s /absolute/new-output-directory [/absolute/kae-binary]\n' "$0" >&2
  printf '       %s --release X.Y.Z /absolute/new-output-directory /absolute/kae-binary\n' "$0" >&2
  exit 64
}
release=""
if [[ "${1:-}" == --release ]]; then
  release="${2:-}"
  shift 2 || usage
  if [[ ! "$release" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ || $# -ne 2 ]]; then
    usage
  fi
fi
if [[ $# -lt 1 || $# -gt 2 || "${1:-}" != /* || ( $# -eq 2 && "$2" != /* ) ]]; then
  usage
fi
platform="$(uname -s)"
if [[ "$platform" != Darwin ]]; then
  printf 'the indexed activity bundle requires macOS and an installed Apple SDK\n' >&2
  exit 69
fi

destination="$1"
kae_binary="${2:-}"
if [[ -n "$kae_binary" && ( ! -f "$kae_binary" || ! -x "$kae_binary" || -L "$kae_binary" ) ]]; then
  printf 'the bundled kae source must be a regular executable\n' >&2
  exit 66
fi
if [[ -e "$destination" || -L "$destination" ]]; then
  printf 'the output directory must not exist\n' >&2
  exit 73
fi
arch="$(go env GOHOSTARCH)"
case "$arch" in
  arm64) clang_arch=arm64 ;;
  amd64) clang_arch=x86_64 ;;
  *) printf 'unsupported macOS build architecture\n' >&2; exit 69 ;;
esac
if [[ -n "$release" && "$arch" != arm64 ]]; then
  printf 'the staged Desktop release requires an Apple Silicon Go toolchain\n' >&2
  exit 69
fi
sdk_version="$(xcrun --sdk macosx --show-sdk-version)"
sdk_major="${sdk_version%%.*}"
case "$sdk_major" in
  ''|*[!0-9]*) printf 'could not determine Apple SDK version\n' >&2; exit 69 ;;
esac

script_dir="$(dirname -- "$0")"
source_dir="$(CDPATH='' cd -- "$script_dir" && pwd)"
output_parent="$(dirname -- "$destination")"
stage="$(mktemp -d "$output_parent/.kagikae-indexed.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
helper="$stage/codex-index-reader"
xcrun --sdk macosx clang -std=c11 -Wall -Wextra -Werror -arch "$clang_arch" \
  -mmacosx-version-min=12.0 "$source_dir/index-reader.c" -lsqlite3 -o "$helper"
/usr/bin/codesign --force --sign - "$helper"
sha_line="$(/usr/bin/shasum -a 256 "$helper")"
digest="${sha_line%% *}"
if [[ ! "$digest" =~ ^[a-f0-9]{64}$ ]]; then
  printf 'could not determine signed helper digest\n' >&2
  exit 1
fi

symbol='github.com/webkaz-labs/kagikae/desktop/internal/currentactivity.bundledIndexHelperSHA256'
helper_ldflags="-X $symbol=$digest"
kae_helper=""
if [[ -n "$kae_binary" ]]; then
  kae_helper="$stage/kae"
  cp -- "$kae_binary" "$kae_helper"
  /usr/bin/codesign --verify --strict "$kae_helper"
  sha_line="$(/usr/bin/shasum -a 256 "$kae_helper")"
  kae_digest="${sha_line%% *}"
  if [[ ! "$kae_digest" =~ ^[a-f0-9]{64}$ ]]; then
    printf 'could not determine signed kae digest\n' >&2
    exit 1
  fi
  helper_ldflags="$helper_ldflags -X main.bundledKaeSHA256=$kae_digest"
fi
topic_helper=""
if [[ "$sdk_major" -ge 26 ]]; then
  /usr/bin/arch "-$clang_arch" /bin/bash "$source_dir/../topic/build.sh" "$stage/topic"
  topic_helper="$stage/topic/kagikae-topic-helper"
  /usr/bin/codesign --force --sign - "$topic_helper"
  sha_line="$(/usr/bin/shasum -a 256 "$topic_helper")"
  topic_digest="${sha_line%% *}"
  if [[ ! "$topic_digest" =~ ^[a-f0-9]{64}$ ]]; then
    printf 'could not determine signed topic helper digest\n' >&2
    exit 1
  fi
  helper_ldflags="$helper_ldflags -X main.bundledTopicHelperSHA256=$topic_digest"
fi

cd "$source_dir/../.."
mygo_version="$(go list -mod=readonly -m -f '{{.Version}}' github.com/egoist/mygo)"
version_args=()
if [[ -n "$release" ]]; then
  version_args=(-version "$release")
  # Settings shows this as the app's version; a local build has none.
  helper_ldflags="$helper_ldflags -X main.releaseVersion=$release"
fi
MYGO_LDFLAGS="${MYGO_LDFLAGS:-} $helper_ldflags" \
  go run "github.com/egoist/mygo/cmd/mygo@$mygo_version" build \
    -platform "darwin/$arch" -skip-dmg -skip-notarize -sign - ${version_args[@]+"${version_args[@]}"} -o "$stage/build"
apps=("$stage/build/darwin-$arch/"*.app)
if [[ "${#apps[@]}" -ne 1 || ! -d "${apps[0]}" ]]; then
  printf 'expected one built macOS app\n' >&2
  exit 1
fi
bundle="${apps[0]}"
mkdir "$bundle/Contents/Helpers"
installed_helper="$bundle/Contents/Helpers/codex-index-reader"
cp "$helper" "$installed_helper"
if [[ -n "$topic_helper" ]]; then
  installed_topic_helper="$bundle/Contents/Helpers/kagikae-topic-helper"
  cp "$topic_helper" "$installed_topic_helper"
fi
if [[ -n "$kae_helper" ]]; then
  cp -- "$kae_helper" "$bundle/Contents/Helpers/kae"
fi
if [[ -n "$kae_helper" && -z "$release" ]]; then
  plist="$bundle/Contents/Info.plist"
  /usr/bin/plutil -insert KagikaeLocalInstall -bool true "$plist"
  config_root="${XDG_CONFIG_HOME:-}"
  data_root="${XDG_DATA_HOME:-}"
  state_root="${XDG_STATE_HOME:-}"
  if [[ "$config_root" != /* ]]; then config_root="$HOME/.config"; fi
  if [[ "$data_root" != /* ]]; then data_root="$HOME/.local/share"; fi
  if [[ "$state_root" != /* ]]; then state_root="$HOME/.local/state"; fi
  if [[ "$config_root" != "$HOME/.config" || "$data_root" != "$HOME/.local/share" ||
        "$state_root" != "$HOME/.local/state" ]]; then
    /usr/bin/plutil -insert KagikaeXDGConfigHome -string "$config_root" "$plist"
    /usr/bin/plutil -insert KagikaeXDGDataHome -string "$data_root" "$plist"
    /usr/bin/plutil -insert KagikaeXDGStateHome -string "$state_root" "$plist"
  fi
  if [[ "${XDG_RUNTIME_DIR:-}" == /* ]]; then
    /usr/bin/plutil -insert KagikaeXDGRuntimeDir -string "$XDG_RUNTIME_DIR" "$plist"
  fi
  if [[ "${MISE_CONFIG_DIR:-}" == /* ]]; then
    /usr/bin/plutil -insert KagikaeMiseConfigDir -string "$MISE_CONFIG_DIR" "$plist"
  fi
fi
/usr/bin/codesign --force --sign - "$bundle"
cmp "$helper" "$installed_helper"
if [[ -n "$topic_helper" ]]; then
  cmp "$topic_helper" "$installed_topic_helper"
fi
verify_args=("$bundle")
if [[ -n "$release" ]]; then
  # Compare with the caller's signed bytes, not the staged copy.
  verify_args=(--public "$release" "$bundle" "$kae_binary")
elif [[ -n "$kae_helper" ]]; then
  verify_args+=("$kae_helper")
fi
bash "$source_dir/verify-bundle.sh" "${verify_args[@]}"
mkdir -- "$destination"
mv -- "$bundle" "$destination/"
printf '%s/%s\n' "$destination" "${bundle##*/}"
