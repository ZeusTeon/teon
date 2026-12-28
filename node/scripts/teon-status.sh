#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEON_HOME=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
DATA_DIR="$TEON_HOME/data"
ENV_FILE="$TEON_HOME/.env"
APP_PID_FILE="$DATA_DIR/teon-app.pid"
COMET_PID_FILE="$DATA_DIR/cometbft.pid"
port=${TEON_PORT:-8080}

status_for() {
	label=$1
	pid_file=$2
	if [ ! -f "$pid_file" ]; then
		echo "$label: not running"
		return
	fi
	pid=$(cat "$pid_file" 2>/dev/null || true)
	if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
		echo "$label: running (PID $pid)"
	else
		echo "$label: not running (stale PID file)"
	fi
}

if [ -f "$ENV_FILE" ]; then
	env_port=$(awk -F= '$1 == "TEON_PORT" { print $2; exit }' "$ENV_FILE")
	if [ -n "$env_port" ]; then
		port=$env_port
	fi
fi

status_for "TEON application" "$APP_PID_FILE"
status_for "CometBFT" "$COMET_PID_FILE"

if command -v curl >/dev/null 2>&1; then
	echo "Readiness:"
	curl -sS "http://127.0.0.1:$port/health/ready" || true
	echo
fi
