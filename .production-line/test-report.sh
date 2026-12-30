#!/usr/bin/env bash
# The test report of this project: runs all its tests and writes one result for each to the file
# $PL_TEST_REPORT, which the caller sets. The exit code does not matter.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

: "${PL_TEST_REPORT:?is not set}"

need() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null || { echo "test-report: $tool is not installed" >&2; exit 1; }
  done
}
need git go make jq node npm docker

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
results=$work/results

# Go. A test that started and has no end, as after a panic, and a package that fails without a
# failed test, as one that does not build, are errors.
go test -json ./... -race -count=1 >"$work/go.json" || true
jq -rn '
  [inputs | select(.Action == "run" or .Action == "pass" or .Action == "fail" or .Action == "skip")] as $all
  | ($all | map(select(.Test != null)) | group_by([.Package, .Test]) | map({
      package: .[0].Package, test: .[0].Test,
      result: ((map(select(.Action != "run")) | last | .Action) // "none")})) as $tests
  | ($tests[] | "\({pass: "passed", fail: "failed", skip: "skipped", none: "error"}[.result])\t\(.package).\(.test)"),
    ($all[] | select(.Test == null and .Action == "fail") | .Package as $p
      | select(any($tests[]; .package == $p and (.result == "fail" or .result == "none")) | not)
      | "error\t\($p)")
' "$work/go.json" >"$results"

# The unit tests of the web app.
npm ci --prefix web --no-audit --no-fund >&2
(cd web && ./node_modules/.bin/vitest run src --reporter=json --outputFile="$work/web.json" >&2) || true
jq -r --arg root "$PWD/" '
  .testResults[] | (.name | ltrimstr($root)) as $file
  | if (.assertionResults | length) == 0 then "error\t\($file)"
    else .assertionResults[]
      | "\({passed: "passed", failed: "failed"}[.status] // "skipped")\t\($file): \(.fullName)"
    end
' "$work/web.json" >>"$results"

# The tests that are scripts, one result for each.
suite() { # suite <ID> <command>…
  local id=$1
  shift
  if "$@" >&2; then printf 'passed\t%s\n' "$id"; else printf 'failed\t%s\n' "$id"; fi >>"$results"
}
suite scripts/release-notes_test.sh ./scripts/release-notes_test.sh
suite deploy/prometheus/alerts_test.yml make alerts

{ cat "$results"; echo complete; } >"$PL_TEST_REPORT"
