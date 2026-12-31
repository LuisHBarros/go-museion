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
cat <<EOF
Back up first. In a folder that the installer made, \`museion update\` copies the database
itself, but not the books, nor a database on a server that the installer did not start. Run
it on the machine of the server, with the program of this release:

\`\`\`sh
url=https://github.com/LuisHBarros/go-museion/releases/download/$tag
curl -fLO \$url/museion-linux-amd64 -fLO \$url/SHA256SUMS &&   # or museion-linux-arm64
  sha256sum -c --ignore-missing SHA256SUMS &&
  chmod +x museion-linux-amd64 &&
  ./museion-linux-amd64 update
\`\`\`

For any other installation, set \`MUSEION_VERSION\` to \`${tag#v}\` if your \`.env\` has an exact
version, and run \`docker compose pull && docker compose up -d\`. See
[Upgrades](https://github.com/LuisHBarros/go-museion/blob/$tag/docs/reference/deployment.md#upgrades).

EOF

previous=$(./scripts/previous-tag.sh "$tag")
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
