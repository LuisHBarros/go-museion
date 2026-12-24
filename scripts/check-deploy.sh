#!/usr/bin/env bash
# Checks the files that build, run and release the image: scripts/check-deploy.sh
#
# Each check also fails if it finds nothing to look at: its pattern no longer matches.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
shopt -s nullglob

fail=0
report() { echo "$*" >&2; fail=1; }

# Docker before version 25 refuses a file with this key.
composes=(compose*.yaml)
if ((${#composes[@]} == 0)); then
  report "no compose*.yaml found: correct the pattern in scripts/check-deploy.sh"
else
  while IFS=: read -r file line _; do
    [[ -n $file ]] || continue
    report "$file:$line: start_interval needs Docker 25: remove it"
  done <<< "$(grep -HnE '^[^#]*start_interval' "${composes[@]}")"
fi

# An older Go in the image cannot build the module.
go=$(sed -nE 's/^go ([0-9.]+).*/\1/p' go.mod)
[[ -n $go ]] || report "no go line found in go.mod: correct the pattern in scripts/check-deploy.sh"
images=$(grep -nE '^FROM .*golang' Dockerfile) || report "no golang image found in the Dockerfile: correct the pattern in scripts/check-deploy.sh"
while IFS=: read -r line image; do
  [[ -n $line ]] || continue
  version=$(sed -nE 's/.*golang:([0-9.]+).*/\1/p' <<< "$image")
  [[ $version == "$go" ]] || report "Dockerfile:$line: Go ${version:-without a version}, but go.mod has $go: use golang:$go-alpine"
done <<< "$images"

# A tag or branch of an action can move to other code; a commit cannot.
uses=$(grep -rnE '^[^#]*uses["'\'']? *:' .github/workflows) || report "no uses: found in .github/workflows: correct the pattern in scripts/check-deploy.sh"
while IFS=: read -r file line use; do
  [[ -n $file ]] || continue
  grep -qE 'uses["'\'']? *: *["'\'']?(\./|[^"'\'' #]+@[0-9a-f]{40}(["'\'' ,}]|$))' <<< "$use" && continue
  report "$file:$line: ${use#"${use%%[![:space:]]*}"}: use the full commit, with the version in a comment"
done <<< "$uses"

# Compose only passes the variables that it lists; the others in .env do nothing.
# Not seen: a variable that is missing from .env.example too.
names=$(grep -oE '^#? *[A-Z][A-Z0-9_]*=' .env.example | tr -d '#= ' | sort -u) || report "no variables found in .env.example: correct the pattern in scripts/check-deploy.sh"
for name in $names; do
  grep -qE "^ +$name:" "${composes[@]}" /dev/null && continue
  report "$name is in .env.example, but no compose file passes it to the server: add it to environment in compose.yaml"
done

exit "$fail"
