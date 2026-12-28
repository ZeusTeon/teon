# TEON Node

TEON Node is a deterministic asset state machine connected to CometBFT through
ABCI 2.0. CometBFT owns validator identity, peer exchange, block ordering,
voting, and finality. The TEON application validates native transfers,
fixed-supply user tokens, nonces, balances, and the one-time initial supply.

> **Status:** four-validator failover was tested locally and on the deployed
> network. TEON still reports `exchange_ready=false`. It has not completed
> an independent security audit, public adversarial testnet, long-running load
> test, state-sync implementation, complete validator lifecycle governance, HSM integration, or
> exchange custody review. Do not treat this repository as a certified mainnet.

## Architecture

Each validator server runs two local processes:

```text
Users / Web / Exchange
          |
          | HTTPS API through a reverse proxy
          v
   TEON Go application :8080
          |
          | private ABCI :26658
          v
      CometBFT
          |
          | validator P2P :26656
          v
  Other independent validators
```

The CometBFT RPC listener on `127.0.0.1:26657` and ABCI listener on
`127.0.0.1:26658` are local-only. Validator P2P uses direct IP addresses or
operator-controlled hostnames on TCP `26656`. Validators do not need website
DNS records and are not tied to `teon.io`.

The Web Wallet is a separate client. It can be served by an API node for local
use or deployed as a standalone HTTPS site that calls one or more public API
endpoints. A website outage must not stop validator consensus.

The optional `teon-trade-gateway` is a third, separate process on a website or
API server. It never participates in consensus and must never receive validator
or treasury private keys.

## Implemented Protocol

- fixed native supply: `10,000,000,000,000 TEON`;
- `1 TEON = 100,000,000` atomic units;
- ordinary TEON transfer fee: `0 TEON`;
- mining and validator issuance reward: `0 TEON`;
- ECDSA P-256 account signatures and sequential account nonces;
- deterministic, versioned application state hash;
- one-time supply claim with a signed destination-key ownership proof;
- a treasury address reserved in production genesis and quorum-signed validator admissions;
- fixed-supply user tokens with no repeat mint method;
- token creation price `100`, `200`, ... capped at `10,000 TEON`;
- CometBFT validator quorum, PEX, block sync, and immediate committed finality;
- bounded TEON hot chain plus configurable CometBFT block retention;
- atomic JSON persistence, receipt archive, request limits, and rate limits.

The token creation charge moves existing TEON into
`TEON_TOKEN_CREATION_FEE_VAULT`. It does not create new TEON, and the vault is
not a spendable P-256 account.

## One-Command Local Start

For an isolated four-validator testnet, run `make testnet` from source,
open [the test wallet](http://127.0.0.1:28081/) and use the printed command
to fund a new test address. Ctrl+C discards the session. See
[DEVELOPMENT.md](DEVELOPMENT.md) for the local benchmark.

For a single-validator development network:

From `node/`:

```bash
make up
```

The first start:

1. builds `teon-server`, `teonctl`, and the pinned CometBFT binary;
2. creates `.env` with a random administrator token;
3. creates a loopback-only, single-validator development network;
4. starts the TEON application and CometBFT;
5. waits for consensus readiness.

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/).

```bash
make status
make down
```

The single-validator mode is convenient, but it is not fault tolerant. It is
never generated automatically when `TEON_PRODUCTION=true`. Its genesis and
balances belong to a disposable devnet and cannot be migrated into mainnet.

To rehearse the owner flow locally without using the browser for the private
key:

```bash
mkdir -m 0700 ../teon-owner-private
./bin/teonctl create-wallet \
  --name "TEON Test Treasury" \
  --output ../teon-owner-private/TEON-Test-Treasury.wallet.json
./bin/teonctl claim-supply \
  --wallet ../teon-owner-private/TEON-Test-Treasury.wallet.json \
  --env-file ./.env
```

The local wallet receives the complete test supply. Importing it into the
local Web Wallet is acceptable for this rehearsal; create a new offline wallet
for the real network.

