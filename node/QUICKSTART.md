# TEON Node Quick Start

## Local Development

Requirements: Go `1.26.12+` and `make`.

```bash
make up
```

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/).

```bash
make status
make down
```

`make up` builds and starts both the TEON application and CometBFT. On the
first run it creates a loopback-only single-validator development network.
`make down` stops CometBFT first and then saves/stops the TEON application.
This devnet cannot be converted into the production chain.

## Ready Release

Official `0.7.1` packages include the trusted public network configuration.
Their first start joins TEON as a full node with its own keys. Validator voting
requires the quorum admission described in [VALIDATORS.md](VALIDATORS.md).

macOS or Linux:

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

The release includes all binaries; Go and Node.js are not required.

Exchange adapters use the versioned `/exchange/v1` contract documented in
`EXCHANGE_INTEGRATION.md`. The node serves its OpenAPI file at
`/exchange/v1/openapi.yaml`.

## Four Production Validators

Only for a new independent chain. Choose a unique network ID. For the existing
mainnet, use the bundled release and [validator admission](VALIDATORS.md).

```bash
./bin/teonctl init-network \
  --treasury-address YOUR_OFFLINE_TREASURY_PUBLIC_ADDRESS \
  --output ../teon-validator-bundles \
  --network-id my-unique-network \
  --host 203.0.113.10 \
  --host 203.0.113.11 \
  --host 203.0.113.12 \
  --host 203.0.113.13
```

Deploy `validator-1` only to server 1, `validator-2` only to server 2, and so
on. Open validator P2P TCP `26656` between the servers. Keep API `8080`,
CometBFT RPC `26657`, and ABCI `26658` on loopback. Validator IPs do not need
website DNS records.

## Non-Validator Nodes

Generate a unique API/archive node from the trusted production genesis:

```bash
./bin/teonctl init-full-node \
  --output ../teon-api-node-1 \
  --genesis ../teon-validator-bundles/validator-1/data/cometbft/config/genesis.json \
  --genesis-sha256 GENESIS_SHA256_FROM_NETWORK_JSON \
  --name api-node-1 \
  --archive \
  --peer NODE_ID_1@203.0.113.10:26656 \
  --peer NODE_ID_2@203.0.113.11:26656
```

It follows consensus without voting. Use full nodes for public wallet,
exchange, and explorer traffic, and use public sentry peers for community
operators.

Inside a clean extracted release, a community operator uses `--output .` with
the published genesis fingerprint and two public sentry peers, then runs
`teon-up.sh`, `teon-status.sh`, and `teon-down.sh` normally.

## First Wallet

```bash
./bin/teonctl create-wallet \
  --name "TEON Treasury" \
  --output /secure/offline/TEON-Treasury.wallet.json
```

After the validator quorum is ready:

```bash
./bin/teonctl claim-supply \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --env-file ./.env
```

The command waits until all `10,000,000,000,000 TEON` are committed to that
address. Back up the wallet before this irreversible claim.

Move sale inventory to a separate wallet with `teonctl send`; do not import the
main treasury into the public website:

```bash
./bin/teonctl send \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --to DISTRIBUTION_WALLET_ADDRESS \
  --amount 1000000 \
  --server https://api.teon.io
```

## Wallet And Tokens

The Web Wallet defaults to English and includes 16 selectable languages. It
defaults to a dark theme and remembers a dark/light selection. Ordinary TEON
and user-token transfers cost `0 TEON`. User tokens have a fixed supply.
Creation costs `100 TEON`, then increases by `100 TEON` per network token up to
`10,000 TEON`.

An optional crypto buy/sell gateway is included but disabled. Configure and
operate it separately from validators using [TRADE_GATEWAY.md](TRADE_GATEWAY.md).

## Storage Roles

Generated validators keep the latest `60,000` CometBFT blocks. Keep at least
one protected archive node with:

```env
TEON_COMETBFT_RETAIN_BLOCKS=0
```

This is required for new-node block sync until state-sync snapshots are
implemented. See [README.md](README.md) before operating a public network.

## Verification

```bash
make release-check VERSION=0.7.1
```

The gate verifies `3/4` liveness, validator recovery, non-validator catch-up,
race safety, Web Wallet cryptography, and release archive contents, then stops
every test process. Passing tests are not a substitute for an independent
security audit.
