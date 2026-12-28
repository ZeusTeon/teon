#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEON_HOME=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
DATA_DIR="$TEON_HOME/data"
APP_PID_FILE="$DATA_DIR/teon-app.pid"
COMET_PID_FILE="$DATA_DIR/cometbft.pid"
LEGACY_PID_FILE="$DATA_DIR/teon-node.pid"

stop_process() {
	label=$1
	pid_file=$2
	if [ ! -f "$pid_file" ]; then
		echo "$label: not running."
		return 0
	fi
	pid=$(cat "$pid_file" 2>/dev/null || true)
	if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
		rm -f "$pid_file"
		echo "$label: stale PID file removed."
		return 0
	fi

	kill "$pid"
	count=0
	while kill -0 "$pid" 2>/dev/null; do
		count=$((count + 1))
		if [ "$count" -gt 100 ]; then
			echo "$label did not stop within 10 seconds. PID: $pid"
			return 1
		fi
		sleep 0.1
	done
	rm -f "$pid_file"
	echo "$label: stopped."
}

result=0
stop_process "CometBFT" "$COMET_PID_FILE" || result=1
stop_process "TEON application" "$APP_PID_FILE" || result=1
if [ -f "$LEGACY_PID_FILE" ]; then
	stop_process "Legacy TEON node" "$LEGACY_PID_FILE" || result=1
fi
exit "$result"
