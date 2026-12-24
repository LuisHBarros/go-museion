#!/usr/bin/env bash
# Prints the tag that a release is compared with, or nothing for the first release:
# scripts/previous-tag.sh <tag>
set -euo pipefail

tag=${1:?usage: scripts/previous-tag.sh <tag>}
cd "$(dirname "${BASH_SOURCE[0]}")/.."

flags=(--tags --abbrev=0 --match 'v*.*.*')
# Whoever upgrades to a stable version comes from the last stable one, not from a
# pre-release.
if [[ $tag != *-* ]]; then flags+=(--exclude '*-*'); fi
git describe "${flags[@]}" "$tag^" 2>/dev/null || true
