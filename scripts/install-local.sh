#!/usr/bin/env bash
# Stage the paired CLI and macOS app before changing the existing installation.
set -euo pipefail
cli_only=false
if [[ $# -eq 1 && "$1" == --cli-only ]]; then
  cli_only=true
elif [[ $# -ne 0 ]]; then
  printf 'usage: mise run install [--cli-only]\n' >&2
  exit 64
fi

stage=$(mktemp -d "${TMPDIR:-/tmp}/kae-local-install.XXXXXXXX")
app_stage=""
app_lock=""
app=""
cleanup() {
  if [[ -n "$app_stage" ]]; then
    rm -rf -- "$app_stage"
  fi
  rm -rf -- "$stage"
  if [[ -n "$app_lock" ]]; then
    rmdir -- "$app_lock"
  fi
}
trap cleanup EXIT

go build -trimpath -mod=readonly -o "$stage/kae" .
platform="$(uname -s)"
if [[ "$platform" == Darwin && "$cli_only" == false ]]; then
  app_parent="$HOME/Applications"
  if [[ -L "$app_parent" ]]; then
    printf 'Refusing to install to a symlinked Applications directory. Use --cli-only for a CLI install.\n' >&2
    exit 73
  fi
  mkdir -p -- "$app_parent"
  app_parent="$(cd "$app_parent" && pwd -P)"
  app="$app_parent/kagikae.app"
  app_stage="$(mktemp -d "$app_parent/.kagikae-install.XXXXXXXX")"
  (cd prototypes/quota-desktop && bash native/index/build.sh "$app_stage/build" "$stage/kae") >&2
  bundles=("$app_stage/build/"*.app)
  if [[ ${#bundles[@]} -ne 1 || ! -d "${bundles[0]}" ]]; then
    printf 'Expected one staged kagikae app.\n' >&2
    exit 1
  fi
  bundle="${bundles[0]}"
  candidate_lock="$app_parent/.kagikae-install.lock"
  if ! mkdir -- "$candidate_lock"; then
    printf 'The kagikae app installation could not be locked at %s.\n' "$candidate_lock" >&2
    exit 73
  fi
  app_lock="$candidate_lock"
  install_mode=new
  if [[ -e "$app" || -L "$app" ]]; then
    marker=""
    identifier=""
    if [[ -d "$app" && ! -L "$app" ]]; then
      marker="$(/usr/libexec/PlistBuddy -c 'Print :KagikaeLocalInstall' "$app/Contents/Info.plist" 2>/dev/null)" || marker=""
      identifier="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist" 2>/dev/null)" || identifier=""
    fi
    if [[ "$marker" != true || "$identifier" != dev.kagikae.quota-prototype ]] ||
      ! /usr/bin/codesign --verify --deep --strict "$app"; then
      printf 'An app already exists at %s. Move it aside or use --cli-only.\n' "$app" >&2
      exit 73
    fi
    install_mode=replace
  fi
  xcrun --sdk macosx clang -fobjc-arc -Wall -Wextra -Werror -framework AppKit \
    prototypes/quota-desktop/native/index/install-app.m -o "$stage/install-app"
fi

mkdir -p "$HOME/.local/bin"
destination="$(cd "$HOME/.local/bin" && pwd -P)/kae"
"$stage/kae" __install --yes --source-kind local_build --destination "$destination"
"$destination" completion --refresh

if [[ -n "$app" ]]; then
  "$stage/install-app" "$install_mode" "$bundle" "$app"
  if ! /usr/bin/open -g "$app"; then
    printf 'kagikae was installed. Open it from ~/Applications in a macOS desktop session.\n' >&2
  fi
fi
