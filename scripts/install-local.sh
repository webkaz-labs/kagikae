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
stage="$(CDPATH='' cd -- "$stage" && pwd -P)"
app_stage=""
app_lock=""
app=""
keep_previous=false
cleanup() {
  if [[ "$keep_previous" == true ]]; then
    printf 'The staged app is retained at %s for recovery.\n' "$bundle" >&2
  elif [[ -n "$app_stage" ]]; then
    rm -rf -- "$app_stage"
  fi
  rm -rf -- "$stage"
  if [[ -n "$app_lock" ]]; then
    rm -f -- "$app_lock"
  fi
}
trap cleanup EXIT

reject_app_cli_directory() {
  case "$1/" in
    *.[Aa][Pp][Pp]/*)
      printf 'Choose a CLI installation directory outside an app bundle.\n' >&2
      exit 73 ;;
  esac
}

go build -trimpath -mod=readonly -o "$stage/kae" .
platform="$(uname -s)"
if [[ "$platform" == Darwin && "$cli_only" == false ]]; then
  app_parent="$HOME/Applications"
  if [[ -L "$app_parent" ]]; then
    printf 'Refusing to install to a symlinked Applications directory. Use --cli-only for a CLI install.\n' >&2
    exit 73
  fi
  if [[ -L "$app_parent/kagikae.app" ]]; then
    printf 'Refusing to replace a symlinked kagikae app. Use --cli-only for a CLI install.\n' >&2
    exit 73
  fi
  for parent in "$HOME/.local/bin" "$HOME/.local" "$HOME"; do
    if [[ -d "$parent" ]]; then
      existing="$(cd "$parent" && pwd -P)"
      reject_app_cli_directory "$existing"
      break
    fi
  done
fi
mkdir -p "$HOME/.local/bin"
destination="$(cd "$HOME/.local/bin" && pwd -P)/kae"
if [[ "$platform" == Darwin && "$cli_only" == false ]]; then
  reject_app_cli_directory "$destination"
  mkdir -p -- "$app_parent"
  app_parent="$(cd "$app_parent" && pwd -P)"
  app="$app_parent/kagikae.app"
  /usr/bin/codesign --force --sign - "$stage/kae"
  app_stage="$(mktemp -d "$app_parent/.kagikae-install.XXXXXXXX")"
  (cd prototypes/quota-desktop && bash native/index/build.sh "$app_stage/build" "$stage/kae") >&2
  bundles=("$app_stage/build/"*.app)
  if [[ ${#bundles[@]} -ne 1 || ! -d "${bundles[0]}" ]]; then
    printf 'Expected one staged kagikae app.\n' >&2
    exit 1
  fi
  bundle="${bundles[0]}"
  cmp "$stage/kae" "$bundle/Contents/Helpers/kae"
  candidate_lock="$app_parent/.kagikae-install.lock"
  if [[ -L "$candidate_lock" ]] || ! /usr/bin/shlock -p "$$" -f "$candidate_lock"; then
    printf 'The kagikae app installation could not be locked at %s.\n' "$candidate_lock" >&2
    exit 73
  fi
  app_lock="$candidate_lock"
  xcrun --sdk macosx clang -fobjc-arc -Wall -Wextra -Werror -framework AppKit \
    prototypes/quota-desktop/native/index/install-app.m -o "$stage/install-app"
  if ! app_identity="$("$stage/install-app" stamp "$app")"; then
    printf 'Refusing to replace an unrecognized app at %s.\n' "$app" >&2
    exit 73
  fi
  if [[ "${app_identity##*/}" != absent ]]; then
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
  fi
  "$stage/install-app" prepare "$app" "$app_identity"
fi

"$stage/kae" __install --yes --source-kind local_build --destination "$destination"
if [[ -n "$app" ]]; then
  if ! cmp -s "$destination" "$bundle/Contents/Helpers/kae"; then
    printf 'kae CLI was installed, but its contents differ from the staged app. Rerun mise run install.\n' >&2
    exit 73
  fi
  status=0
  if [[ "${app_identity##*/}" != absent ]]; then
    keep_previous=true
  fi
  "$stage/install-app" place "$app" "$app_identity" "$bundle" || status=$?
  if [[ "$status" -ne 0 ]]; then
    if [[ "$status" -ne 78 && "$status" -lt 128 ]]; then
      keep_previous=false
    fi
    printf 'kae CLI was installed. The app update could not be confirmed. Rerun mise run install after checking the message above.\n' >&2
    exit "$status"
  fi
  "$stage/install-app" launch "$app" "$stage/menu-bar-ready" || status=$?
  if [[ "$status" -ne 0 ]]; then
    printf 'Both components were placed, but the menu bar did not start and completions were not refreshed. Rerun mise run install in a macOS desktop session.\n' >&2
    exit "$status"
  fi
  keep_previous=false
fi
"$destination" completion --refresh
