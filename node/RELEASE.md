# TEON Node Release Guide

## Build A Release

Run the complete current-platform gate first:

```bash
make release-check VERSION=0.7.1
```

It runs formatting checks, unit tests, `go vet`, `govulncheck`, the race
detector, Web Wallet tests, four-validator failover with both standard and
experimental hybrid wallets on separate test chains, non-validator catch-up, current-platform
packaging, checksum verification, and an archive secret scan.

Build an archive for the current platform:

```bash
make release-current VERSION=0.7.1
```

Build all configured targets:

```bash
make release VERSION=0.7.1
```

The default targets are Linux, macOS, and Windows on amd64 and arm64.
Artifacts and `checksums.txt` are written to `dist/`.

## Archive Contents

```text
bin/
  cometbft
  teon-client
  teon-server
  teon-trade-gateway
  teonctl
scripts/
  start-server.*
  start-consensus.*
  teon-up.*
  teon-down.*
  teon-status.*
deploy/systemd/
  teon-node.service
  teon-consensus.service
  teon-trade-gateway.service
deploy/caddy/
  Caddyfile.example
web/
env.example
env.trade.example
README.md
QUICKSTART.md
RELEASE.md
TRADE_GATEWAY.md
EXCHANGE_INTEGRATION.md
exchange-openapi.yaml
VERSION
GO-MODULES.txt
WHITEPAPER.md
```

The package contains the pinned CometBFT executable, so an end user does not
need a separate consensus-engine installation.

## Verify An Archive

macOS:

```bash
shasum -a 256 -c checksums.txt
```

Linux:

```bash
sha256sum -c checksums.txt
```

Publish `checksums.txt` through a channel independent from the download host
when possible. A checksum detects accidental or unauthorized artifact changes
only when users can trust the checksum itself. Signed release metadata is still
a roadmap item.

## Local One-Command Start

Extract the archive, enter its top-level directory, and run:

```bash
./scripts/teon-up.sh
./scripts/teon-status.sh
./scripts/teon-down.sh
```

Windows:

```bat
scripts\teon-up.cmd
scripts\teon-status.cmd
scripts\teon-down.cmd
```

On first non-production start, the launcher creates `.env` and a one-validator
CometBFT home. This is a development network. Production mode never generates
validator keys automatically.

The Unix launchers are covered by release smoke tests. Windows scripts should
also be exercised on real supported Windows runners before publication.

## Generate Production Bundles

For a new independent chain, choose a unique network ID and reserve the
offline treasury. Never generate a replacement genesis for `teon-mainnet`.

```bash
./bin/teonctl init-network \
  --output /secure/teon-validator-bundles \
  --network-id my-unique-network \
  --treasury-address YOUR_OFFLINE_TREASURY_PUBLIC_ADDRESS \
  --host 203.0.113.10 \
  --host 203.0.113.11 \
  --host 203.0.113.12 \
  --host 203.0.113.13
```

The command requires at least four distinct hosts and refuses to overwrite an
existing output directory. Each `validator-N` directory contains:

- `.env` with a unique administrator token;
- common `genesis.json`;
- unique validator signing key and signing state;
- unique P2P node key;
- direct persistent-peer configuration.

Keep the output outside the repository and back it up encrypted. Deploy exactly
one bundle to its matching server. Never run the same validator key on two
machines.

## Generate Full-Node Bundles

Public API, archive, explorer, and exchange traffic belongs on non-validator
nodes. Generate each bundle independently with a trusted genesis fingerprint
and at least two P2P peers:

```bash
./bin/teonctl init-full-node \
  --output /secure/teon-api-node-1 \
  --genesis /secure/teon-validator-bundles/validator-1/data/cometbft/config/genesis.json \
  --genesis-sha256 GENESIS_SHA256_FROM_NETWORK_JSON \
  --name api-node-1 \
  --host 198.51.100.20 \
  --archive \
  --peer NODE_ID_1@203.0.113.10:26656 \
  --peer NODE_ID_2@203.0.113.11:26656
```

