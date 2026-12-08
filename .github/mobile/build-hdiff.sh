#!/usr/bin/env bash
set -euo pipefail

output="${1:?HDiffPatch build directory required}"
dependency=host/android/app/src/main/cpp/hdiffpatch.cmake
url=$(awk '$1 == "URL" {print $2}' "$dependency")
checksum=$(awk -F= '/URL_HASH SHA256=/ {print $2}' "$dependency")
mkdir -p "$output"
curl --fail --silent --show-error --location --retry 3 "$url" -o "$output/source.tar.gz"
printf '%s  %s\n' "$checksum" "$output/source.tar.gz" | sha256sum --check
tar -xzf "$output/source.tar.gz" -C "$output" --strip-components=1
make -C "$output" -j "$(nproc)" DIR_DIFF=0 LDEF=0 ZLIB=2 LZMA=0 ZSTD=0 BSD=0 VCD=0 BZIP2=0 hdiffz hpatchz
