#!/usr/bin/env bash
# build.sh — build gosrv, driver and goscape-cli from this tree into $WORK/bin.
set -euo pipefail
. "$(dirname "$0")/env.sh"
cd "$ROOT"
CGO_ENABLED=0 go build -o "$WORK/bin/" ./tools/serverdiff/cmd/gosrv ./tools/serverdiff/cmd/driver ./cmd/goscape-cli