Official `0.7.1` release archives join the bundled network as independent full
nodes and serve a loopback Web Wallet. They do not create a new supply.
See [VALIDATORS.md](VALIDATORS.md) for validator admission. Start and stop with:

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

## Generate A Validator Network

Only for a new independent chain. Use a unique network ID and four different
server IPs on a trusted offline operator machine. To join the existing
mainnet, see [VALIDATORS.md](VALIDATORS.md) instead.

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

The command requires at least four validators and refuses to overwrite an
existing directory. It creates:

```text
teon-validator-bundles/
  NETWORK.json
  validator-1/
    .env
    data/cometbft/config/genesis.json
    data/cometbft/config/node_key.json
    data/cometbft/config/priv_validator_key.json
  validator-2/
  validator-3/
  validator-4/
```

Every directory has a unique validator key, P2P key, and administrator token.
All directories share exactly one genesis file and peer topology. Copy each
validator directory only to its matching server. Never copy one validator key
to two servers: CometBFT's signing state prevents double-signing, but duplicated
keys can still cause severe operational failure and slashable behavior in a
governed network.

Generated validator API, RPC, and ABCI listeners are loopback-only. P2P listens
on `0.0.0.0:26656`. Permit TCP `26656` only between validators or through a
sentry topology. Do not expose `26657` or `26658` to the internet.

## Add Non-Validator API And Archive Nodes

Scale reads, exchange indexing, public wallet access, and history without
copying a validator bundle. Obtain `genesis.json`, its `genesis_sha256` from
`NETWORK.json`, and at least two trusted P2P endpoints. Then generate a unique
full-node bundle:

```bash
./bin/teonctl init-full-node \
  --output ../teon-api-node-1 \
  --genesis ../teon-validator-bundles/validator-1/data/cometbft/config/genesis.json \
  --genesis-sha256 GENESIS_SHA256_FROM_NETWORK_JSON \
  --name api-node-1 \
  --host 198.51.100.20 \
  --archive \
  --peer NODE_ID_1@203.0.113.10:26656 \
  --peer NODE_ID_2@203.0.113.11:26656
```

The command verifies the exact genesis fingerprint, requires at least two
peers, and generates unique P2P and inactive validator keys. The resulting
node follows consensus but has no voting power. Never duplicate its directory
onto multiple servers.

For public participation, expose at least two non-validator sentry P2P nodes
and publish their node IDs, endpoints, genesis file, genesis SHA-256, network
ID, release checksum, and version over HTTPS. Keep validator P2P allow-listed
to validators and sentries. Ordinary users should connect to sentries, not
directly to validator addresses.

An operator using an extracted release can initialize it in place and then use
the normal lifecycle commands:

```bash
./bin/teonctl init-full-node \
  --output . \
  --genesis ./trusted-genesis.json \
  --genesis-sha256 PUBLISHED_GENESIS_SHA256 \
  --name community-node-1 \
  --peer PUBLIC_SENTRY_ID_1@sentry1.teon.io:26656 \
  --peer PUBLIC_SENTRY_ID_2@sentry2.teon.io:26656
./scripts/teon-up.sh
./scripts/teon-status.sh
./scripts/teon-down.sh
```

In-place initialization is accepted only for a clean release containing
`VERSION` and `bin/teonctl`; it refuses existing `.env` or CometBFT state.

This scales API and block-serving capacity, but it does not change the genesis
validator set. Validator admission/removal still requires a future audited
governance and validator-update protocol.

## First Treasury Wallet And Supply

Create the intended treasury wallet offline:

```bash
./bin/teonctl create-wallet \
  --name "TEON Treasury" \
  --output /secure/offline/TEON-Treasury.wallet.json
```

After at least three of four validators are ready, run this on one validator
server while its API is still loopback-only:

```bash
./bin/teonctl claim-supply \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --env-file ./.env \
  --server http://127.0.0.1:8080
```

