#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

echo "=== [E1-E10] Go Eval Suite (-race) ==="
go test -v -race ./...

echo ""
echo "=== [E4] Go Dependency Allowlist Check (Official MCP Go SDK only) ==="
DIRECT_DEPS="$(go list -m -f '{{if not .Indirect}}{{if not .Main}}{{.Path}}{{end}}{{end}}' all | sed '/^$/d')"
BAD_DEPS="$(echo "$DIRECT_DEPS" | grep -Ev '^(github\.com/modelcontextprotocol/go-sdk|golang\.org/x/oauth2)$' || true)"
if [[ -n "$BAD_DEPS" ]]; then
  echo "FAIL: unexpected direct dependency in go.mod:" >&2
  echo "$BAD_DEPS" >&2
  exit 1
fi
echo "PASS: go.mod contains only official MCP Go SDK + golang.org/x/oauth2"

echo ""
echo "=== [E4] Go Benchmarks & Allocation Profile ==="
go test -bench=. -benchmem -benchtime=250ms ./pkg/kotocore

echo ""
echo "=== [E4] Stripped Native Binary Build & Size Check ==="
bash "$ROOT/scripts/build-go-native.sh"
if [[ "$(uname -s)" == "Darwin" ]]; then
  BYTES="$(stat -f%z "$ROOT/build/native/macos/libkotocore.dylib")"
else
  BYTES="$(stat -c%s "$ROOT/build/native/linux/libkotocore.so")"
fi
MIB="$(awk "BEGIN {printf \"%.2f\", $BYTES / (1024*1024)}")"
echo "Native shared library size: ${MIB} MiB (${BYTES} bytes)"
if (( BYTES > 8 * 1024 * 1024 )); then
  echo "FAIL: native library exceeded 8 MiB budget (${MIB} MiB)" >&2
  exit 1
fi

echo ""
echo "=== [E5] Apple SwiftPM Tests (Native Swift -> Go C-ABI + Pure-Swift LiveActivity/Session Kits) ==="
if command -v swift >/dev/null 2>&1; then
  (cd "$ROOT/apple" && swift test)
else
  echo "SKIP: swift toolchain not installed"
fi

echo ""
echo "=== [E5] Public Hygiene Check (Zero Shizuku / Zero Hidden Audio Injection / Zero Flutter Core Coupling) ==="
if grep -RInE 'shizuku|MODE_CALL_REDIRECT|AudioPolicy|getCallUplinkInjectionAudioTrack|getCallDownlinkExtractionAudioRecord|flutter/' \
    "$ROOT/pkg" "$ROOT/core" "$ROOT/include" "$ROOT/apple" "$ROOT/android" >/dev/null 2>&1; then
  echo "FAIL: forbidden private/platform term found in KotoCore public surface!" >&2
  grep -RInE 'shizuku|MODE_CALL_REDIRECT|AudioPolicy|getCallUplinkInjectionAudioTrack|getCallDownlinkExtractionAudioRecord|flutter/' \
    "$ROOT/pkg" "$ROOT/core" "$ROOT/include" "$ROOT/apple" "$ROOT/android" || true
  exit 1
fi
echo "PASS: zero Shizuku, zero call injection, zero Flutter core coupling"
echo ""
echo "ALL KOTOCORE EVAL GATES (E1-E10) PASSED!"
