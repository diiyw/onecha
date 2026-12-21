#!/usr/bin/env bash
set -euo pipefail

root="$PWD"
host="$root/dist/ios/host"
output="$root/dist/release"
# Existing signed installations must keep their bundle identifier.
bundle_id="${IOS_BUNDLE_ID:-dev.onix.onecha}"
version="${ONEACH_VERSION:-${ONECHA_VERSION:?}}"
build_number="${ONEACH_IOS_BUILD:-${ONECHA_IOS_BUILD:?}}"
work=$(mktemp -d)
keychain="$work/oneach.keychain-db"
profile=""
cleanup() {
    if [[ -e "$keychain" ]]; then
        security delete-keychain "$keychain"
    fi
    if [[ -n "$profile" ]]; then
        rm -f "$profile"
    fi
    rm -rf "$work"
}
trap cleanup EXIT
mkdir -p "$output" "$work/Payload"

signing=(CODE_SIGNING_ALLOWED=NO)
ipa=oneach-unsigned.ipa
if [[ -n "${IOS_P12_BASE64:-}" || -n "${IOS_PROFILE_BASE64:-}" ]]; then
    : "${IOS_P12_BASE64:?}" "${IOS_PROFILE_BASE64:?}"
    printf '%s' "$IOS_P12_BASE64" | base64 -D > "$work/certificate.p12"
    printf '%s' "$IOS_PROFILE_BASE64" | base64 -D > "$work/profile.mobileprovision"
    security cms -D -i "$work/profile.mobileprovision" > "$work/profile.plist"
    team=$(/usr/libexec/PlistBuddy -c 'Print :TeamIdentifier:0' "$work/profile.plist")
    uuid=$(/usr/libexec/PlistBuddy -c 'Print :UUID' "$work/profile.plist")
    password=$(openssl rand -hex 24)
    security create-keychain -p "$password" "$keychain"
    security set-keychain-settings -lut 21600 "$keychain"
    security unlock-keychain -p "$password" "$keychain"
    security import "$work/certificate.p12" -P "${IOS_P12_PASSWORD:-}" -A -t cert -f pkcs12 -k "$keychain"
    security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" "$keychain"
    security list-keychains -d user -s "$keychain" "$HOME/Library/Keychains/login.keychain-db"
    identity=$(security find-identity -v -p codesigning "$keychain" | awk 'NR == 1 && $1 == "1)" {print $2}')
    : "${identity:?No iOS signing identity found in the certificate}"
    profile_dir="$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles"
    mkdir -p "$profile_dir"
    profile="$profile_dir/$uuid.mobileprovision"
    cp "$work/profile.mobileprovision" "$profile"
    signing=(CODE_SIGN_STYLE=Manual "DEVELOPMENT_TEAM=$team" "PROVISIONING_PROFILE=$uuid" "CODE_SIGN_IDENTITY=$identity")
    ipa=oneach.ipa
fi

cd "$host"
xcodegen generate
xcodebuild -project Oneach.xcodeproj -scheme Oneach -configuration Release \
    -sdk iphoneos -destination 'generic/platform=iOS' -derivedDataPath "$work/build" \
    ARCHS=arm64 "PRODUCT_BUNDLE_IDENTIFIER=$bundle_id" \
    "MARKETING_VERSION=$version" "CURRENT_PROJECT_VERSION=$build_number" \
    "${signing[@]}" build

app="$work/build/Build/Products/Release-iphoneos/Oneach.app"
if [[ "$ipa" == oneach.ipa ]]; then
    codesign --verify --strict "$app"
    if [[ "${IOS_OTA_ENABLED:-false}" == true ]]; then
        python3 "$root/.github/mobile/release.py" ota "$work/profile.plist" "$app/Info.plist" "$output"
    fi
fi
mv "$app" "$work/Payload/Oneach.app"
ditto -c -k --keepParent "$work/Payload" "$output/$ipa"
