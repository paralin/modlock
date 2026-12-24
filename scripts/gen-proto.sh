#!/usr/bin/env bash
# Generate Go/TypeScript protocols and C++ messages exported by the SDK DLL,
# then the mod libraries' calls from them.
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ -e vendor ]]; then
  echo 'Generation needs an unvendored checkout; retain or relocate vendor first.' >&2
  exit 1
fi

# Protoc needs the vendored schemas, not a module whose every package resolves:
# one may import code this script has yet to generate.
GOFLAGS=-mod=mod go mod vendor -e
trap 'rm -rf vendor' EXIT

aptre() {
  GOFLAGS=-mod=mod go run -mod=mod -tags=purego github.com/aperturerobotics/common/cmd/aptre generate "$@"
}

aptre --rpc none --language cpp --language go --language ts \
  --targets './src/geometry/*.proto' --targets './src/wasm/*.proto' --targets './src/wasm/*/*.proto' \
  --targets './src/host_app/control/*.proto' "$@"

aptre --rpc none --language cpp \
  --targets './src/camera/*.proto' --targets './src/gameinterop/engine/*.proto' \
  --targets './src/gameinterop/signatures/*.proto' --targets './src/gamedata/*.proto'

aptre --rpc none --language go --language ts \
  --targets './publish/*.proto' --targets './cli/*.proto' --targets './mod/spot/*.proto' \
  --targets './internal/studio/*.proto'

aptre --rpc none --language go --targets './sandbox/*.proto'
aptre --rpc starpc --language go --targets './internal/daemon/*.proto'
aptre --rpc starpc --language go --targets './peernet/*.proto'
aptre --rpc starpc --language go --targets './controllers/*.proto'
aptre --rpc none --language cpp --language go --targets './src/host_app/dump/*.proto'

python3 scripts/restore-proto-exports.py

GOFLAGS=-mod=mod go run -tags=purego ./cmd/modlock-gen all
clang-format -i src/wasm/host_service.gen.h
