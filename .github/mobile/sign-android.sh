#!/usr/bin/env bash
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
build_tools="${ANDROID_HOME:?}/build-tools/35.0.0"
unsigned=dist/android/app/build/outputs/apk/release/app-release-unsigned.apk
output=dist/release/onecha.apk
mkdir -p "$(dirname "$output")"

if [[ -n "${ANDROID_KEYSTORE_BASE64:-}" ]]; then
    printf '%s' "$ANDROID_KEYSTORE_BASE64" | base64 --decode > "$work/onecha.jks"
    : "${ANDROID_KEY_ALIAS:?}" "${ANDROID_KEYSTORE_PASSWORD:?}"
    export ANDROID_KEY_PASSWORD="${ANDROID_KEY_PASSWORD:-$ANDROID_KEYSTORE_PASSWORD}"
elif [[ "${GITHUB_EVENT_NAME:-}" == push ]]; then
    echo "Configure the permanent Android signing key before publishing a release." >&2
    exit 1
else
    export ANDROID_KEY_ALIAS=onecha-test
    export ANDROID_KEYSTORE_PASSWORD=onecha-test
    export ANDROID_KEY_PASSWORD=onecha-test
    keytool -genkeypair -keystore "$work/onecha.jks" -alias "$ANDROID_KEY_ALIAS" \
        -storepass "$ANDROID_KEYSTORE_PASSWORD" -keypass "$ANDROID_KEY_PASSWORD" \
        -keyalg RSA -keysize 2048 -validity 30 -dname "CN=Onecha CI Test"
fi

"$build_tools/apksigner" sign --ks "$work/onecha.jks" --ks-key-alias "$ANDROID_KEY_ALIAS" \
    --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD \
    --v4-signing-enabled false --out "$output" "$unsigned"
"$build_tools/apksigner" verify --verbose "$output"
"$build_tools/zipalign" -c -P 16 4 "$output"
