#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
export ANDROID_HOME="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Android/Sdk}}"
adb="$ANDROID_HOME/platform-tools/adb"
serial="${1:-${ANDROID_SERIAL:-10.0.0.174:16384}}"
if [[ "$serial" == *:* ]]; then
    "$adb" connect "$serial"
fi
abi=$("$adb" -s "$serial" shell getprop ro.product.cpu.abi)
if [[ "${abi%$'\r'}" != x86_64 ]]; then
    echo "Expected an x86_64 MuMu device at $serial, got $abi" >&2
    exit 1
fi

mkdir -p dist
output="$PWD/dist/onecha-x86_64.apk"
work=$(mktemp -d "$PWD/dist/mumu.XXXXXXXX")
trap 'rm -rf "$work"' EXIT

# Onix regenerates project files during packaging. Build a snapshot including local edits.
python3 scripts/update_models.py --allow-stale
rsync -a --exclude=/.git --exclude=/dist ./ "$work/onecha/"
cd "$work/onecha"

# Onix v0.10.1 hardcodes ARM64 in its Android packager. Adapt a private copy.
module=github.com/onix-engine/onix
go mod download "$module"
engine=$(go list -m -f '{{.Dir}}' "$module")
rsync -a --chmod=u+w "$engine/" "$work/onix/"
sed -i '
    s|jniLibs/arm64-v8a|jniLibs/x86_64|
    /"GOOS=android"/s/GOARCH=arm64/GOARCH=amd64/
    s/aarch64-linux-android/x86_64-linux-android/g
' "$work/onix/editor/build.go"
go mod edit -replace "$module=$work/onix"
export ORG_GRADLE_PROJECT_onechaAbi=x86_64
go run -mod=mod ./.github/mobile -models-ready android

unsigned=dist/android/app/build/outputs/apk/release/app-release-unsigned.apk
"$ANDROID_HOME/build-tools/35.0.0/apksigner" sign \
    --ks "$HOME/.android/debug.keystore" --ks-key-alias androiddebugkey \
    --ks-pass pass:android --key-pass pass:android --v4-signing-enabled false \
    --out "$work/onecha-x86_64.apk" "$unsigned"
mv "$work/onecha-x86_64.apk" "$output"
echo "Installing $output on $serial"
"$adb" -s "$serial" install -r --abi x86_64 "$output"
