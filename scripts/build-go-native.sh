#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

OS="$(uname -s)"
ARCH="$(uname -m)"
if [[ "$OS" == "Darwin" ]]; then
  OUT_DIR="$ROOT/build/native/macos"
  OUT_LIB="$OUT_DIR/libkotocore.dylib"
  mkdir -p "$OUT_DIR"
  CGO_ENABLED=1 CGO_LDFLAGS="-Wl,-install_name,@rpath/libkotocore.dylib" \
    go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$OUT_LIB" ./core/cabi
  rm -f "$OUT_DIR/libkotocore.h"
else
  OUT_DIR="$ROOT/build/native/linux"
  OUT_LIB="$OUT_DIR/libkotocore.so"
  mkdir -p "$OUT_DIR"
  CGO_ENABLED=1 \
    go build -buildmode=c-shared -trimpath -ldflags="-s -w" -o "$OUT_LIB" ./core/cabi
  rm -f "$OUT_DIR/libkotocore.h"
fi

echo "Built $OUT_LIB ($(ls -lh "$OUT_LIB" | awk '{print $5}'))"
