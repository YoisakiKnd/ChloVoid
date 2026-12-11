#!/usr/bin/env bash
set -euo pipefail

core_dir="$(cd "$(dirname "$0")" && pwd)"
package_dir="$core_dir/../ios-swift/Frameworks"
target_dir="${CARGO_TARGET_DIR:-$core_dir/target}"
if [[ "$target_dir" != /* ]]; then
  target_dir="$(pwd)/$target_dir"
fi
export CARGO_TARGET_DIR="$target_dir"

if [[ "$(uname -s)" != Darwin ]]; then
  printf '%s\n' 'Use macOS to generate the Swift bindings or build for iOS.' >&2
  exit 1
fi

bindings_only=false
case "${1:-}" in
  "") ;;
  --bindings-only) bindings_only=true ;;
  *) printf '%s\n' 'Usage: build-ios.sh [--bindings-only]' >&2; exit 2 ;;
esac
if ! "$bindings_only"; then
  if ! xcodebuild -version >/dev/null 2>&1 ||
     ! xcrun --sdk iphoneos --show-sdk-path >/dev/null 2>&1 ||
     ! xcrun --sdk iphonesimulator --show-sdk-path >/dev/null 2>&1; then
    printf '%s\n' 'A full Xcode installation selected with xcode-select, with iPhoneOS and iPhoneSimulator SDKs, is required.' >&2
    exit 1
  fi
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$core_dir"
cargo build --locked --features bindgen
"$target_dir/debug/uniffi-bindgen" generate --library "$target_dir/debug/libchlovoid_core.dylib" \
  --language swift --out-dir "$work/bindings"
mkdir -p "$work/headers"
cp "$work/bindings/ChloVoidCoreFFI.h" "$work/headers/"
cp "$work/bindings/ChloVoidCoreFFI.modulemap" "$work/headers/module.modulemap"
swiftc -typecheck -module-cache-path "$target_dir/swift-module-cache" -I "$work/headers" "$work/bindings/ChloVoidCore.swift"

if "$bindings_only"; then
  mkdir -p "$target_dir/swift-bindings"
  cp "$work/bindings/"* "$target_dir/swift-bindings/"
  printf 'Swift bindings: %s/swift-bindings\n' "$target_dir"
  exit 0
fi

export IPHONEOS_DEPLOYMENT_TARGET=17.0
build_target() {
  local target="$1" sdk="$2"
  env SDKROOT="$(xcrun --sdk "$sdk" --show-sdk-path)" \
    cargo build --locked --release --target "$target" --lib
}
build_target aarch64-apple-ios iphoneos
build_target aarch64-apple-ios-sim iphonesimulator
build_target x86_64-apple-ios iphonesimulator
xcrun lipo -create \
  "$target_dir/aarch64-apple-ios-sim/release/libchlovoid_core.a" \
  "$target_dir/x86_64-apple-ios/release/libchlovoid_core.a" \
  -output "$work/libchlovoid_core.a"
xcodebuild -create-xcframework \
  -library "$target_dir/aarch64-apple-ios/release/libchlovoid_core.a" -headers "$work/headers" \
  -library "$work/libchlovoid_core.a" -headers "$work/headers" \
  -output "$work/ChloVoidCore.xcframework"

mkdir -p "$package_dir/Sources/ChloVoidCore"
cp "$work/bindings/ChloVoidCore.swift" "$package_dir/Sources/ChloVoidCore/"
rm -rf "$package_dir/ChloVoidCore.xcframework"
mv "$work/ChloVoidCore.xcframework" "$package_dir/"
cp "$core_dir/../ios-swift/Package.swift.template" "$package_dir/Package.swift"
printf 'iOS Swift package: %s\n' "$package_dir"
