#!/usr/bin/env bash
# Optional helper build: installed Apple SDK only; all artifacts stay in explicit output.
set -euo pipefail
if [[ $# -ne 1 ]]; then
  printf 'usage: %s /absolute/output-directory\n' "$0" >&2
  exit 64
fi
case "$1" in
  /*) ;;
  *) printf 'output directory must be absolute\n' >&2; exit 64 ;;
esac
if [[ "$(uname -s)" != Darwin ]]; then
  printf 'the topic helper requires macOS and an installed Apple SDK\n' >&2
  exit 69
fi
architecture="$(uname -m)"
case "$architecture" in
  arm64|x86_64) ;;
  *) printf 'unsupported Apple helper architecture\n' >&2; exit 69 ;;
esac
sdk_version="$(xcrun --sdk macosx --show-sdk-version)"
sdk_major="${sdk_version%%.*}"
case "$sdk_major" in
  ''|*[!0-9]*) printf 'could not determine Apple SDK version\n' >&2; exit 69 ;;
esac
if [[ "$sdk_major" -lt 26 ]]; then
  printf 'the topic helper requires Apple SDK 26 or newer\n' >&2
  exit 69
fi
source_dir="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"
mkdir -p -- "$1/module-cache"
xcrun --sdk macosx swiftc -parse-as-library -module-cache-path "$1/module-cache" \
  -target "$architecture-apple-macos13.0" "$source_dir/TopicHelper.swift" \
  -o "$1/kagikae-topic-helper"