The generated key is not in the genesis validator set, so this node cannot
vote. A second full node must receive a separately generated bundle. For
community nodes, publish trusted genesis and release fingerprints plus at
least two public sentry/full-node endpoints; do not expose validator RPC or
ABCI.

A community operator can initialize a clean extracted release directly with
`--output .`, then use `scripts/teon-up.sh`, `teon-status.sh`, and
`teon-down.sh`. Initialization refuses to overwrite an existing `.env`,
`NODE.json`, or `data/cometbft` directory.

## Production Services

Install a release at `/opt/teon-node`, then replace its empty runtime data and
configuration with one generated validator bundle:

```bash
sudo cp deploy/systemd/teon-node.service /etc/systemd/system/
sudo cp deploy/systemd/teon-consensus.service /etc/systemd/system/
sudo chown -R teon:teon /opt/teon-node
sudo chmod 0600 /opt/teon-node/.env
sudo systemctl daemon-reload
sudo systemctl enable --now teon-node.service
```

Check both processes:

```bash
sudo systemctl status teon-node.service
sudo systemctl status teon-consensus.service
curl --fail http://127.0.0.1:8080/health/ready
```

The generated configuration exposes P2P on `26656` and binds HTTP API, ABCI,
and CometBFT RPC to loopback. Validator DNS names are optional; direct IPs are
valid persistent-peer addresses.

## Firewall

Allow:

- SSH only from an administrative network;
- TCP `26656` between intended validators;
- monitoring through a private management network.

Do not expose:

- TEON API `8080`;
- CometBFT RPC `26657`;
- ABCI `26658`;
- validator key files or `.env`.

A public website or wallet should use an HTTPS reverse proxy to at least two
private non-validator API nodes.

## Initial Supply

Create the treasury wallet offline:

```bash
./bin/teonctl create-wallet \
  --name "TEON Treasury" \
  --output /secure/offline/TEON-Treasury.wallet.json
```

After validator quorum is healthy, submit the one-time claim to a loopback API:

```bash
./bin/teonctl claim-supply \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --env-file .env \
  --server http://127.0.0.1:8080
```

The command signs proof of ownership and waits for consensus commit. Preserve
the wallet offline before claiming; the first committed valid claim is final.

Create a separate distribution wallet and fund only the intended sale
inventory:

```bash
./bin/teonctl send \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --to DISTRIBUTION_WALLET_ADDRESS \
  --amount 1000000 \
  --memo inventory:initial \
  --server https://api.teon.io
```

The command signs locally and waits for a final commit. Use a loopback SSH
tunnel when the node API is private. Never place the treasury key in the web or
trade gateway process.

## Retention And Archives

Generated validators default to:

```dotenv
TEON_COMETBFT_RETAIN_BLOCKS=60000
```

Set at least one protected node to:

```dotenv
TEON_COMETBFT_RETAIN_BLOCKS=0
```

This retains complete CometBFT history. Until authenticated application
snapshots and state sync are implemented, pruning old blocks on every node can
prevent a new node from synchronizing from genesis.

## Backup And Restore

Stop the service for a simple consistent backup:

```bash
sudo systemctl stop teon-node.service
sudo tar -czf /secure-backup/teon-validator.tar.gz \
  /opt/teon-node/.env /opt/teon-node/data
sudo systemctl start teon-node.service
```

Restore the validator key and `priv_validator_state.json` together. Never reset
signing state and never start an old restored copy while the original validator
is active.

Test restoration on an isolated network before relying on a backup.

## Release Gate

Before publishing a testnet release:

- unit and integration tests pass;
- race detector and `go vet` pass;
- four-validator failover/catch-up and non-validator join pass and leave no processes;
- a packaged archive passes start/status/stop smoke testing;
- checksums match the final archives;
- validator backup and restore are tested;
- web translations, signing, and responsive UI are checked;
- upgrade and rollback behavior is exercised on a disposable network.

Before real-value or exchange use, add independent audits, sustained public
testnet operation, state sync, governance, HSM or threshold custody, monitoring,
DDoS controls, incident response, and exchange-specific reconciliation.
`TEON_PRODUCTION=true` enforces stricter startup checks; it is not a security
certification.
