#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEON_HOME=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

cd "$TEON_HOME"

export TEON_PROJECT_DIR="${TEON_PROJECT_DIR:-$TEON_HOME}"

exec "$TEON_HOME/bin/teon-client"
