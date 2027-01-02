#!/bin/sh
set -eu

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
NETWORK_ID=teon-bft-four-node
SERVE_WEB=false
HYBRID=false
RATE_LIMIT=600
umask 077
case "${1:-}" in
	--serve) SERVE_WEB=true ;;
	--hybrid) HYBRID=true; NETWORK_ID=teon-pq-test-v1 ;;
	"") ;;
	*) echo "Usage: $0 [--serve|--hybrid]" >&2; exit 2 ;;
esac
if [ "${TEON_BFT_BENCH:-0}" = 1 ] && [ "$SERVE_WEB" = false ]; then RATE_LIMIT=10000; fi

unset TEON_ADMIN_TOKEN TEON_BLOCKCHAIN_PATH TEON_TX_ARCHIVE_DIR TEON_WALLET_DIR TEON_PEERS_PATH

for command in curl grep sed; do
	if ! command -v "$command" >/dev/null 2>&1; then
		echo "$command is required" >&2
		exit 1
	fi
done
for binary in teon-server teon-client teonctl cometbft; do
	if [ ! -x "$ROOT_DIR/bin/$binary" ]; then
		echo "Missing bin/$binary. Run make build first." >&2
		exit 1
	fi
done

mkdir -p "$ROOT_DIR/.cache"
if [ "$SERVE_WEB" = true ]; then
	RUNTIME_DIR="$ROOT_DIR/.cache/testnet"
elif [ -n "${TEON_BFT_TEST_DIR:-}" ]; then
	RUNTIME_DIR=$TEON_BFT_TEST_DIR
	if [ "$(dirname -- "$RUNTIME_DIR")" != "$ROOT_DIR/.cache" ]; then
		echo "TEON_BFT_TEST_DIR must be a new direct child of $ROOT_DIR/.cache" >&2
		exit 1
	fi
else
	RUNTIME_DIR="$ROOT_DIR/.cache/bft-four-node"
fi
# Never delete an existing directory or read PID files from a previous run.
mkdir "$RUNTIME_DIR" || {
	echo "Run directory already exists. Check for an active session: $RUNTIME_DIR" >&2
	exit 1
}
NETWORK_DIR="$RUNTIME_DIR/network"

node_ip() {
	echo "127.0.0.1"
}

api_port() {
	echo "$((28080 + $1))"
}

rpc_port() {
	echo "$((26750 + $1))"
}

abci_port() {
	echo "$((26850 + $1))"
}

p2p_port() {
	echo "$((26950 + $1))"
}

pid_file() {
	echo "$RUNTIME_DIR/$1-$2.pid"
}

stop_process() {
	file=$1
	if [ ! -f "$file" ]; then
		return
	fi
	pid=$(cat "$file" 2>/dev/null || true)
	if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi
	rm -f "$file"
}

stop_node() {
	index=$1
	stop_process "$(pid_file comet "$index")"
	stop_process "$(pid_file app "$index")"
}

