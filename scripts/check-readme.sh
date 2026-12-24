#!/usr/bin/env bash
# scripts/check-readme.sh
#
# Fails if the project tree in the README lacks a package that the commands are built
# from, or names a path that does not exist. It does not check the descriptions, the
# rest of the README, or packages that only tests use, such as dbtest and apitest.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

# The first code block under "## Architecture", with the folders of each line in front.
tree=$(awk '
  /^## / { section = ($0 == "## Architecture"); next }
  section && /^```/ { if (inside) exit; inside = 1; next }
  inside && NF {
    match($0, /^ */); depth = RLENGTH / 2
    parent[depth + 1] = parent[depth] $1
    print parent[depth] $1
  }' README.md)
[[ -n $tree ]] || { echo "README.md has no project tree under ## Architecture" >&2; exit 1; }

fail=0
module=$(go list -m)
# Assigned first, not piped into the loop: set -e then stops if go list fails.
pkgs=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' . ./cmd/...)

while read -r pkg; do
  [[ $pkg == "$module"/* ]] || continue
  dir=${pkg#"$module"/}/
  grep -qxF -- "$dir" <<< "$tree" && continue
  echo "$dir is not in the project tree of README.md: add it there"
  fail=1
done <<< "$pkgs"

while read -r path; do
  [[ $path == *"<"* || -e $path ]] && continue # migrations/<dialect>/ stands for several
  echo "$path is in the project tree of README.md, but does not exist"
  fail=1
done <<< "$tree"

exit "$fail"
