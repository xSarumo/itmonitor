#!/usr/bin/env bash
set -euo pipefail
mobile="$(cd "$(dirname "$0")/.." && pwd)"
sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
ndk="${ANDROID_NDK_HOME:-$sdk/ndk/28.2.13676358}"
case "$(uname -s)" in Linux) host=linux-x86_64;; Darwin) host=darwin-x86_64;; *) echo 'Use Linux or macOS to compile the Go library' >&2; exit 1;; esac
bin="$ndk/toolchains/llvm/prebuilt/$host/bin"
cd "$mobile/.."
for entry in 'arm64 arm64-v8a aarch64-linux-android' 'amd64 x86_64 x86_64-linux-android'; do
    read -r arch abi triple <<< "$entry"
    out="$mobile/android/app/src/main/jniLibs/$abi"
    mkdir -p "$out"
    env GOOS=android GOARCH="$arch" CGO_ENABLED=1 CC="$bin/${triple}24-clang" \
        go build -trimpath -buildvcs=false -buildmode=c-shared -o "$out/libitmonitor.so" ./cmd/itmonitorffi
    rm "$out/libitmonitor.h"
done
