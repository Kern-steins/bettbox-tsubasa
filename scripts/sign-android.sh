#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob
files=(Bettbox/dist/*.apk)
[[ ${#files[@]} == 1 ]] || { echo "::error::Expected exactly one APK"; exit 1; }
if [[ -z "$KEYSTORE_B64" && -z "$STORE_PASS" && -z "$SIGNER_SHA256" ]]; then
  echo "::notice::Unconfigured fork, keeping Bettbox's temporary debug signature."
  exit 0
fi
if [[ -z "$KEYSTORE_B64" || -z "$STORE_PASS" || ! "$SIGNER_SHA256" =~ ^[a-f0-9]{64}$ ]]; then
  echo "::error::Incomplete Android signing configuration"
  exit 1
fi
umask 077
store="$(mktemp "$RUNNER_TEMP/signing-XXXXXXXX")"
trap 'rm -f -- "$store"' EXIT
printf '%s' "$KEYSTORE_B64" | base64 --decode > "$store"
unset KEYSTORE_B64
"$ANDROID_HOME/build-tools/36.0.0/apksigner" sign \
  --ks "$store" --ks-type PKCS12 --ks-key-alias bettbox-tsubasa \
  --ks-pass env:STORE_PASS --key-pass env:STORE_PASS \
  --v4-signing-enabled false "${files[0]}"
