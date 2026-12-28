# TEON Node Development

## Requirements

- Go `1.26.12+`;
- Node.js for Web Wallet checks;
- `make`;
- Docker only for optional container work.

## Standard Checks

```bash
make fmt
make lint
make test
make test-race
make build
make test-bft-four-node
```

Local lifecycle:

```bash
make up
make status
make down
```

`make up` starts both the TEON application and CometBFT. Always use
`make down` after manual checks; integration scripts also stop their processes
through cleanup traps.

## Local Testnet And Benchmark

Run `make testnet` from source on macOS/Linux. All four validators use the
normal production startup checks and loopback sockets. The wallet and API
are at `http://127.0.0.1:28081/`. Create a fresh test wallet, then use the
funding command printed in the terminal. The test ID is derived from the
fresh treasury public key. Ctrl+C stops the validators and deletes only this
run's files under `.cache/testnet`. It does not erase browser storage.

Run `make benchmark` separately. It checks failover, recovery and admission,
and uses 1, 4 and 16 concurrent senders for six finalized transfers each.
Each sender signs a self-transfer of one atomic unit and waits for finality
before the next nonce. Funding and refunds are outside the timed sections.
The test checks that the original treasury balance is restored. Only the
loopback benchmark raises the HTTP request limit for status polling.

TPS is finalized transfers divided by wall time, including signing, client
requests and polling at 250 ms. p50 and p95 are end-to-end timings, not
consensus-only latencies. This is a short local comparison, not a capacity
guarantee. Do not run these commands concurrently: they share ports
28081-28085, 26751-26755, 26851-26855 and 26951-26955.

## Packages

```text
blockchain/          deterministic economic state, hot history, token rules
consensus/cometbft/ ABCI 2.0 application and CometBFT RPC submission
transaction/         canonical signed payloads and atomic-unit validation
crypto/              P-256 keys, signatures, and SHA-256 helpers
wallet/              wallet files and key ownership proofs
storage/             atomic state persistence and transaction receipts
network/             legacy-mode peer transport
server/              HTTP API, authentication, limits, and optional static web
config/              runtime paths, production checks, and local policy
internal/networkgen/ shared genesis plus unique validator/full-node bundles
cmd/server/          process wiring and startup validation
cmd/client/          interactive CLI
cmd/teonctl/         network and treasury operator commands
internal/releasepack/  portable archives with normalized ownership and dates
```

## Source Distribution

From the repository root, `make source-release VERSION=0.7.1` creates
`node/dist/teon-source_0.7.1.tar.gz` from the exact list in
`node/scripts/public-files.txt`. Review the list and the contents before
publishing. Update the list when adding files. Never distribute a working
directory, local Git configuration, wallet backups or operator credentials.
Extract into a clean directory and run `make test` before publishing.

The `legacy` consensus mode exists for compatibility and isolated tests.
Production startup requires `cometbft`; new protocol work should target the
ABCI path.

## Consensus Boundary

CometBFT owns:

- validator identities and voting power;
- proposal ordering and consensus rounds;
- P2P peer exchange and block sync;
- mempool transport;
- committed block finality.

The TEON ABCI application owns:

- transaction decoding and canonical envelope versions;
- network, signature, nonce, balance, and token validation;
- deterministic state transitions;
- the economic application hash;
- atomic application persistence.

ABCI, CometBFT RPC, and the TEON application normally communicate over
loopback. Do not expose ABCI or unsafe CometBFT RPC publicly.

## Protocol Invariants

Changing any of the following is a coordinated network upgrade:

- transaction and consensus-envelope versions;
- `NetworkID` domain separation;
- fixed native supply and zero issuance reward;
- zero protocol fee for ordinary transfers;
- atomic units per TEON;
- token fixed-supply semantics;
- token creation fee curve and protocol-vault behavior;
- P-256 address and signature encoding;
- canonical transaction serialization;
- sequential account nonces;
- deterministic proposal execution;
- economic application-hash schema;
- hot-chain compaction thresholds and checkpoint rules;
- transaction, block, token, and state-size limits.

Do not move consensus values into `.env`. Two honest validators must produce
the same result regardless of local retention, filesystem paths, timestamps,
logging, or API configuration.

`TEON_COMETBFT_RETAIN_BLOCKS` is deliberately local. It controls CometBFT
pruning through ABCI `RetainHeight` and must not affect balances or app hash.

