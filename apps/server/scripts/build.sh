#!/bin/sh
# Builds the binary with the web app embedded; turbo builds @fidus/web first.
set -eu
cd "$(dirname "$0")/.."
rm -rf internal/web/dist/app
cp -R ../web/dist internal/web/dist/app
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/assistant ./cmd/assistant
