#!/usr/bin/env bash
# Build the files of one version into dist/: the Windows game server's archive
# and the command line for every platform, which embeds the built library.
# Usage: scripts/dist.sh VERSION, such as v0.1.9 or master-0123456789ab.
set -euo pipefail
version=${1:?name the version to build}
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$repo"
mkdir -p dist

# check_pe_imports verifies that a Windows PE binary imports only standard
# Windows system DLLs (plus wasmtime.dll when dynamically referenced) and zero
# MinGW/MSYS/libgcc/libwinpthread runtime DLLs.
check_pe_imports() {
  local program=$1
  local dumper=""
  if command -v objdump >/dev/null 2>&1; then
    dumper=objdump
  elif command -v llvm-objdump >/dev/null 2>&1; then
    dumper=llvm-objdump
  else
    echo "error: objdump or llvm-objdump is required to verify PE imports of $program" >&2
    return 1
  fi
  local imports
  imports=$("$dumper" -p "$program" | sed -n 's/^.*DLL Name: //p' | tr -d '\r')
  local allowed='^(kernel32|user32|gdi32|advapi32|shell32|ole32|oleaut32|ws2_32|bcrypt|bcryptprimitives|userenv|crypt32|iphlpapi|ntdll|msvcrt|ucrtbase|winmm|dbghelp|psapi|secur32|rpcrt4|comctl32|imm32|version|setupapi|shlwapi|uxtheme|dwmapi|synchronization|wasmtime|(lib)?(modlock_sdk|protobuf|abseil_dll)|vcruntime140(_1)?|msvcp140(_[0-9]+)?|api-ms-win-(core|crt)-[a-z0-9-]+)\.dll$'
  local unexpected
  unexpected=$(grep -viE "$allowed" <<< "$imports" || true)
  if [ -z "$imports" ] || [ -n "$unexpected" ]; then
    echo "error: $program imports unexpected DLLs: ${unexpected:-none}" >&2
    return 1
  fi
  echo "ok: $program imports only allowed Windows DLLs"
}

# The game server, as the command line downloads it.
scripts/proton-build.sh
for bin in build-proton/sdk/bin/*.exe build-proton/sdk/bin/*.dll; do
  [ -f "$bin" ] || continue
  check_pe_imports "$bin"
done
rm -f dist/modlock-host-windows-x64.zip
(cd build-proton/sdk/bin && zip -r "$repo/dist/modlock-host-windows-x64.zip" .)

# The library, then the command line that embeds it. The Windows command line
# downloads SDL3, which it reads controllers through, on first use.
go run -tags=library ./cmd/modlock-gen library
for target in windows/amd64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os=${target%/*}
  arch=${target#*/}
  name="modlock-$os-$arch"
  if [ "$os" = windows ]; then name="$name.exe"; fi
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
    -ldflags "-X main.Version=$version" -o "dist/$name" ./cmd/modlock
  # Pure Go (CGO_ENABLED=0) binaries cannot import C/MinGW runtime DLLs and
  # emit a PE import table layout that GNU objdump does not enumerate.
done