`teonctl` reads the production administrator token from `.env`, signs a
self-ownership proof with the wallet, submits it to CometBFT, and waits until
the complete fixed balance is committed. Plain HTTP is accepted only for a
loopback API; a remote operator endpoint must use HTTPS.

The first committed valid claim is irreversible. Back up the treasury wallet
offline before claiming. Never place it on every validator and never commit it
to source control.

Fund a separate distribution or trade settlement wallet instead of importing
the treasury into a public browser:

```bash
./bin/teonctl send \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --to DISTRIBUTION_WALLET_ADDRESS \
  --amount 1000000 \
  --memo inventory:initial \
  --server https://api.teon.io
```

The command reads the next nonce and exact available balance, signs locally,
broadcasts through `/exchange/v1`, and waits for finality. Use a loopback SSH
tunnel if the API is intentionally private. Keep only limited operating
inventory in online settlement wallets.

## Storage

TEON application constants:

| Boundary | Value |
|---|---:|
| Hot blocks before checkpoint | 60,000 |
| Hot-chain JSON target | 100 MB |
| Recent blocks kept after checkpoint | 30,000 |
| Pending transactions | 10,000 |
| Transactions per block | 1,000 |
| Positive native balances | 100,000 |
| Nonce accounts | 100,000 |
| Token definitions | 10,000 |
| Positive token balances | 250,000 |

These are protocol limits, not environment variables. Changing them requires a
coordinated network upgrade.

`TEON_COMETBFT_RETAIN_BLOCKS` is different: it is local storage policy and does
not enter the application hash.

```env
# Validator: retain the most recent 60,000 CometBFT blocks
TEON_COMETBFT_RETAIN_BLOCKS=60000

# Archive node: keep complete CometBFT history
TEON_COMETBFT_RETAIN_BLOCKS=0
```

Until ABCI state-sync snapshots are implemented and tested, keep at least one
protected archive node at `0`. Otherwise a new node may be unable to block-sync
from genesis after every peer has pruned old blocks. `data/teon/tx_archive`
also needs an explicit backup and retention policy.

## User Tokens

A `token_create` transaction commits to name, symbol, decimals, creator, fixed
total supply, and the exact current creation charge. The complete token supply
is allocated once to the creator. There is no repeat mint, administrator,
freeze, blacklist, or upgrade endpoint.

Any user can name a token `USDT`, but that does not make it official Tether
USDt. An issuer integration requires the issuer's legal approval, custody
controls, token registry metadata, monitoring, and usually issuer-specific
freeze/redeem rules that this base token currently does not implement.

## API And Exchange Integration

Important endpoints:

```text
GET  /health/live
GET  /health/ready
GET  /api/status
GET  /api/wallet/balance?address=...
GET  /api/wallet/nonce?address=...
POST /api/genesis/claim
POST /api/transaction/send
GET  /api/transaction/status?id=...
GET  /api/transaction/receipts?address=...&limit=100
POST /api/token/create
POST /api/token/transfer
GET  /api/token/list
GET  /api/token/info?token_id=...
GET  /api/token/balance?token_id=...&address=...
GET  /api/blockchain/info
GET  /api/blockchain/block?index=...
```

Exchange integrations should use the stable, exact-unit contract instead of
the generic wallet endpoints:

```text
GET  /exchange/v1/network
GET  /exchange/v1/assets
POST /exchange/v1/addresses/validate
GET  /exchange/v1/accounts/{address}?asset_id=TEON
GET  /exchange/v1/events?cursor=...&limit=500
GET  /exchange/v1/transactions/{transaction_id}
POST /exchange/v1/transactions/broadcast
GET  /exchange/v1/openapi.yaml
```

The exchange API provides a globally ordered, idempotent event cursor, typed
errors, exact string-valued atomic units, an optional signed deposit `memo`,
and signed-transaction broadcast without private-key exposure. See
[EXCHANGE_INTEGRATION.md](EXCHANGE_INTEGRATION.md) and the maintained Go client
in `exchangeclient/`.

