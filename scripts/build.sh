#!/bin/sh
# Build both binaries into the repository root. Run from anywhere.
set -eu
cd "$(dirname "$0")/.."
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
go build -o kronach .
go build -o kronachd ./cmd/kronachd
