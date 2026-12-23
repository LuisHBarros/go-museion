#!/usr/bin/env bash
# Prints the upgrade notes of a release: scripts/release-notes.sh <tag>
set -euo pipefail

tag=${1:?usage: scripts/release-notes.sh <tag>}
cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo "## Upgrade notes"
echo
if [[ $tag == v0.* ]]; then
  echo "Before 1.0, a minor version may break the API."
  echo
fi
echo "Back up first, then run \`docker compose pull && docker compose up -d\`."
echo

previous=$(git describe --tags --abbrev=0 --match 'v*.*.*' "$tag^" 2>/dev/null || true)
if [[ -z $previous ]]; then
  echo "This is the first release."
  exit 0
fi
added=$(git diff --diff-filter=A --name-only "$previous" "$tag" -- 'migrations/sqlite/*.up.sql')
if [[ -z $added ]]; then
  echo "No new migrations since $previous."
  exit 0
fi
echo "New migrations since $previous. To go back to it, roll them back or restore the backup:"
echo
while read -r file; do echo "- \`$(basename "$file" .up.sql)\`"; done <<< "$added"