## Transaction Lifecycle

1. A client reads the committed account nonce.
2. It creates string-valued `amount_units` and `fee_units`.
3. It includes the exact network identifier and transaction kind.
4. For token creation it includes the deterministic creation charge.
5. It signs the canonical transaction ID.
6. `CheckTx` validates admission against committed state.
7. `PrepareProposal` selects transactions for a bounded proposal.
8. `ProcessProposal` independently verifies the complete ordered proposal.
9. `FinalizeBlock` executes transactions sequentially on cloned state.
10. `Commit` persists state and returns the retention height.

The nonce endpoint does not reserve a nonce for mempool transactions. Clients
must serialize sends per address and wait for commit before constructing the
next transaction.

Never mutate caller-owned or queued transaction objects. Clone at ownership
boundaries and test duplicate/non-contiguous nonces in the same proposal.

## Application Hash

`Blockchain.StateHash` commits only to canonical economic state:

- network ID;
- positive native balances;
- committed account nonces;
- token definitions;
- positive token balances.

Every map is sorted and every amount is represented canonically. Pending
transactions, local hot-block history, timestamps, receipt paths, and
CometBFT retention are excluded.

An empty CometBFT block must leave the app hash unchanged. Add a determinism
test whenever the state schema changes.

## Initial Supply

The initial allocation is a consensus transaction, not a local startup edit.
`QueueInitialSupply` may stage only the exact fixed supply while it remains
available. The first committed valid claim assigns it and permanently closes
the allocation path.

Tests must cover:

- wrong amount;
- invalid ownership proof;
- repeated claim before and after commit;
- restart persistence;
- identical final state across validators.

## Compaction And Storage

TEON hot history compacts deterministically after 60,000 blocks by replacing
the oldest 30,000 with a checkpoint. An approximate 100 MB ceiling may trigger
earlier reduction. Current balances, nonces, and tokens are never reconstructed
from untrusted summary fields.

CometBFT block pruning is separate. Keep at least one archive node with
retention `0` until authenticated snapshots/state sync exist.

Application state and wallet files use write-temp, `fsync`, close, and atomic
rename. Receipt files are immutable and sharded; their long-term retention is
an operator policy.

Crash testing must exercise failures:

- before and after atomic rename;
- between `FinalizeBlock` and `Commit`;
- during CometBFT replay;
- while a validator is offline and catching up;
- during compaction and archive pruning.

## HTTP Security

- request body and header sizes are bounded;
- JSON endpoints accept exactly one document;
- privileged endpoints fail closed without a strong administrator token;
- secret comparison is constant-time;
- bind defaults to loopback;
- CORS defaults to same origin and production rejects `*` and `null`;
- `X-Forwarded-For` is ignored unless `TEON_TRUST_PROXY=true`;
- rate limits apply even though protocol transfer fees are zero;
- production refuses legacy consensus and unsafe local addresses.

Keep validator APIs private. Public traffic should terminate at a hardened
reverse proxy backed by independently generated non-validator API nodes.

## Web Wallet

The Web Wallet has no build dependencies:

```bash
make web-test
```

It defaults to English and supports 16 selectable languages. New wallet
material is encrypted with AES-256-GCM; PBKDF2-SHA256 uses a random salt.
Decrypted material remains in browser memory. This is useful user custody, not
an exchange-grade HSM design.

When a signing payload changes, add a Go/browser cross-language vector.
Go JSON map ordering and browser `canonicalStringify` must remain identical.
Every translation key must exist in every locale and no visible fallback key
may appear in the smoke test.

## Required Protocol Tests

- malformed and non-canonical integer amounts;
- invalid addresses, public keys, and signatures;
- wrong network and unsupported envelope versions;
- replay, duplicate nonce, nonce gaps, and mempool recheck;
- fixed TEON and user-token supplies;
- token charge order and cap;
- proposal size and transaction count bounds;
- deterministic state hash and empty blocks;
- compaction/checkpoint tampering;
- save/load and corrupted state;
- application replay after restart;
- four-validator failover and lagging-node catch-up;
- race detector and `go vet`;
- browser create/import/sign/send/confirm paths.

## Production Gate

Tests in this repository do not certify production security. Keep
`exchange_ready=false` until independent audits, public adversarial operation,
snapshot/state sync, validator lifecycle governance, coordinated upgrades,
monitoring, recovery drills, DDoS controls, and hardware-backed custody are
complete.
