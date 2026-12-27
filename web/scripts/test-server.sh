#!/usr/bin/env bash
set -eu
root=$(cd .. && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
export PORT=$((${E2E_PORT:-38764}+1)) DB_DRIVER=sqlite DATA_DIR="$work/data" DB_NAME="$work/test.db" SETUP_TOKEN=browser-test-token
"$root/bin/museion" migrate up
openssl req -x509 -newkey rsa:2048 -nodes -subj "/CN=127.0.0.1" -addext "subjectAltName=IP:127.0.0.1" -keyout key.pem -out cert.pem -days 1 2>cert.log
node "$root/web/scripts/test-tls.mjs" &
"$root/bin/museion"
