#!/usr/bin/env bash
# Runs an image with the compose files, as a user would, and checks that it works:
#
#   scripts/smoke.sh <image> [sqlite|postgres|mysql]
#
# SMOKE_QUICK=1 only checks that it starts and answers, for a platform that has to be
# emulated: choose it with DOCKER_DEFAULT_PLATFORM. Each run is a compose project of its
# own on a free port, removed at the end, so several can run at once.
set -euo pipefail

image=${1:?usage: scripts/smoke.sh <image> [sqlite|postgres|mysql]}
database=${2:-sqlite}
cd "$(dirname "${BASH_SOURCE[0]}")/.."
root=$PWD

work=$(mktemp -d)
password="Smoke-$RANDOM$RANDOM-pass!"
SETUP_TOKEN="smoke-token-$RANDOM$RANDOM$RANDOM"
export SETUP_TOKEN MUSEION_PORT=0 MUSEION_BIND=127.0.0.1 DB_PASSWORD="db-$password"

cat >"$work/image.yaml" <<YAML
services:
  migrate: {image: "$image", pull_policy: missing}
  server: {image: "$image", pull_policy: missing}
YAML
files=(-f "$root/compose.yaml")
if [[ $database != sqlite ]]; then files+=(-f "$root/compose.$database.yaml"); fi
# Without the .env of the developer.
compose=(docker compose --env-file /dev/null --project-directory "$root" -p "museion-smoke-$database-$$"
  "${files[@]}" -f "$work/image.yaml")

# shellcheck disable=SC2329 # called by the trap
finish() {
  status=$?
  if ((status != 0)); then
    echo "FAILED ($database), logs:"
    "${compose[@]}" logs --no-color || true
  fi
  "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap finish EXIT

step() { echo "[$database] $*"; }
fail() { echo "[$database] $*" >&2; exit 1; }

up() {
  "${compose[@]}" up -d --wait --wait-timeout 180 --quiet-pull 2>"$work/up" || { cat "$work/up"; fail "compose up"; }
  base="http://$("${compose[@]}" port server 8000)"
}

# request <wanted status> <curl arguments>: the body goes to $work/body.
request() {
  local want=$1 got
  shift
  got=$(curl -sS --max-time 30 -o "$work/body" -w '%{http_code}' "$@") || fail "curl $*"
  [[ $got == "$want" ]] || fail "status $got, want $want: $(head -c 500 "$work/body")"
}
# guide <section>: runs the commands of docs/reference/backup.md, except those for another database, in
# $work, and with the compose project of this run.
guide() (
  commands=$(awk -v section="## $1" -v database="$database" '
    /^```/ {code = !code; if (!code) skip = 0; next}
    !code && /^#/ {found = $0 == section}
    !code && /^For (PostgreSQL|MySQL):$/ {skip = index(tolower($2), database) != 1}
    code && found && !skip' "$root/docs/reference/backup.md")
  [[ -n $commands ]] || fail "no commands under $1 in docs/reference/backup.md"
  # shellcheck disable=SC2329 # called by the commands
  docker() {
    if [[ $1 == compose ]]; then shift; set -- "${compose[@]:1}" "$@"; fi
    command docker "$@"
  }
  export COMPOSE_PROGRESS=quiet
  cd "$work"
  eval "$commands"
)
field() { jq -er "$1" "$work/body" || fail "no $1 in $(head -c 500 "$work/body")"; }

step "start on an empty volume"
up
request 200 "$base/health/db"
request 200 "$base/"
grep -q 'id="root"' "$work/body" || fail "missing web app"
request 200 "$base/setup"
[[ $(field .needs_setup) == true ]] || fail "needs_setup is not true"

step "the image has every migration"
"${compose[@]}" run --rm --no-deps migrate migrate status 2>/dev/null | tr -d '\r' | sort >"$work/got"
for f in migrations/"$database"/*.up.sql; do echo "applied $(basename "$f" .up.sql)"; done | sort >"$work/want"
diff "$work/want" "$work/got" || fail "the migrations are not those of the repository"

if [[ -n ${SMOKE_QUICK:-} ]]; then step "ok (quick)"; exit 0; fi

step "register the first account"
account() { jq -n --arg p "$password" --arg t "$1" '{username:"owner",email:"owner@example.com",password:$p,setup_token:$t}'; }
request 403 "$base/auth/register" -d "$(account '')"
request 201 "$base/auth/register" -d "$(account "$SETUP_TOKEN")"
[[ $(field .role) == sudo ]] || fail "the first account is not sudo"
request 200 "$base/auth/login" -d "$(account '' | jq '{username,password}')"
auth="Authorization: Bearer $(field .token)"

step "upload a book and open its signed links"
sample=bruno/samples/sample.cbz
request 201 "$base/library/books/upload" -H "$auth" -F "file=@$sample"
book=$(field '.results[0].book_id')
# The cover is made after the upload, and the book has no link to it until then.
for ((i = 0; ; i++)); do
  request 200 "$base/library/books/$book" -H "$auth"
  if jq -e .cover_url "$work/body" >/dev/null; then break; fi
  ((i < 30)) || fail "no cover after 30 seconds"
  sleep 1
done
file_url=$(field .file_url) cover_url=$(field .cover_url)
request 200 "$base$cover_url"
[[ $(head -c 2 "$work/body" | od -An -tx1 | tr -d ' ') == ffd8 ]] || fail "the cover is not a JPEG"
check_file() {
  request 200 "$base$file_url"
  cmp "$sample" "$work/body" || fail "the file is not the one uploaded"
}
check_file

step "the container is not root and logs no secrets"
id=$("${compose[@]}" ps -q server)
[[ $(docker top "$id" -eo pid,uid | awk 'NR > 1 {print $2}' | sort -u) == 65532 ]] || fail "the server does not run as nonroot"
check_logs() {
  "${compose[@]}" logs --no-color >"$work/logs"
  grep -qF 'route="GET /library/books/{id}/file"' "$work/logs" || fail "the requests are not in the logs"
  for secret in 'sig=' "$password" "$SETUP_TOKEN" "$DB_PASSWORD"; do
    if grep -qF -- "$secret" "$work/logs"; then fail "a secret is in the logs"; fi
  done
}
check_logs

step "the data survives down and up"
"${compose[@]}" down >/dev/null 2>&1
up
request 200 "$base/library/books/$book" -H "$auth"
file_url=$(field .file_url)
check_file
check_logs

step "the backup guide brings back a deleted book"
guide Backup
up
request 204 -X DELETE "$base/library/books/$book" -H "$auth"
request 404 "$base/library/books/$book" -H "$auth"
check_restore() {
  guide Restore
  up
  id=$("${compose[@]}" ps -q server)
  [[ -z $(docker run --rm --volumes-from "$id" alpine find /data ! -user 65532) ]] || fail "the server does not own its files"
  request 200 "$base/library/books/$book" -H "$auth"
  file_url=$(field .file_url)
  check_file
}
check_restore

step "and on a new machine"
"${compose[@]}" down -v >/dev/null 2>&1
check_restore

step "stop"
id=$("${compose[@]}" ps -q server)
"${compose[@]}" stop server >/dev/null 2>&1
code=$(docker inspect -f '{{.State.ExitCode}}' "$id")
[[ $code == 0 ]] || fail "exit code $code after a stop, want 0"

step ok
