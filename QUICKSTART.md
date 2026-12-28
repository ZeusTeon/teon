# TEON Quick Start

## Four-Validator Testnet

From the source tree on macOS or Linux with Go `1.26.12+`, Make and curl:

```bash
make testnet
```

1. Open [the local Web Wallet](http://127.0.0.1:28081/). Check that the network
   starts with `teon-testnet-`. Create a test-only wallet and copy its address.
2. In a second terminal, run the funding command printed at startup, replacing
   `TEST_ADDRESS` with that address. It sends 1,000 test TEON from a temporary
   treasury. Never import your main wallet for testing.
3. Try transfers, token creation or the [local API](http://127.0.0.1:28081/exchange/v1/network).
4. Press Ctrl+C in the first terminal. The test nodes stop and their keys,
   balances and history are discarded. Browser wallet storage is separate and
   is not cleared. A new run starts a new network with a fresh treasury.

This uses the same consensus, transaction rules and API as the regular node,
with separate identities, ports and data. It is local, not a public testnet.
Run `make benchmark` **after** stopping the testnet to measure throughput;
it starts and stops its own network. See [test details](node/DEVELOPMENT.md).

## Start A Local Network

Requirements: Go `1.26.12+` and `make`.

```bash
make up
```

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/).

```bash
make status
make down
```

The command starts two processes: the TEON asset application and CometBFT
consensus. The first local start creates a single-validator development network.
It is a disposable rehearsal network and cannot be promoted into mainnet.

Create and claim a test treasury locally:

```bash
mkdir -m 0700 ../teon-owner-private
node/bin/teonctl create-wallet \
  --name "TEON Test Treasury" \
  --output ../teon-owner-private/TEON-Test-Treasury.wallet.json
node/bin/teonctl claim-supply \
  --wallet ../teon-owner-private/TEON-Test-Treasury.wallet.json \
  --env-file node/.env
```

That wallet receives the full test supply. Use a newly generated offline wallet
for the real network.

## Use A Release

The official `0.7.1` packages join the bundled TEON network as independent full
nodes on first start. No Go installation or manual peer configuration is needed.
See [validator onboarding](node/VALIDATORS.md) to request voting power later.

macOS/Linux:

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

## Create A Wallet

The Web Wallet opens in English and offers 16 languages. Create a wallet, use a
password of at least 10 characters, and export the encrypted backup. The dark
theme is the default; the light/dark choice is remembered in the browser.

For an operator treasury:

```bash
node/bin/teonctl create-wallet \
  --name "TEON Treasury" \
  --output /secure/offline/TEON-Treasury.wallet.json
```

## Create Four Validators

Only for a new independent network. Use a unique ID, never `teon-mainnet`.
To join the existing network follow [validator onboarding](node/VALIDATORS.md).

```bash
cd node
./bin/teonctl init-network \
  --treasury-address YOUR_OFFLINE_TREASURY_PUBLIC_ADDRESS \
  --output ../../teon-validator-bundles \
  --network-id my-unique-network \
  --host 203.0.113.10 \
  --host 203.0.113.11 \
  --host 203.0.113.12 \
  --host 203.0.113.13
```

Deploy each private validator directory to only its matching server. Open P2P
TCP `26656` between validators. Keep API `8080`, RPC `26657`, and ABCI `26658`
on loopback. Validator IPs do not need DNS records for the website.

## Add API Or Archive Nodes

Use `teonctl init-full-node` with the trusted genesis SHA-256 and at least two
peer endpoints. A full node receives no validator voting power and is the
correct place for public wallet, explorer, and exchange API traffic.

```bash
./bin/teonctl init-full-node \
  --output ../../teon-api-node-1 \
  --genesis ../../teon-validator-bundles/validator-1/data/cometbft/config/genesis.json \
  --genesis-sha256 GENESIS_SHA256_FROM_NETWORK_JSON \
  --name api-node-1 \
  --archive \
  --peer NODE_ID_1@203.0.113.10:26656 \
  --peer NODE_ID_2@203.0.113.11:26656
```

Publish public sentry/full-node peers for other users. Do not publish validator
keys or make validator RPC/ABCI endpoints public.

An ordinary node operator extracts the release and runs the same command with
`--output .`, the published genesis file/fingerprint, and two public sentries.
After that, `teon-up.sh`, `teon-status.sh`, and `teon-down.sh` provide the normal
start/status/stop lifecycle.

## Claim The Fixed Supply

After at least three of four validators are ready:

```bash
./bin/teonctl claim-supply \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --env-file ./.env
```

This irreversibly commits `10,000,000,000,000 TEON` to that wallet.

Use a separate distribution wallet for sale inventory:

```bash
./bin/teonctl send \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --to DISTRIBUTION_WALLET_ADDRESS \
  --amount 1000000 \
  --memo inventory:initial \
  --server https://api.teon.io
```

## Fees And Tokens

- ordinary TEON transfer: `0 TEON`;
- user-token transfer: `0 TEON`;
- first token creation: `100 TEON`;
- each following token: `+100 TEON`;
- maximum token creation cost: `10,000 TEON`;
- token supply is fixed at creation and cannot be minted again.

## Optional Crypto Trading

The Web Wallet exposes Buy and Sell only when the separate operator gateway is
configured. It supports provider-hosted crypto payment invoices and a chosen
crypto payout wallet/network. It is disabled by default and is not a trustless
swap or an exchange.

The default choices are BTC/Bitcoin, ETH/Ethereum, SOL/Solana, TON/Toncoin,
XRP/XRP Ledger, XMR/Monero, ADA/Cardano, and USDT on Ethereum (ERC20), TRON
(TRC20), or Solana. On a sell order, Ethereum, Solana, and TRON browser wallets
can fill the public payout address; every network also supports manual address
entry. Include a destination tag for custodial XRP wallets when required by the
recipient. Private keys never leave the external wallet.

Read [node/TRADE_GATEWAY.md](node/TRADE_GATEWAY.md) for `.env.trade`, Caddy,
systemd, settlement, and stop/start instructions.

Exchange integrations should use [node/EXCHANGE_INTEGRATION.md](node/EXCHANGE_INTEGRATION.md)
and the versioned `/exchange/v1` OpenAPI contract.

Read [README.md](README.md) and [node/README.md](node/README.md) before any
public deployment. Passing local BFT tests is not an independent security audit
or exchange approval.

Before publishing a build:

```bash
make release-check VERSION=0.7.1
make release VERSION=0.7.1
```
