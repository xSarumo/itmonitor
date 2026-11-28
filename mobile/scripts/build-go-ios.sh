#!/usr/bin/env bash
set -euo pipefail
mobile="$(cd "$(dirname "$0")/.." && pwd)"
[[ $(uname -s) == Darwin ]] || { echo 'iOS needs macOS and Xcode' >&2; exit 1; }
platform="${PLATFORM_NAME:-iphoneos}"
output="${1:-$mobile/ios/Go/$platform}"
mkdir -p "$output"
cd "$mobile/.."
sdk="$(xcrun --sdk "$platform" --show-sdk-path)"
clang="$(xcrun --sdk "$platform" --find clang)"
case "$platform" in
    iphoneos) archs=(arm64); suffix='' ;;
    iphonesimulator) archs=(arm64 amd64); suffix=-simulator ;;
    *) echo "Unknown SDK: $platform" >&2; exit 1 ;;
esac
temp="$(mktemp -d)"
trap 'rm -rf "$temp"' EXIT
archives=()
for arch in "${archs[@]}"; do
    cpu="$arch"
    [[ "$arch" != amd64 ]] || cpu=x86_64
    archive="$temp/itmonitor-$arch.a"
    env GOOS=ios GOARCH="$arch" CGO_ENABLED=1 CC="$clang" \
        CGO_CFLAGS="-isysroot $sdk -target $cpu-apple-ios15.0$suffix" \
        CGO_LDFLAGS="-isysroot $sdk -target $cpu-apple-ios15.0$suffix" \
        go build -trimpath -buildvcs=false -buildmode=c-archive -o "$archive" ./cmd/itmonitorffi
    archives+=("$archive")
done
xcrun lipo -create "${archives[@]}" -output "$output/libitmonitor.a"
