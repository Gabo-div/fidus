#!/bin/sh
# Runs the server with live reload, or the given command, with local development settings.
set -eu
cd "$(dirname "$0")/.."
. scripts/env.sh
if [ "$#" -gt 0 ]; then
  exec "$@"
fi
exec go tool -modfile=tools/go.mod air -c .air.toml
