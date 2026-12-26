#!/usr/bin/env bash
# Print a hash of every tracked file that TestScriptcSuite in js/ can read, so
# CI can tell that a commit leaves the library builds as they were.
#
# The files are the folders of the Go packages the test links, which hold the
# library, the compiler driver and the TypeScript they import, with the
# versions of everything outside the repository. The build compiles no C++, so
# the C++ under src/ does not count.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
module=$(go list -m)
packages=$(go list -deps -test -f '{{if .Module}}{{if .Module.Main}}{{.ImportPath}}{{end}}{{end}}' ./js)
mapfile -t folders < <(sed -n "s# .*##; s#^$module/##p" <<< "$packages" | grep -vE '\.test$|_test$' | sort -u)
git ls-files -s -- "${folders[@]}" go.mod go.sum package.json bun.lock .github/workflows/ci.yml \
  ':(exclude)src/**/*.cc' ':(exclude)src/**/*.h' | sha256sum | cut -d ' ' -f 1
