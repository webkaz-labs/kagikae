#!/usr/bin/env bash
# Build a locally signed MyGo app with a pinned, same-architecture index helper.
set -euo pipefail

if [[ $# -ne 1 || "${1:-}" != /* ]]; then
  printf 'usage: %s /absolute/new-output-directory\n' "$0" >&2
  exit 64
fi
platform="$(uname -s)"
if [[ "$platform" != Darwin ]]; then
  printf 'the indexed activity bundle requires macOS and an installed Apple SDK\n' >&2
  exit 69
fi

destination="$1"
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

cd "$source_dir/../.."
mygo_version="$(go list -mod=readonly -m -f '{{.Version}}' github.com/egoist/mygo)"
symbol='github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity.bundledIndexHelperSHA256'
MYGO_LDFLAGS="${MYGO_LDFLAGS:-} -X $symbol=$digest" \
  go run "github.com/egoist/mygo/cmd/mygo@$mygo_version" build \
    -platform "darwin/$arch" -skip-dmg -skip-notarize -sign - -o "$stage/build"
apps=("$stage/build/darwin-$arch/"*.app)
if [[ "${#apps[@]}" -ne 1 || ! -d "${apps[0]}" ]]; then
  printf 'expected one built macOS app\n' >&2
  exit 1
fi
bundle="${apps[0]}"
mkdir "$bundle/Contents/Helpers"
installed_helper="$bundle/Contents/Helpers/codex-index-reader"
cp "$helper" "$installed_helper"
/usr/bin/codesign --force --sign - "$bundle"
/usr/bin/codesign --verify --deep --strict "$bundle"
cmp "$helper" "$installed_helper"
mkdir -- "$destination"
mv -- "$bundle" "$destination/"
printf '%s/%s\n' "$destination" "${bundle##*/}"
