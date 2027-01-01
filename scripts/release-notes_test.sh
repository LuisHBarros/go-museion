#!/usr/bin/env bash
# Tests release-notes.sh and previous-tag.sh on copies in a temporary repository.
set -euo pipefail

# Set in a git hook, for example: git would then use the real repository.
# shellcheck disable=SC2046 # one word for each variable
unset $(git rev-parse --local-env-vars)
# No signing, hooks or default branch from this machine.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com

cd "$(dirname "${BASH_SOURCE[0]}")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/scripts" "$work/migrations/sqlite"
cp ./*.sh "$work/scripts/"
cd "$work"
git -c init.defaultBranch=main init -q

# release <tag> [migration]: a commit, with a new migration if there is one, and its tag.
release() {
  if [[ -n ${2:-} ]]; then touch "migrations/sqlite/$2.up.sql"; fi
  git add .
  git commit -q --allow-empty -m "$1"
  git tag -a "$1" -m "$1"
}
release v0.9.0-rc.1 0010_first
release v0.9.0
release v1.0.0-rc.1 0011_second
release v1.0.0-rc.2 0012_third
release v1.0.0
release v1.0.1

fail=0
# check <tag> <previous tag> <end of the notes>
check() {
  local got want block
  got=$(./scripts/release-notes.sh "$1")
  # For a folder of the installer, the program of this same release: "latest" is never a
  # pre-release, and is another one later. Its name is chosen once: on arm64, only bin changes.
  # For the other installations, the steps by hand.
  for want in installer "/releases/download/$1" bin=museion-linux-amd64 museion-linux-arm64 \
    "\$url/\$bin" "chmod +x \$bin" "./\$bin update" \
    "ack up" "docker compose pull && docker compose up -d"; do
    [[ $got == *"$want"* ]] || { printf 'notes of %s:\n%s\nwant in them: %s\n' "$1" "$got" "$want"; fail=1; }
  done
  # zsh has comments off when typed into: it runs the # after bin=, and bin stays empty.
  block=$(sed -n '/^```sh$/,/^```$/p' <<<"$got")
  [[ $block == *bin=* && $block != *"#"* ]] ||
    { printf 'notes of %s:\n%s\nwant commands without a comment\n' "$1" "$got"; fail=1; }
  [[ $got == *"$3" ]] || { printf 'notes of %s:\n%s\nwant at the end:\n%s\n' "$1" "$got" "$3"; fail=1; }
  got=$(./scripts/previous-tag.sh "$1") || fail=1
  [[ $got == "$2" ]] || { echo "tag before $1: '$got', want '$2'"; fail=1; }
}
added() {
  printf 'New migrations since %s. To go back to it, roll them back or restore the backup:\n\n' "$1"
  printf -- "- \`%s\`\n" "${@:2}"
}

check v0.9.0-rc.1 "" "This is the first release."
check v0.9.0 "" "This is the first release."
check v1.0.0-rc.1 v0.9.0 "$(added v0.9.0 0011_second)"
check v1.0.0-rc.2 v1.0.0-rc.1 "$(added v1.0.0-rc.1 0012_third)"
# From the last stable version: nobody has to install the pre-releases.
check v1.0.0 v0.9.0 "$(added v0.9.0 0011_second 0012_third)"
check v1.0.1 v1.0.0 "No new migrations since v1.0.0."

exit "$fail"
