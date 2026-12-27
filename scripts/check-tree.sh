#!/usr/bin/env bash
# scripts/check-tree.sh
#
# Fails if the project tree in docs/reference/architecture.md lacks a package that the
# commands are built from, or names a path that does not exist. It does not check the
# descriptions, or packages that only tests use, such as dbtest and apitest.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
page=docs/reference/architecture.md

# The first code block under "## Project tree", with the folders of each line in front.
tree=$(awk '
  /^## / { section = ($0 == "## Project tree"); next }
  section && /^```/ { if (inside) exit; inside = 1; next }
  inside && NF {
    match($0, /^ */); depth = RLENGTH / 2
    parent[depth + 1] = parent[depth] $1
    print parent[depth] $1
  }' "$page")
[[ -n $tree ]] || { echo "$page has no code block under ## Project tree" >&2; exit 1; }

fail=0
module=$(go list -m)
# Assigned first, not piped into the loop: set -e then stops if go list fails.
pkgs=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' . ./cmd/...)

while read -r pkg; do
  [[ $pkg == "$module"/* ]] || continue
  dir=${pkg#"$module"/}/
  grep -qxF -- "$dir" <<< "$tree" && continue
  echo "$dir is not in the project tree of $page: add it there"
  fail=1
done <<< "$pkgs"

while read -r path; do
  [[ $path == *"<"* || -e $path ]] && continue # migrations/<dialect>/ stands for several
  echo "$path is in the project tree of $page, but does not exist"
  fail=1
done <<< "$tree"

exit "$fail"
