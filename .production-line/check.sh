#!/usr/bin/env bash
# The quality gates of this project. It must fail if one of them fails or cannot run.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

# need <tool>…: stops if one is not installed, so that no gate is skipped silently.
need() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null || { echo "check: $tool is not installed" >&2; exit 1; }
  done
}

# make lint skips golangci-lint with only a message if it is not installed.
need git go make golangci-lint docker node npm

make tidy-check
make lint
make alerts
make cover-check
make web-check build
make manual manual-check