Use string-valued atomic units for accounting. A CometBFT commit is final under
the active validator set, so generated BFT configurations use one confirmation.
Clients must serialize outgoing transactions per account and wait for commit
before requesting the next nonce; the HTTP nonce endpoint does not reserve
nonces already waiting in CometBFT's mempool.

An exchange should use separate components:

- redundant read-only API/indexer nodes;
- deposit ingestion with idempotent transaction IDs;
- an isolated withdrawal signer, preferably HSM or threshold custody;
- limits, approvals, allowlists, reconciliation, and incident controls;
- archive retention and tested restore procedures.

The optional gateway can create provider-hosted crypto invoices and coordinate
operator buy/sell settlement. It does not provide fiat/card purchasing, an
order book, an AMM, liquidity pools, market making, trustless cross-chain
swaps, compliance screening, or exchange custody. See
[TRADE_GATEWAY.md](TRADE_GATEWAY.md).

Its default rails are BTC/Bitcoin, ETH/Ethereum, SOL/Solana, TON/Toncoin,
XRP/XRP Ledger, XMR/Monero, ADA/Cardano, and USDT on Ethereum (ERC20), TRON
(TRC20), or Solana. The Web Wallet can read an injected Ethereum, Solana, or
TRON wallet's public payout address; the other rails use manual address entry.
For custodial XRP addresses, enter the recipient's destination tag if required.
The Web Wallet never requests an external wallet's seed phrase or private key.

## Production Services

The release contains:

```text
deploy/systemd/teon-node.service
deploy/systemd/teon-consensus.service
deploy/systemd/teon-trade-gateway.service
```

Enabling `teon-node.service` starts both services. CometBFT starts after the
TEON application and stops with it. Both run as the unprivileged `teon` user,
write only under `/opt/teon-node/data`, and use systemd hardening.

Website HTTPS and validator P2P are separate:

- website: DNS such as `teon.io`, HTTPS on `443`, reverse proxy to an API node;
- validator: direct P2P IP or private hostname on `26656`, no website DNS;
- local RPC/ABCI: `127.0.0.1:26657` and `127.0.0.1:26658`, never public.

The trade gateway is disabled by default and reads `.env.trade`. It binds to
`127.0.0.1:8090`, stores only order metadata, and uses a public settlement
address. The corresponding private key belongs in a separate operator custody
workflow.

The current `Dockerfile` packages only the TEON application for development
and image-level testing. It does not supervise the required CometBFT process
and is not the supported validator deployment. Use release bundles and the
provided systemd units for validators and full nodes.

## Build And Verification

Requirements for source builds:

- Go `1.26.12` or newer;
- `make` on macOS/Linux;
- Node.js only for Web Wallet JavaScript tests.

```bash
make release-check VERSION=0.7.1
make release VERSION=0.7.1
```

The release check runs unit tests, `go vet`, `govulncheck`, the race detector,
Web Wallet cryptography tests, and the BFT integration test. The integration
test creates independent keys, commits the fixed supply, stops one validator,
finalizes a transfer with `3/4` voting power, restores it, and verifies that a
newly generated non-validator archive node can join and catch up. It then
inspects the current-platform archive for forbidden secret-bearing files.

## Security Boundary

The current implementation rejects malformed signatures, replayed nonces,
incorrect network IDs, inflated supply, wrong token charges, duplicate
transactions, invalid checkpoint state, oversized requests, and many
state-amplification paths. Real four-validator consensus and recovery have been
tested locally and on the deployed network.

No financial network is impossible to compromise. Before real-value public or
exchange use, TEON still needs:

- independent protocol, application, wallet, and infrastructure audits;
- fuzzing and sustained adversarial public testnet operation;
- ABCI state-sync snapshots and restore drills;
- validator admission, removal, key rotation, and upgrade governance;
- sentry topology, monitoring, paging, DDoS protection, and capacity results;
- HSM or threshold custody and exchange-specific operational review.

Keep `exchange_ready=false` until those gates are complete.
