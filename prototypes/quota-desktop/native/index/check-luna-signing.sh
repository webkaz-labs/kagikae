#!/usr/bin/env bash
# Inspect a signed macOS bundle before the Luna registration storage trial.
set -euo pipefail
export LC_ALL=C

bundle_id=dev.kagikae.quota-prototype
if [[ $# -ne 1 || "${1:-}" != /* || ! -d "${1:-}" ]]; then
  printf 'usage: %s /absolute/path/to/kagikae.app\n' "$0" >&2
  exit 64
fi
platform="$(uname -s)"
if [[ "$platform" != Darwin ]]; then
  printf 'Luna signing inspection requires macOS\n' >&2
  exit 69
fi

bundle="$1"
if ! actual_id="$(/usr/bin/plutil -extract CFBundleIdentifier raw -expect string "$bundle/Contents/Info.plist" 2>/dev/null)" ||
  [[ "$actual_id" != "$bundle_id" ]]; then
  printf 'Luna signing preflight: unexpected bundle identifier\n' >&2
  exit 1
fi
if ! /usr/bin/codesign --verify --deep --strict "$bundle" >/dev/null 2>&1; then
  printf 'Luna signing preflight: bundle signature failed verification\n' >&2
  exit 1
fi
if ! /usr/bin/codesign --verify --strict -R="identifier \"$bundle_id\"" "$bundle" >/dev/null 2>&1; then
  printf 'Luna signing preflight: unexpected signing identifier\n' >&2
  exit 1
fi
if ! app_id="$(/usr/bin/codesign --display --entitlements - --xml "$bundle" 2>/dev/null |
  /usr/bin/plutil -extract 'com\.apple\.application-identifier' raw -expect string - 2>/dev/null)" ||
  [[ ! "$app_id" =~ ^[A-Z0-9]{10}\.dev\.kagikae\.quota-prototype$ ]]; then
  printf 'Luna signing preflight: expected a concrete application identifier entitlement\n' >&2
  exit 1
fi
if ! /usr/bin/codesign --verify --strict -R='anchor apple generic' "$bundle" >/dev/null 2>&1; then
  printf 'Luna signing preflight: signing chain is not anchored by Apple\n' >&2
  exit 1
fi

printf 'Luna signing preflight passed. Data Protection Keychain access still requires an in-app trial.\n'