cleanup() {
	trap '' INT TERM HUP
	for index in 1 2 3 4 5; do
		stop_node "$index"
	done
	rm -rf -- "$RUNTIME_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP

start_app() {
	index=$1
	ip=$(node_ip "$index")
	port=$(api_port "$index")
	rpc=$(rpc_port "$index")
	abci=$(abci_port "$index")
	node_root="$NETWORK_DIR/validator-$index"
	env -i PATH="$PATH" HOME="$RUNTIME_DIR" \
	TEON_PROJECT_DIR="$node_root" \
	TEON_DATA_DIR="$node_root/data/teon" \
	TEON_PORT="$port" \
	TEON_BIND_ADDRESS="$ip" \
	TEON_NETWORK_ID="$NETWORK_ID" \
	TEON_PRODUCTION=true \
	TEON_RATE_LIMIT_PER_MINUTE="$RATE_LIMIT" \
	TEON_CONSENSUS_MODE=cometbft \
	TEON_COMETBFT_ABCI_ADDRESS="tcp://$ip:$abci" \
	TEON_COMETBFT_RPC_URL="http://$ip:$rpc" \
	TEON_SERVE_WEB="$SERVE_WEB" \
	TEON_WEB_DIR="$ROOT_DIR/../web" \
	TEON_PUBLIC_URL="http://$ip:$port" \
	"$ROOT_DIR/bin/teon-server" > "$RUNTIME_DIR/app-$index.log" 2>&1 &
	echo "$!" > "$(pid_file app "$index")"
}

start_comet() {
	index=$1
	ip=$(node_ip "$index")
	rpc=$(rpc_port "$index")
	abci=$(abci_port "$index")
	p2p=$(p2p_port "$index")
	peers=""
	for other in 1 2 3 4; do
		if [ "$other" -eq "$index" ]; then
			continue
		fi
		peer_id=$(cat "$RUNTIME_DIR/node-$other.id")
		peer="$peer_id@$ip:$(p2p_port "$other")"
		if [ -z "$peers" ]; then
			peers=$peer
		else
			peers="$peers,$peer"
		fi
	done
	"$ROOT_DIR/bin/cometbft" start \
		--home "$NETWORK_DIR/validator-$index/data/cometbft" \
		--proxy_app "tcp://$ip:$abci" \
		--rpc.laddr "tcp://$ip:$rpc" \
		--p2p.laddr "tcp://$ip:$p2p" \
		--p2p.external-address "$ip:$p2p" \
		--p2p.persistent_peers "$peers" \
		> "$RUNTIME_DIR/comet-$index.log" 2>&1 &
	echo "$!" > "$(pid_file comet "$index")"
}

start_full_node_app() {
	index=5
	ip=$(node_ip "$index")
	port=$(api_port "$index")
	rpc=$(rpc_port "$index")
	abci=$(abci_port "$index")
	node_root="$RUNTIME_DIR/full-node-1"
	env -i PATH="$PATH" HOME="$RUNTIME_DIR" \
	TEON_PROJECT_DIR="$node_root" \
	TEON_DATA_DIR="$node_root/data/teon" \
	TEON_PORT="$port" \
	TEON_BIND_ADDRESS="$ip" \
	TEON_NETWORK_ID="$NETWORK_ID" \
	TEON_PRODUCTION=false \
	TEON_CONSENSUS_MODE=cometbft \
	TEON_COMETBFT_ABCI_ADDRESS="tcp://$ip:$abci" \
	TEON_COMETBFT_RPC_URL="http://$ip:$rpc" \
	TEON_COMETBFT_RETAIN_BLOCKS=0 \
	TEON_SERVE_WEB=false \
	"$ROOT_DIR/bin/teon-server" > "$RUNTIME_DIR/app-$index.log" 2>&1 &
	echo "$!" > "$(pid_file app "$index")"
}

start_full_node_comet() {
	index=5
	ip=$(node_ip "$index")
	rpc=$(rpc_port "$index")
	abci=$(abci_port "$index")
	p2p=$(p2p_port "$index")
	"$ROOT_DIR/bin/cometbft" start \
		--home "$RUNTIME_DIR/full-node-1/data/cometbft" \
		--proxy_app "tcp://$ip:$abci" \
		--rpc.laddr "tcp://$ip:$rpc" \
		--p2p.laddr "tcp://$ip:$p2p" \
		--p2p.external-address "$ip:$p2p" \
		> "$RUNTIME_DIR/comet-$index.log" 2>&1 &
	echo "$!" > "$(pid_file comet "$index")"
}

wait_ready() {
	index=$1
	ip=$(node_ip "$index")
	port=$(api_port "$index")
	count=0
	while [ "$count" -lt 160 ]; do
		if ! kill -0 "$(cat "$(pid_file app "$index")")" 2>/dev/null ||
			! kill -0 "$(cat "$(pid_file comet "$index")")" 2>/dev/null; then
			break
		fi
		if curl --max-time 1 -fsS "http://$ip:$port/health/ready" 2>/dev/null |
			grep -Fq "\"network_id\":\"$NETWORK_ID\""; then
			return 0
		fi
		count=$((count + 1))
		sleep 0.25
	done
	echo "validator-$index did not become ready" >&2
	tail -n 50 "$RUNTIME_DIR/app-$index.log" >&2 || true
	tail -n 80 "$RUNTIME_DIR/comet-$index.log" >&2 || true
	return 1
}

wait_balance() {
	index=$1
	address=$2
	expected=$3
	ip=$(node_ip "$index")
	port=$(api_port "$index")
	count=0
	while [ "$count" -lt 160 ]; do
		response=$(curl --max-time 1 -fsS "http://$ip:$port/api/wallet/balance?address=$address" 2>/dev/null || true)
		if printf '%s' "$response" | grep "\"balance_units\":\"$expected\"" >/dev/null 2>&1; then
			return 0
		fi
		count=$((count + 1))
		sleep 0.25
	done
	echo "validator-$index did not report expected balance for $address" >&2
	return 1
}

check_exchange_api() {
	address=$1
	base_url=http://127.0.0.1:28081

	network=$(curl --max-time 2 -fsS "$base_url/exchange/v1/network")
	printf '%s' "$network" | grep -Fq "\"network_id\":\"$NETWORK_ID\""
	printf '%s' "$network" | grep '"integration_api_ready":true' >/dev/null
	printf '%s' "$network" | grep '"exchange_ready":false' >/dev/null

	account=$(curl --max-time 2 -fsS "$base_url/exchange/v1/accounts/$address?asset_id=TEON")
	printf '%s' "$account" | grep '"balance_units":"100000000"' >/dev/null

	events=$(curl --max-time 2 -fsS "$base_url/exchange/v1/events?limit=1000")
	printf '%s' "$events" | grep '"kind":"native_transfer"' >/dev/null
	printf '%s' "$events" | grep "\"to\":\"$address\"" >/dev/null
	printf '%s' "$events" | grep '"amount_units":"100000000"' >/dev/null
	printf '%s' "$events" | grep '"next_cursor":"' >/dev/null

	validation=$(curl --max-time 2 -fsS \
		-H 'Content-Type: application/json' \
		-d "{\"address\":\"$address\"}" \
		"$base_url/exchange/v1/addresses/validate")
	printf '%s' "$validation" | grep '"valid":true' >/dev/null

	curl --max-time 2 -fsS "$base_url/exchange/v1/openapi.yaml" |
		grep 'title: TEON Exchange Integration API' >/dev/null
}

mkdir -p "$RUNTIME_DIR/wallets"
treasury_wallet="$RUNTIME_DIR/wallets/Smoke_Treasury.wallet.json"
"$ROOT_DIR/bin/teonctl" create-wallet --hybrid-test="$HYBRID" --name "Smoke Treasury" --output "$treasury_wallet" > "$RUNTIME_DIR/treasury-create.log"
treasury_address=$(sed -n 's/.*"public_key": "\([^"]*\)".*/\1/p' "$treasury_wallet")
if [ -z "$treasury_address" ]; then
	echo "Could not read treasury address" >&2
	exit 1
fi
if [ "$SERVE_WEB" = true ]; then
	NETWORK_ID="teon-testnet-$(printf '%.16s' "$treasury_address")"
fi

"$ROOT_DIR/bin/teonctl" init-network \
	--treasury-address "$treasury_address" \
	--output "$NETWORK_DIR" \
	--network-id "$NETWORK_ID" \
	--host 127.0.0.2 \
	--host 127.0.0.3 \
	--host 127.0.0.4 \
	--host 127.0.0.5 \
	> "$RUNTIME_DIR/network-manifest.log"

for index in 1 2 3 4; do
	"$ROOT_DIR/bin/cometbft" show-node-id \
		--home "$NETWORK_DIR/validator-$index/data/cometbft" \
		> "$RUNTIME_DIR/node-$index.id"
done

for index in 1 2 3 4; do
	start_app "$index"
done
sleep 0.5
for index in 1 2 3 4; do
	start_comet "$index"
done
for index in 1 2 3 4; do
	wait_ready "$index"
done
echo "All four validators reached consensus readiness."

"$ROOT_DIR/bin/teonctl" claim-supply --wallet "$treasury_wallet" \
	--server http://127.0.0.1:28081 --env-file "$NETWORK_DIR/validator-1/.env" > "$RUNTIME_DIR/treasury-claim.log"
for index in 1 2 3 4; do
	wait_balance "$index" "$treasury_address" "1000000000000000000000"
done
echo "Fixed initial supply committed identically on all validators."

if [ "$SERVE_WEB" = true ]; then
	curl -fsS --max-time 3 http://127.0.0.1:28081/ >/dev/null
	echo "Disposable testnet: $NETWORK_ID"
	echo "Web Wallet and API: http://127.0.0.1:28081/"
	echo "Create a test-only wallet. To fund it, replace TEST_ADDRESS in this command:"
	echo "\"$ROOT_DIR/bin/teonctl\" send --server http://127.0.0.1:28081 --wallet \"$treasury_wallet\" --to TEST_ADDRESS --amount 1000"
	echo "Ctrl+C stops all four validators and discards this session."
	trap 'exit 0' INT TERM HUP
	while sleep 2; do
		for index in 1 2 3 4; do
			for role in app comet; do
				if ! kill -0 "$(cat "$(pid_file "$role" "$index")")" 2>/dev/null; then
					echo "Validator $index ($role) exited unexpectedly" >&2
					exit 1
				fi
			done
		done
	done
	exit 0
fi

recipient_wallet="$RUNTIME_DIR/wallets/Smoke_Recipient.wallet.json"
if [ "$HYBRID" = true ]; then
	curl --max-time 2 -fsS http://127.0.0.1:28081/api/status |
		grep -Fq '"hybrid_test_signatures":true'
	"$ROOT_DIR/bin/teonctl" create-wallet --hybrid-test --name "Smoke Recipient" \
		--output "$recipient_wallet" > "$RUNTIME_DIR/recipient-client.log"
	echo "Testing mandatory P-256 + ML-DSA-65 wallet signatures; validator votes remain Ed25519."
else
	printf '1\nSmoke Recipient\n12\n' |
		env \
			TEON_SERVER_URL=http://127.0.0.1:28081 \
			TEON_PROJECT_DIR="$RUNTIME_DIR" \
			TEON_WALLET_DIR="$RUNTIME_DIR/wallets" \
			"$ROOT_DIR/bin/teon-client" > "$RUNTIME_DIR/recipient-client.log"
fi
recipient_address=$(sed -n 's/.*"public_key": "\([^"]*\)".*/\1/p' "$recipient_wallet")
if [ -z "$recipient_address" ]; then
	echo "Could not read recipient address" >&2
	exit 1
fi

stop_process "$(pid_file comet 4)"
code=$(curl --max-time 4 -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:28084/health/ready)
if [ "$code" != 503 ]; then
	echo "Expected 503 while local consensus was offline, got $code" >&2
	exit 1
fi
curl --max-time 2 -fsS http://127.0.0.1:28084/health/live >/dev/null
echo "Readiness withdrew validator-4 while its HTTP process remained live."
stop_process "$(pid_file app 4)"
echo "validator-4 stopped; testing liveness with 3/4 voting power."
"$ROOT_DIR/bin/teonctl" send \
	--wallet "$treasury_wallet" \
	--to "$recipient_address" \
	--amount 1 \
	--memo smoke:failover \
	--server http://127.0.0.1:28081 \
	> "$RUNTIME_DIR/transfer-client.log"
for index in 1 2 3; do
	wait_balance "$index" "$recipient_address" "100000000"
done
check_exchange_api "$recipient_address"
echo "Versioned exchange deposit API returned the finalized transfer."
echo "Transfer finalized while one validator was offline."

start_app 4
sleep 0.25
start_comet 4
wait_ready 4
wait_balance 4 "$recipient_address" "100000000"
echo "validator-4 rejoined and caught up to the committed state."

if [ "${TEON_BFT_BENCH:-0}" = 1 ]; then
	TEON_BFT_BENCH_TREASURY="$treasury_wallet" go -C "$ROOT_DIR" test -count=1 -v -run '^TestFourNodeThroughput$' ./cmd/teonctl
fi

genesis_hash=$(sed -n 's/.*"genesis_sha256": "\([0-9a-f]*\)".*/\1/p' "$NETWORK_DIR/NETWORK.json")
if [ -z "$genesis_hash" ]; then
	echo "Could not read trusted genesis hash" >&2
	exit 1
fi
"$ROOT_DIR/bin/teonctl" init-full-node \
	--output "$RUNTIME_DIR/full-node-1" \
	--genesis "$NETWORK_DIR/validator-1/data/cometbft/config/genesis.json" \
	--genesis-sha256 "$genesis_hash" \
	--name full-node-1 \
	--archive \
	--peer "$(cat "$RUNTIME_DIR/node-1.id")@127.0.0.1:$(p2p_port 1)" \
	--peer "$(cat "$RUNTIME_DIR/node-2.id")@127.0.0.1:$(p2p_port 2)" \
	--peer "$(cat "$RUNTIME_DIR/node-3.id")@127.0.0.1:$(p2p_port 3)" \
	--peer "$(cat "$RUNTIME_DIR/node-4.id")@127.0.0.1:$(p2p_port 4)" \
	> "$RUNTIME_DIR/full-node-manifest.log"
start_full_node_app
sleep 0.25
start_full_node_comet
wait_ready 5
wait_balance 5 "$recipient_address" "100000000"
echo "A generated non-validator archive node joined and caught up without a validator key."

"$ROOT_DIR/bin/teonctl" validator-request \
	--server http://127.0.0.1:28081 \
	--key-file "$RUNTIME_DIR/full-node-1/data/cometbft/config/priv_validator_key.json" \
	--output "$RUNTIME_DIR/candidate.json"
for index in 1 2 3; do
	"$ROOT_DIR/bin/teonctl" validator-approve \
		--server http://127.0.0.1:28081 \
		--key-file "$NETWORK_DIR/validator-$index/data/cometbft/config/priv_validator_key.json" \
		--request "$RUNTIME_DIR/candidate.json" \
		--output "$RUNTIME_DIR/approval-$index.json"
done
"$ROOT_DIR/bin/teonctl" validator-submit \
	--server http://127.0.0.1:28081 --request "$RUNTIME_DIR/candidate.json" \
	--approval "$RUNTIME_DIR/approval-1.json" \
	--approval "$RUNTIME_DIR/approval-2.json" \
	--approval "$RUNTIME_DIR/approval-3.json"
for index in 1 2 3; do
	sleep 0.5
	"$ROOT_DIR/bin/teonctl" send --wallet "$treasury_wallet" \
		--to "$recipient_address" --amount 1 --memo "smoke:admission-$index" \
		--server http://127.0.0.1:28081 > "$RUNTIME_DIR/admission-transfer-$index.log"
done
wait_balance 5 "$recipient_address" "400000000"
stop_node 4
"$ROOT_DIR/bin/teonctl" send --wallet "$treasury_wallet" \
	--to "$recipient_address" --amount 1 --memo smoke:new-validator-vote \
	--server http://127.0.0.1:28081 > "$RUNTIME_DIR/new-validator-vote.log"
wait_balance 5 "$recipient_address" "500000000"
start_app 4
sleep 0.25
start_comet 4
wait_ready 4
wait_balance 4 "$recipient_address" "500000000"
TEON_BFT_CONVERGENCE="$NETWORK_ID" go -C "$ROOT_DIR" test -count=1 -v -run '^TestFiveNodeConvergence$' ./cmd/teonctl
echo "A full node became the fifth validator through quorum admission and voted without resetting balances."

for index in 1 2 3 4; do
	ip=$(node_ip "$index")
	port=$(api_port "$index")
	curl --max-time 2 -fsS "http://$ip:$port/health/ready"
	echo
done
echo "Four-validator BFT smoke test passed."
