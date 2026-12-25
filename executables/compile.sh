#!/usr/bin/env bash
#
# compile.sh  -  Cross-platform compile script for ee14filter
#
# Builds native executables for:
#   - Windows (amd64, 386)
#   - Linux   (amd64, arm64 [Raspberry Pi 4/5 64-bit], arm [Raspberry Pi 3/Zero])
#   - macOS   (amd64 [Intel], arm64 [Apple Silicon])
#
# Prerequisites:
#   - Go toolchain installed and on PATH (go 1.20+)
#
# Usage:
#   ./compile.sh                # uses the directory containing this script
#   ./compile.sh /path/to/project

set -euo pipefail

# ---- resolve project root ----------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="${1:-$SCRIPT_DIR/..}"
SOURCE="$PROJECT_ROOT/main.go"
OUT_ROOT="$SCRIPT_DIR"

if [[ ! -f "$SOURCE" ]]; then
    echo "ERROR: Source file not found: $SOURCE" >&2
    exit 1
fi

if ! command -v go >/dev/null 2>&1; then
    echo "ERROR: Go is not installed or not on PATH." >&2
    exit 1
fi

# Note: GOARM is only relevant for GOARCH=arm

cd "$PROJECT_ROOT"

# ---- Windows -----------------------------------------------------------------
echo "[1/8] Building Windows amd64 ..."
mkdir -p "$OUT_ROOT/windows/amd64"
GOOS=windows GOARCH=amd64 go build -o "$OUT_ROOT/windows/amd64/ee14filter.exe" "$SOURCE"
cp -f "$OUT_ROOT/windows/amd64/ee14filter.exe" "$PROJECT_ROOT/ee14filter.exe"

echo "[2/8] Building Windows 386 ..."
mkdir -p "$OUT_ROOT/windows/386"
GOOS=windows GOARCH=386 go build -o "$OUT_ROOT/windows/386/ee14filter.exe" "$SOURCE"

# ---- Linux -------------------------------------------------------------------
echo "[3/8] Building Linux amd64 ..."
mkdir -p "$OUT_ROOT/linux/amd64"
GOOS=linux GOARCH=amd64 go build -o "$OUT_ROOT/linux/amd64/ee14filter" "$SOURCE"

echo "[4/8] Building Linux arm64 (Raspberry Pi 4/5 64-bit) ..."
mkdir -p "$OUT_ROOT/linux/arm64"
GOOS=linux GOARCH=arm64 go build -o "$OUT_ROOT/linux/arm64/ee14filter" "$SOURCE"

echo "[5/8] Building Linux arm v7 (Raspberry Pi 3/Zero 32-bit) ..."
mkdir -p "$OUT_ROOT/linux/arm"
GOOS=linux GOARCH=arm GOARM=7 go build -o "$OUT_ROOT/linux/arm/ee14filter" "$SOURCE"

# ---- macOS -------------------------------------------------------------------
echo "[6/8] Building macOS amd64 (Intel) ..."
mkdir -p "$OUT_ROOT/macos/amd64"
GOOS=darwin GOARCH=amd64 go build -o "$OUT_ROOT/macos/amd64/ee14filter" "$SOURCE"

echo "[7/8] Building macOS arm64 (Apple Silicon) ..."
mkdir -p "$OUT_ROOT/macos/arm64"
GOOS=darwin GOARCH=arm64 go build -o "$OUT_ROOT/macos/arm64/ee14filter" "$SOURCE"

# ---- done --------------------------------------------------------------------
echo "[8/8] All builds complete."
echo
echo "Executables are in:"
echo "  $PROJECT_ROOT/ee14filter.exe"
echo "  $OUT_ROOT/windows/amd64/ee14filter.exe"
echo "  $OUT_ROOT/windows/386/ee14filter.exe"
echo "  $OUT_ROOT/linux/amd64/ee14filter"
echo "  $OUT_ROOT/linux/arm64/ee14filter   (Raspberry Pi 4/5 64-bit)"
echo "  $OUT_ROOT/linux/arm/ee14filter      (Raspberry Pi 3/Zero 32-bit)"
echo "  $OUT_ROOT/macos/amd64/ee14filter    (macOS Intel)"
echo "  $OUT_ROOT/macos/arm64/ee14filter    (macOS Apple Silicon)"



