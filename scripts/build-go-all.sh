#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ANDROID_SDK="${ANDROID_HOME:-${HOME}/Library/Android/sdk}"
NDK_DIR="${ANDROID_NDK_HOME:-$(ls -d "$ANDROID_SDK"/ndk/* 2>/dev/null | sort -V | tail -n 1 || true)}"

cd "$ROOT"

echo "=== 1. Build macOS arm64 libkotocore.dylib ==="
MAC_OUT="$ROOT/build/native/macos"
mkdir -p "$MAC_OUT"
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
  CGO_LDFLAGS="-Wl,-install_name,@rpath/libkotocore.dylib" \
  go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$MAC_OUT/libkotocore.dylib" ./core/cabi
rm -f "$MAC_OUT/libkotocore.h"
xcrun dyld_info -exports "$MAC_OUT/libkotocore.dylib" | grep -E '_kotocore_(abi_version|invoke|free)'

echo "=== 2. Build Android 3-ABI libkotocore.so (16 KB page-aligned) ==="
if [[ -n "$NDK_DIR" && -d "$NDK_DIR/toolchains/llvm/prebuilt" ]]; then
  RAW_TOOLCHAIN="$(ls -d "$NDK_DIR"/toolchains/llvm/prebuilt/* | head -n 1)/bin"
  LINK_BASE="$(mktemp -d /tmp/kotocore-ndk.XXXXXX)"
  trap 'rm -rf "$LINK_BASE"' EXIT
  ln -s "$RAW_TOOLCHAIN" "$LINK_BASE/bin"
  TOOLCHAIN="$LINK_BASE/bin"
  JNILIBS="$ROOT/build/native/android/jniLibs"
  mkdir -p "$JNILIBS/arm64-v8a" "$JNILIBS/armeabi-v7a" "$JNILIBS/x86_64"

  CGO_ENABLED=1 GOOS=android GOARCH=arm64 \
    CC="$TOOLCHAIN/aarch64-linux-android24-clang" \
    CGO_LDFLAGS="-Wl,-z,max-page-size=16384" \
    go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$JNILIBS/arm64-v8a/libkotocore.so" ./core/cabi
  rm -f "$JNILIBS/arm64-v8a/libkotocore.h"

  CGO_ENABLED=1 GOOS=android GOARCH=arm GOARM=7 \
    CC="$TOOLCHAIN/armv7a-linux-androideabi24-clang" \
    CGO_LDFLAGS="-Wl,-z,max-page-size=16384" \
    go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$JNILIBS/armeabi-v7a/libkotocore.so" ./core/cabi
  rm -f "$JNILIBS/armeabi-v7a/libkotocore.h"

  CGO_ENABLED=1 GOOS=android GOARCH=amd64 \
    CC="$TOOLCHAIN/x86_64-linux-android24-clang" \
    CGO_LDFLAGS="-Wl,-z,max-page-size=16384" \
    go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$JNILIBS/x86_64/libkotocore.so" ./core/cabi
  rm -f "$JNILIBS/x86_64/libkotocore.h"
else
  echo "WARN: Android NDK not found; skipping Android .so build" >&2
fi

echo "=== 3. Build iOS CKotoCore.xcframework (iphoneos arm64 + iphonesimulator arm64) ==="
if [[ "$(uname -s)" == "Darwin" ]] && command -v xcodebuild >/dev/null 2>&1; then
  IOS_WORK="$ROOT/build/native/ios"
  rm -rf "$IOS_WORK"
  mkdir -p "$IOS_WORK/device" "$IOS_WORK/sim" "$IOS_WORK/headers"
  cp "$ROOT/include/kotocore.h" "$IOS_WORK/headers/kotocore.h"
  cat > "$IOS_WORK/headers/module.modulemap" <<'EOF'
module CKotoCore {
  header "kotocore.h"
  export *
}
EOF

  IOS_SDK="$(xcrun --sdk iphoneos --show-sdk-path)"
  SIM_SDK="$(xcrun --sdk iphonesimulator --show-sdk-path)"
  CLANG="$(xcrun --find clang)"

  CGO_ENABLED=1 GOOS=ios GOARCH=arm64 \
    CC="$CLANG" \
    CGO_CFLAGS="-isysroot $IOS_SDK -arch arm64 -miphoneos-version-min=16.0" \
    CGO_LDFLAGS="-isysroot $IOS_SDK -arch arm64 -miphoneos-version-min=16.0" \
    go build -buildmode=c-archive -trimpath -ldflags="-s -w" -o "$IOS_WORK/device/libkotocore.a" ./core/cabi
  rm -f "$IOS_WORK/device/libkotocore.h"

  CGO_ENABLED=1 GOOS=ios GOARCH=arm64 \
    CC="$CLANG" \
    CGO_CFLAGS="-isysroot $SIM_SDK -arch arm64 -mios-simulator-version-min=16.0" \
    CGO_LDFLAGS="-isysroot $SIM_SDK -arch arm64 -mios-simulator-version-min=16.0" \
    go build -buildmode=c-archive -trimpath -ldflags="-s -w" -o "$IOS_WORK/sim/libkotocore.a" ./core/cabi
  rm -f "$IOS_WORK/sim/libkotocore.h"

  xcodebuild -create-xcframework \
    -library "$IOS_WORK/device/libkotocore.a" -headers "$IOS_WORK/headers" \
    -library "$IOS_WORK/sim/libkotocore.a" -headers "$IOS_WORK/headers" \
    -output "$IOS_WORK/CKotoCore.xcframework"
fi

echo "=== 4. Build kotocore-mcp CLI ==="
mkdir -p "$ROOT/build/bin"
go build -trimpath -ldflags="-s -w" -o "$ROOT/build/bin/kotocore-mcp" ./cmd/kotocore-mcp

echo "=== Native Artifacts Summary ==="
find "$ROOT/build" -maxdepth 6 \( -name "*.so" -o -name "*.dylib" -o -name "*.a" -o -name "kotocore-mcp" \) -exec ls -lh {} +
