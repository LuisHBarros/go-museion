#!/usr/bin/env bash
# Runs the tests that need PostgreSQL or MySQL, whose names end in Dialect, and fails if
# one was skipped or none ran: go test alone passes then. Name the server in the
# TEST_DB_ variables, see internal/platform/db/dbtest:
#
#   TEST_DB_DRIVER=postgres TEST_DB_PASSWORD=test scripts/check-dialect-tests.sh
#
# Not seen: a skipped test with another name.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
log=$(mktemp)
trap 'rm -f "$log"' EXIT

# -count=1: a cached result says nothing about this server.
go test ./... -race -timeout 5m -count=1 -v -run Dialect | tee "$log"

fail=0
if grep -E -- '--- SKIP: [^ ]*Dialect' "$log" >&2; then
  echo "the tests above were skipped, but must run on ${TEST_DB_DRIVER:-a server, named in TEST_DB_DRIVER}" >&2
  fail=1
fi
# Only the end of the name counts: TestDialectUpsert runs without a server.
if ! grep -qE -- '--- PASS: Test[^ /]*Dialect ' "$log"; then
  echo "no test whose name ends in Dialect ran: were they renamed?" >&2
  fail=1
fi
exit "$fail"
