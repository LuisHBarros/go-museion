#!/usr/bin/env bash
# scripts/check-modules.sh
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

root="$(go list -m)/internal/modules/"
fail=0

# Assigned first, not piped into the loop: set -e then stops if go list fails.
pkgs=$(go list -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./internal/modules/...)

while read -r pkg imports; do
  from=${pkg#"$root"}; from=${from%%/*}
  for imp in $imports; do
    [[ $imp == "$root"* ]] || continue
    rest=${imp#"$root"}; to=${rest%%/*}; sub=${rest#"$to"}
    [[ $to == "$from" ]] && continue
    [[ $sub == /api || $sub == /api/* ]] && continue
    echo "$pkg imports $imp: use $root$to/api"
    fail=1
  done
done <<< "$pkgs"

exit "$fail"
