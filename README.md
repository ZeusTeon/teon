# TEON

**The Extensible Open Network**

Developer: **Zeus**

TEON is an experimental fixed-supply asset network. This monorepo contains the
Go application, CometBFT integration, operator tooling, command-line wallet,
multilingual Web Wallet, release packaging, and documentation.

**Try it locally:** run `make testnet` from source. For the deployed network,
see the [wallet](https://teon.nexus/), [live validator set](https://teon.nexus/api/validators)
and [release checksums](https://teon.nexus/downloads/checksums.txt).

> **Current status:** a four-validator BFT network, one-validator failover,
> transaction finality, and lagging-node catch-up are implemented and tested
> locally and on the deployed network. TEON is not yet approved for real-value public mainnet or exchange
> custody. `exchange_ready=false` is intentional until independent audits,
> public adversarial testing, state sync, governance, and institutional custody
> controls are complete.

## Downloads

TEON 0.7.1 nodes join the deployed network. For isolated development use
`make testnet` from source instead. Check the [SHA-256 sums](https://teon.nexus/downloads/checksums.txt)
before running a binary. Extract into a fresh directory, then follow the
[launcher instructions](QUICKSTART.md#use-a-release).

| Platform | Intel / AMD 64-bit | ARM64 |
|---|---|---|
| Linux | [amd64](https://teon.nexus/downloads/teon-node_0.7.1_linux_amd64.tar.gz) | [arm64](https://teon.nexus/downloads/teon-node_0.7.1_linux_arm64.tar.gz) |
| macOS | [Intel](https://teon.nexus/downloads/teon-node_0.7.1_darwin_amd64.tar.gz) | [Apple silicon](https://teon.nexus/downloads/teon-node_0.7.1_darwin_arm64.tar.gz) |
| Windows | [x64](https://teon.nexus/downloads/teon-node_0.7.1_windows_amd64.tar.gz) | [ARM64](https://teon.nexus/downloads/teon-node_0.7.1_windows_arm64.tar.gz) |

The four validator hosts currently have a common operator. Admission is
permissioned. The entire native supply went to one reserved treasury address
at launch. No public token sale or automatic exchange is enabled on the site.

## Network Model

Release `0.7.1` includes a pinned public genesis and automatic full-node joining
through the normal start launcher. Validator admission requires signatures from
more than two thirds of existing voting power and preserves balances and
history. See [validator onboarding](node/VALIDATORS.md) for the joining,
approval, activation, and bootstrap limitations.

```text
Web Wallet / CLI / Exchange API
                |
                v
       TEON Go application
         balances and tokens
                |
             ABCI 2.0
                |
                v
           CometBFT
      validator voting and P2P
```

Each validator runs TEON and CometBFT on the same server. CometBFT connects
directly to other validator IPs on TCP `26656`; validator servers do not need
website DNS records. The website is a separate client and may use `teon.io`
with HTTPS without becoming part of consensus. An optional trade gateway may
run beside the website. It creates hosted crypto payment invoices and verifies
cross-system settlement, but it does not join consensus or receive validator
keys.

## Protocol Summary

| Property | Implementation |
|---|---|
| Native supply | `10,000,000,000,000 TEON`, allocated once |
| Precision | `100,000,000` atomic units per TEON |
| Ordinary transfer fee | `0 TEON` |
| Validator/mining issuance | `0 TEON` |
| Account signatures | ECDSA P-256 |
| Consensus | CometBFT ABCI 2.0 validator quorum |
| User tokens | Fixed supply, no repeat mint |
| Token creation cost | `100 TEON`, `+100`, capped at `10,000 TEON` |
| Wallet languages | 16, English by default |
| Wallet theme | Dark by default, remembered dark/light choice |
| TEON hot state | 60,000 blocks or 100 MB, then checkpoint compaction |
| Validator block retention | 60,000 by default; archive nodes use unlimited |

Zero-fee transfers require compiled mempool and state limits. They do not make
network capacity free or unlimited.

## Fast Local Start

Requirements for source use: Go `1.26.12+` and `make`.

For a disposable four-validator network with its own Web Wallet and funded
test treasury, run `make testnet` on macOS/Linux. Open
[127.0.0.1:28081](http://127.0.0.1:28081/) and stop with Ctrl+C.
See the [developer quick start](QUICKSTART.md#four-validator-testnet).
Use `make benchmark` separately to measure local finalized transfers.

For the single-validator development mode:

```bash
make up
```

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/).

```bash
make status
make down
```

This starts both TEON and CometBFT. The automatically generated local network
has one validator and is for development only. Its supply and transaction
history cannot later be converted into the production network.

Ready archives use:

```bash
./scripts/teon-up.sh
./scripts/teon-status.sh
./scripts/teon-down.sh
```

Windows uses the matching `.cmd` files.

## Production Validator Bundles

Only for a **new, independent chain**. Replace the example network ID with a
unique one. To join TEON Mainnet use the bundled release and
[validator admission](node/VALIDATORS.md), not `init-network`.

```bash
cd node
make build

./bin/teonctl init-network \
  --treasury-address YOUR_OFFLINE_TREASURY_PUBLIC_ADDRESS \
  --output ../../teon-validator-bundles \
  --network-id my-unique-network \
  --host 203.0.113.10 \
  --host 203.0.113.11 \
  --host 203.0.113.12 \
  --host 203.0.113.13
```

The command creates one shared genesis and unique private keys for every
server. It refuses fewer than four validators and refuses to overwrite an
existing directory. Keep the generated directory outside the repository and
back it up offline.

Read/API capacity is expanded with unique non-validator nodes, never by copying
a validator directory:

```bash
./bin/teonctl init-full-node \
  --output ../../teon-api-node-1 \
  --genesis ../../teon-validator-bundles/validator-1/data/cometbft/config/genesis.json \
  --genesis-sha256 GENESIS_SHA256_FROM_NETWORK_JSON \
  --name api-node-1 \
  --host 198.51.100.20 \
  --archive \
  --peer NODE_ID_1@203.0.113.10:26656 \
  --peer NODE_ID_2@203.0.113.11:26656
```

Full nodes verify and follow the chain but have no voting power. Public users
should connect through at least two public sentry/full nodes while validator
addresses remain allow-listed.

See [Node reference](node/README.md) for deployment, ports, systemd services,
storage roles, treasury creation, APIs, and exchange integration boundaries.

## First Treasury

Create the wallet offline:

```bash
node/bin/teonctl create-wallet \
  --name "TEON Treasury" \
  --output /secure/offline/TEON-Treasury.wallet.json
```

After the validator quorum is ready, claim the fixed supply from one
loopback-only validator API:

```bash
node/bin/teonctl claim-supply \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --env-file node/.env
```

The first committed valid claim receives the entire supply and cannot be
reversed. The wallet private key must not live in Git, chat, or on every
validator.

After the claim, move only a limited sale inventory into a separate
distribution wallet:

```bash
node/bin/teonctl send \
  --wallet /secure/offline/TEON-Treasury.wallet.json \
  --to DISTRIBUTION_WALLET_ADDRESS \
  --amount 1000000 \
  --memo inventory:initial \
  --server https://api.teon.io
```

Do not import the main treasury into the public website. The website and trade
gateway should use a separately controlled settlement wallet.

## User Tokens And Web Wallet

The Web Wallet can create wallets, sign locally, send and receive TEON, create
fixed-supply tokens, transfer those tokens, and use an optional operator
gateway to buy or sell TEON for configured cryptocurrencies. English is the default;
Russian, Spanish, Chinese, Hindi, Arabic, Portuguese, French, German, Japanese,
Korean, Turkish, Indonesian, Italian, Ukrainian, and Polish are selectable.

A token named `USDT` is not official Tether USDt. Official issuer integration
requires the issuer's approval and controls not present in a generic fixed
supply token.

Crypto purchase and sale use provider invoices plus operator settlement. They
are not a trustless swap, exchange order book, market-price oracle, or promise
that TEON is worth one dollar. TEON still does not include bank-card/fiat
purchasing, an AMM, liquidity pools, or institutional custody.

The default gateway rails are BTC on Bitcoin, ETH on Ethereum, SOL on Solana,
TON (Toncoin), XRP on XRP Ledger, XMR on Monero, ADA on Cardano, and USDT on
Ethereum (ERC20), TRON (TRC20), or Solana. For a TEON sale, the user may connect
an injected Ethereum, Solana, or TRON browser wallet to fill the public payout
address, or enter any payout address manually. TON, XRP, XMR, ADA, and BTC use
manual address entry. Custodial XRP addresses may require a destination tag.
The browser never requests an external-wallet seed phrase or private key.
Buyers complete crypto payment on the provider's HTTPS checkout.

## Build And Test

```bash
make release-check VERSION=0.7.1
make release VERSION=0.7.1
```

The complete gate includes tests, `go vet`, `govulncheck`, the race detector,
Web Wallet cryptography checks, four-validator failover, lagging-validator recovery, a
new non-validator archive-node catch-up, and release archive secret checks.

## Repository Layout

```text
node/                    Go application, CometBFT adapter, CLI, operator tools
web/                     dependency-free multilingual Web Wallet
README.md                international project entry point
QUICKSTART.md            compact user guide
WHITEPAPER.md            protocol and security model
```

## Security

TEON validates signatures, network IDs, sequential nonces, fixed supply,
balances, token charges, deterministic application state, block proposals,
request sizes, and state growth limits. CometBFT supplies independent validator
keys, quorum voting, PEX, and committed finality.

No system can be described honestly as impossible to hack. Before real funds,
TEON still requires independent audits, fuzzing, public testnet operation,
state-sync snapshots, validator lifecycle governance, upgrade procedures,
monitoring, DDoS planning, backup restoration drills, and HSM or threshold
custody.

## Documentation

- [Quick Start](QUICKSTART.md)
- [Node reference](node/README.md)
- [Web Wallet reference](web/README.md)
- [Whitepaper](WHITEPAPER.md)
- [Development guide](node/DEVELOPMENT.md)
- [Release guide](node/RELEASE.md)
- [Exchange integration](node/EXCHANGE_INTEGRATION.md)
- [Exchange OpenAPI](node/exchangeapi/openapi.yaml)
- [Optional crypto trade gateway](node/TRADE_GATEWAY.md)

## Licensing

The original TEON code is published for review with no open-source license.
All rights reserved. Third-party components retain their respective licenses.
