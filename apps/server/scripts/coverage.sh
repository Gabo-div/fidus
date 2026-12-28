#!/bin/sh
# Runs the tests with coverage and fails when the total drops below MIN_COVERAGE percent.
set -eu
cd "$(dirname "$0")/.."
MIN_COVERAGE="${MIN_COVERAGE:-70}"
mkdir -p coverage
# SQLite is slow under the race detector, so a busy machine can need more than the default 10 minutes.
go test -race -timeout 40m -covermode=atomic -coverprofile=coverage/coverage.out ./...
go tool cover -html=coverage/coverage.out -o coverage/index.html
total=$(go tool cover -func=coverage/coverage.out | awk '/^total:/ { sub("%", "", $3); print $3 }')
echo "Go coverage: ${total}% (minimum ${MIN_COVERAGE}%)"
awk -v t="$total" -v m="$MIN_COVERAGE" 'BEGIN { exit (t + 0 >= m + 0) ? 0 : 1 }' || {
  echo "Go coverage is below ${MIN_COVERAGE}%" >&2
  exit 1
}
