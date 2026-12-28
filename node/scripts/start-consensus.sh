#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEON_HOME=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
ENV_FILE="$TEON_HOME/.env"

if [ -f "$ENV_FILE" ]; then
	set -a
	# The operator-owned file contains simple KEY=value entries.
	. "$ENV_FILE"
	set +a
fi

COMET_HOME=${TEON_COMETBFT_HOME:-./data/cometbft}
case "$COMET_HOME" in
	/*) ;;
	*) COMET_HOME="$TEON_HOME/$COMET_HOME" ;;
esac

cd "$TEON_HOME"
exec "$TEON_HOME/bin/cometbft" start --home "$COMET_HOME"
