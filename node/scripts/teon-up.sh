#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEON_HOME=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
ENV_FILE="$TEON_HOME/.env"
ENV_EXAMPLE="$TEON_HOME/env.example"
DATA_DIR="$TEON_HOME/data"
APP_PID_FILE="$DATA_DIR/teon-app.pid"
COMET_PID_FILE="$DATA_DIR/cometbft.pid"
APP_LOG_FILE="$DATA_DIR/teon-app.log"
COMET_LOG_FILE="$DATA_DIR/cometbft.log"

env_value() {
	key=$1
	if [ -f "$ENV_FILE" ]; then
		awk -F= -v key="$key" '$1 == key { print $2; exit }' "$ENV_FILE"
	fi
}

absolute_path() {
	case "$1" in
		/*) printf '%s\n' "$1" ;;
		*) printf '%s/%s\n' "$TEON_HOME" "$1" ;;
	esac
}

random_secret() {
	if command -v openssl >/dev/null 2>&1; then
		openssl rand -hex 32
		return
	fi
	if command -v uuidgen >/dev/null 2>&1; then
		{
			uuidgen
			uuidgen
		} | tr -d '-\n'
		return
	fi
	dd if=/dev/urandom bs=32 count=1 2>/dev/null | od -An -tx1 | tr -d ' \n'
}

running_pid() {
	pid_file=$1
	if [ ! -f "$pid_file" ]; then
		return 1
	fi
	pid=$(cat "$pid_file" 2>/dev/null || true)
	[ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}

stop_started_processes() {
	if running_pid "$COMET_PID_FILE"; then
		kill "$(cat "$COMET_PID_FILE")" 2>/dev/null || true
	fi
	if running_pid "$APP_PID_FILE"; then
		kill "$(cat "$APP_PID_FILE")" 2>/dev/null || true
	fi
	rm -f "$COMET_PID_FILE" "$APP_PID_FILE"
}

if [ ! -f "$ENV_EXAMPLE" ] && [ -f "$TEON_HOME/.env.example" ]; then
	ENV_EXAMPLE="$TEON_HOME/.env.example"
fi

if [ ! -f "$ENV_FILE" ] && [ -f "$TEON_HOME/VERSION" ] && [ -f "$TEON_HOME/networks/teon-mainnet/network.json" ]; then
	"$TEON_HOME/bin/teonctl" join-network --network "$TEON_HOME/networks/teon-mainnet/network.json" --output "$TEON_HOME"
fi

if [ ! -f "$ENV_FILE" ]; then
	admin_token=$(random_secret)
	node_id="node-$(hostname 2>/dev/null || echo local)-$(date +%s)"
	port=${TEON_PORT:-8080}

	if [ -f "$ENV_EXAMPLE" ]; then
		awk \
			-v admin_token="$admin_token" \
			-v node_id="$node_id" \
			-v port="$port" \
			'BEGIN { FS = OFS = "=" }
			$1 == "TEON_PORT" { print $1, port; next }
			$1 == "TEON_ADMIN_TOKEN" { print $1, admin_token; next }
			$1 == "TEON_NODE_ID" { print $1, node_id; next }
			$1 == "TEON_SERVER_URL" { print $1, "http://localhost:" port; next }
			{ print }' "$ENV_EXAMPLE" > "$ENV_FILE"
	else
		{
			echo "TEON_PORT=$port"
			echo "TEON_NETWORK_ID=teon-localnet"
			echo "TEON_PRODUCTION=false"
			echo "TEON_CONSENSUS_MODE=cometbft"
			echo "TEON_NODE_ID=$node_id"
			echo "TEON_SERVER_URL=http://localhost:$port"
			echo "TEON_ADMIN_TOKEN=$admin_token"
			echo "TEON_PROJECT_DIR=."
			echo "TEON_DATA_DIR=./data/teon"
			echo "TEON_COMETBFT_HOME=./data/cometbft"
			echo "TEON_COMETBFT_ABCI_ADDRESS=tcp://127.0.0.1:26658"
			echo "TEON_COMETBFT_RPC_URL=http://127.0.0.1:26657"
		} > "$ENV_FILE"
	fi
	chmod 0600 "$ENV_FILE"
	echo "Created $ENV_FILE with generated local secrets."
fi

mkdir -p "$DATA_DIR"

consensus_mode=${TEON_CONSENSUS_MODE:-$(env_value TEON_CONSENSUS_MODE)}
if [ -z "$consensus_mode" ]; then
	consensus_mode=legacy
fi

if running_pid "$APP_PID_FILE"; then
	if [ "$consensus_mode" != "cometbft" ] || running_pid "$COMET_PID_FILE"; then
		echo "TEON node is already running."
		exit 0
	fi
	echo "TEON application is running without CometBFT. Run teon-down.sh before restarting."
	exit 1
fi
rm -f "$APP_PID_FILE"
if running_pid "$COMET_PID_FILE"; then
	echo "CometBFT is running without the TEON application. Run teon-down.sh before restarting."
	exit 1
fi
rm -f "$COMET_PID_FILE"

if [ "$consensus_mode" = "cometbft" ]; then
	if [ ! -x "$TEON_HOME/bin/cometbft" ] || [ ! -x "$TEON_HOME/bin/teonctl" ]; then
		echo "CometBFT or teonctl binary is missing. Rebuild or use a complete release archive."
		exit 1
	fi
	comet_home_value=${TEON_COMETBFT_HOME:-$(env_value TEON_COMETBFT_HOME)}
	if [ -z "$comet_home_value" ]; then
		comet_home_value=./data/cometbft
	fi
	comet_home=$(absolute_path "$comet_home_value")
	if [ ! -f "$comet_home/config/genesis.json" ]; then
		production=${TEON_PRODUCTION:-$(env_value TEON_PRODUCTION)}
		if [ "$production" = "true" ]; then
			echo "Production startup refused: deploy this validator's generated data/cometbft bundle first."
			exit 1
		fi
		network_id=${TEON_NETWORK_ID:-$(env_value TEON_NETWORK_ID)}
		if [ -z "$network_id" ]; then
			network_id=teon-localnet
		fi
		"$TEON_HOME/bin/teonctl" init-local --home "$comet_home" --network-id "$network_id"
	fi
fi

nohup "$SCRIPT_DIR/start-server.sh" >> "$APP_LOG_FILE" 2>&1 &
app_pid=$!
echo "$app_pid" > "$APP_PID_FILE"

if [ "$consensus_mode" = "cometbft" ]; then
	sleep 0.25
	if ! kill -0 "$app_pid" 2>/dev/null; then
		rm -f "$APP_PID_FILE"
		echo "TEON application exited during startup:"
		tail -n 40 "$APP_LOG_FILE" 2>/dev/null || true
		exit 1
	fi
	nohup "$SCRIPT_DIR/start-consensus.sh" >> "$COMET_LOG_FILE" 2>&1 &
	comet_pid=$!
	echo "$comet_pid" > "$COMET_PID_FILE"
fi

port=${TEON_PORT:-$(env_value TEON_PORT)}
if [ -z "$port" ]; then
	port=8080
fi

count=0
while [ "$count" -lt 120 ]; do
	if ! kill -0 "$app_pid" 2>/dev/null; then
		echo "TEON application exited during startup:"
		tail -n 40 "$APP_LOG_FILE" 2>/dev/null || true
		stop_started_processes
		exit 1
	fi
	if [ "$consensus_mode" = "cometbft" ] && ! kill -0 "$comet_pid" 2>/dev/null; then
		echo "CometBFT exited during startup:"
		tail -n 60 "$COMET_LOG_FILE" 2>/dev/null || true
		stop_started_processes
		exit 1
	fi
	if command -v curl >/dev/null 2>&1 &&
		curl -fsS "http://127.0.0.1:$port/health/ready" >/dev/null 2>&1; then
		echo "TEON node is ready on http://127.0.0.1:$port."
		echo "Application PID: $app_pid"
		if [ "$consensus_mode" = "cometbft" ]; then
			echo "CometBFT PID: $comet_pid"
		fi
		echo "Logs: $APP_LOG_FILE"
		if [ "$consensus_mode" = "cometbft" ]; then
			echo "Consensus logs: $COMET_LOG_FILE"
		fi
		echo "Stop: $SCRIPT_DIR/teon-down.sh"
		if [ -f "$TEON_HOME/web/index.html" ]; then
			echo "Web Wallet: http://127.0.0.1:$port/"
		fi
		exit 0
	fi
	count=$((count + 1))
	sleep 0.25
done

echo "Startup timed out before readiness was confirmed."
stop_started_processes
exit 1
