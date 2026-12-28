# TEON Whitepaper

**The Extensible Open Network**  
Protocol draft 0.6 - August 2026

## Abstract

TEON is an experimental fixed-supply asset network designed for simple
transfers and user-issued fixed-supply tokens. The TEON application is a
deterministic state machine connected to CometBFT through ABCI 2.0. CometBFT
orders transactions, reaches validator consensus, distributes blocks, and
provides committed finality. TEON validates signatures, nonces, balances,
native-supply invariants, and token rules.

Ordinary transfers have no protocol fee and validators receive no inflationary
reward. The native supply is created exactly once, user tokens cannot be minted
again, and token creation locks a deterministic amount of TEON in a protocol
vault. These choices make the monetary rules simple, but they also require
explicit rate limits, capacity planning, and an external validator operating
model.

TEON has passed local four-validator failover, recovery, and non-validator
archive-node catch-up tests. It has not
completed the independent security, economic, governance, and operational work
required for a public real-value mainnet or exchange custody. This document
describes the implementation and its limits; it is not an investment promise.

## 1. Goals

TEON is built around the following goals:

1. A finite native supply with no hidden or repeat issuance path.
2. Locally signed transactions and deterministic validation.
3. Independent validator identities and Byzantine fault tolerant consensus.
4. No protocol fee for ordinary native-asset and token transfers.
5. Fixed-supply user tokens with a predictable native-asset creation charge.
6. Bounded application hot history and configurable consensus-block retention.
7. Straightforward node packaging, startup, shutdown, and recovery.
8. An API suitable for wallets and future exchange adapters.

The current implementation does not claim unlimited throughput, absolute
security, price stability, decentralization by itself, or exchange readiness.

## 2. Architecture

```text
Wallet / CLI / Exchange adapter
              |
              v
        TEON HTTP API
              |
              v
   TEON deterministic application
       balances, nonces, tokens
              |
           ABCI 2.0
              |
              v
          CometBFT
  proposal, voting, finality, P2P
```

Every validator server runs two local processes:

- `teon-server` exposes the TEON API and ABCI application;
- `cometbft` owns the validator key, consensus, P2P, mempool, and block sync.

ABCI and CometBFT RPC listen on loopback by default. Validators connect to one
another directly on TCP `26656` using unique node and validator keys. They do
not depend on the website, its DNS name, or its availability.

The website is a client. It may be hosted at `teon.io` and reverse proxy API
requests to a separately operated API node. Taking the website offline must not
stop validators from reaching consensus.

## 3. Native Asset

The native asset is TEON.

| Property | Value |
|---|---|
| Total supply | `10,000,000,000,000 TEON` |
| Atomic units per TEON | `100,000,000` |
| Transfer protocol fee | `0 TEON` |
| Block reward | `0 TEON` |
| Inflation | none |

The canonical supply is represented as an integer number of atomic units:

```text
1 TEON = 100,000,000 atomic units
```

Floating-point values are not used for consensus accounting. API clients and
exchange ledgers must transport and store atomic-unit amounts as decimal
strings or lossless integers.

### 3.1 Initial Allocation

There is no private key compiled into the software and no automatically
generated production treasury wallet. An operator creates a wallet offline
before initializing the network and reserves its public address in genesis.
After the network reaches quorum, that wallet submits a signed supply claim
through `teonctl`. Only the reserved address can claim the supply.

The state transition accepts only the first valid committed claim and assigns
the exact configured supply. Once assigned, the supply-available flag becomes
false permanently. Nodes independently validate the transition; changing an
environment variable cannot mint additional TEON.

The first claim is operationally irreversible. Treasury-key generation,
backup, custody, and the claim ceremony therefore need independent witnesses
before a public launch.

## 4. Accounts And Signatures

A wallet contains an ECDSA P-256 private key. Its public key is encoded in the
address format used by TEON. Transactions contain:

- protocol version;
- network identifier;
- transaction kind;
- sender and recipient;
- amount or token operation;
- sender nonce;
- optional signed ASCII memo for exchange routing;
- public key;
- digital signature.

The memo is limited to 64 characters from `A-Z a-z 0-9 . _ - :`. Empty memos
are omitted from the canonical payload, preserving compatibility with earlier
transactions. The signed payload uses canonical serialization. A validator
rejects a transaction if the signature, network identifier, address derivation, nonce,
amount, balance, token rule, or size limit is invalid.

Private keys remain client-side in the Web Wallet and CLI. Browser storage is
not institutional custody: production treasuries and exchange hot wallets need
HSM, threshold-signing, access-control, and recovery designs outside the
current repository.

## 5. Transaction Ordering

Each account has a monotonically increasing nonce. A valid transaction uses
the next committed nonce for that sender. This prevents replay after commit and
makes account history deterministic.

Clients must serialize outgoing transactions per account and wait for commit
before asking for the next nonce. The HTTP nonce endpoint reports committed
state and does not reserve nonces for transactions already waiting in the
CometBFT mempool.

CometBFT proposes an ordered transaction list. The TEON application checks the
proposal, executes valid transitions in that order, commits the resulting
state atomically, and returns a deterministic application hash.

## 6. User-Issued Tokens

A user may create a token with:

- a unique normalized symbol;
- a display name;
- a fixed integer supply;
- an owner address.

The complete token supply is assigned to the creator when the creation
transaction commits. There is no subsequent mint operation. Transfers cannot
create units, take balances below zero, or change the token definition.

Creating a token moves TEON from the creator to the protocol fee vault:

```text
cost(n) = min(n * 100 TEON, 10,000 TEON), for n >= 1
```

The first user token costs `100 TEON`, the second `200 TEON`, and the cost rises
by `100 TEON` until the cap of `10,000 TEON`. The index is consensus state, so
every validator computes the same charge. The vault is not a spendable P-256
account, so the locked TEON cannot be reassigned under the current protocol. It
remains part of the fixed total supply and is not newly issued to an operator
or validator.

The charge reduces casual namespace abuse but is not an identity, trademark,
quality, reserve, or regulatory guarantee. Anyone can create a symbol that
resembles a known asset. A token called `USDT` is not Tether USDt unless the
official issuer integrates and operates it under its own controls.

## 7. Consensus And Finality

TEON uses CometBFT's validator voting and ABCI application interface. Validator
public keys and voting powers are defined in the shared genesis document.
Generated networks currently assign equal voting power.

For a four-validator set with equal power:

- one unavailable validator leaves `3/4` voting power and the network can
  continue;
- safety requires Byzantine voting power to remain below one third;
- liveness requires more than two thirds of voting power to communicate and
  participate.

Two validators out of four are not a quorum. Adding server replicas does not
automatically improve Byzantine tolerance; voting-power distribution,
independent operators, network topology, key custody, and software diversity
matter.

A successful CometBFT commit is the protocol finality point. Wallets and
integrations may still wait for additional heights as an operational policy,
but TEON does not use probabilistic proof-of-work confirmations.

New validators are admitted by an on-chain request carrying the candidate's
ownership proof and signatures from more than two thirds of current voting
power. Requests bind the network, sequence, and expiry height. A committed
admission at height H changes the consensus set at H+2 without resetting
balances. New members have equal voting power 10, with a maximum of 128.
Current members control admissions; the protocol is not permissionless staking.
Removal, key rotation, and coordinated upgrades remain incomplete.

An explicit two-validator bootstrap can commit while both validators are
online, but cannot tolerate either becoming unavailable. It is an initial
deployment mode rather than the four-validator fault-tolerant configuration.

## 8. Deterministic State

The consensus application hash commits to economic state:

- network identifier;
- reserved treasury address, validator admission sequence, current and pending validator sets;
- positive native balances;
- account nonces;
- token definitions;
- positive token balances.

Maps are sorted before hashing and amounts use canonical integer forms.
Wall-clock time, local file paths, logs, pending mempool transactions, and local
retention choices do not affect this hash.

Every validator executes the same block from the same previous state and must
produce the same application hash. A disagreement causes consensus-visible
failure instead of silently accepting divergent balances.

State is persisted through atomic file replacement. Local startup validates
the persisted state before serving requests. Crash consistency between the
application file and CometBFT replay is a critical area for continued fault
injection testing.

## 9. Storage And Compaction

TEON separates economic state from historical data.

The TEON hot chain is bounded by protocol constants:

- compact after `60,000` retained application blocks;
- compact the oldest `30,000`;
- also enforce an approximate `100 MB` hot-chain ceiling.

Compaction records a checkpoint commitment and keeps a recent tail. It does not
merge unrelated transactions into a spendable transaction or modify current
balances. Because all validators compact by the same deterministic rules,
different environment settings cannot create consensus conflicts.

CometBFT block retention is a local operator policy:

```text
TEON_COMETBFT_RETAIN_BLOCKS=60000  # bounded validator
TEON_COMETBFT_RETAIN_BLOCKS=0      # complete archive
```

Local pruning does not change balances or the application hash. Until TEON
implements authenticated state-sync snapshots, at least one protected archive
node should retain full CometBFT history so a new node can synchronize from
genesis. Multiple independently backed-up archive nodes are preferable.

The transaction receipt archive can also grow. Operators need explicit
retention, export, and backup policies for receipts required by accounting or
compliance.

## 10. Zero-Fee Operation

An ordinary transfer charges no TEON and produces no validator reward. This
removes a user-facing protocol fee but does not remove infrastructure cost or
denial-of-service risk.

TEON applies:

- HTTP body and transaction size limits;
- per-client request rate limits;
- mempool limits configured in CometBFT;
- balance and nonce validation;
- fixed state-growth rules;
- a protocol-vault charge for token creation.

Public operators still need edge rate limiting, DDoS protection, connection
limits, observability, and a policy for abusive clients. An exchange or hosted
wallet may impose its own withdrawal or service fee; that is not a TEON
protocol fee.

## 11. Network Roles

A practical deployment separates responsibilities:

### Validator

Holds a validator signing key, participates in consensus, and exposes only P2P
TCP `26656` to other validators or the intended P2P network. ABCI, CometBFT RPC,
and the TEON administrator API stay on loopback or a private management network.

### Archive Node

Retains complete CometBFT history and protected backups. `teonctl
init-full-node --archive` verifies a trusted genesis fingerprint, requires at
least two peers, and creates a unique non-validator bundle with unlimited
CometBFT retention.

### API Node

Serves wallets and integrations through an HTTPS reverse proxy. It should not
hold treasury keys and ideally should not carry consensus voting power.
The same full-node generator creates bounded API nodes without adding their
keys to the genesis validator set.

### Website

Hosts static wallet assets and forwards API paths to an API node. It is not a
validator and cannot change consensus state without a correctly signed user
transaction.

### Optional Trade Gateway

Creates provider-hosted cryptocurrency invoices, validates payout addresses,
checks signed provider callbacks, and verifies final TEON settlement. It stores
order metadata but no TEON private key. The current design uses an operator to
complete the opposite side of each settlement, so it is not an atomic swap,
decentralized exchange, price oracle, or protocol guarantee of a one-dollar
TEON price.

### Exchange Adapter

The versioned `/exchange/v1` API provides exact-unit account reads, address
validation, globally ordered cursor-based committed events, deterministic
transaction lookup, an optional signed routing memo, and externally signed
transaction broadcast. Its OpenAPI contract and Go client are shipped with the
node. An integrating exchange still maintains deposit mapping, serialized
withdrawal queues, reconciliation, hot/cold custody, idempotency, and incident
controls.

## 12. Security Model

The implemented controls include:

- independent validator and P2P keys;
- deterministic ABCI proposal validation and execution;
- signed account transactions;
- network-domain separation;
- sequential nonces and replay rejection;
- fixed native and token supply invariants;
- bounded request and state growth;
- loopback defaults for privileged interfaces;
- strong administrator-token checks in production mode;
- strict production CORS validation;
- atomic application persistence;
- versioned release archives and SHA-256 checksums.

Important remaining risks include:

- no independent protocol or implementation audit;
- no continuous public adversarial testnet history;
- no application snapshot/state-sync implementation;
- no automated validator rotation or slashing policy;
- no formal upgrade/governance process;
- no HSM or threshold validator/treasury signing integration;
- limited fuzzing and crash/power-loss testing;
- no complete telemetry, alerting, DDoS, or disaster-recovery stack;
- no economic model funding validators in a zero-fee network;
- no formal verification of state transitions.

No useful network can be guaranteed impossible to compromise. Security is an
operational process as well as a property of code.

## 13. Scalability

CometBFT consensus favors deterministic finality over unbounded horizontal
write scaling. More API replicas can scale reads and transaction admission, but
every validator still executes committed transactions.

Safe scaling work should measure:

- sustained and burst transaction throughput;
- consensus latency across real regions;
- mempool behavior under invalid and duplicate traffic;
- state and receipt growth;
- catch-up time after long outages;
- archive bandwidth and restore time;
- API-node and reverse-proxy saturation.

Sharding, rollups, parallel execution, and state-sync snapshots are possible
future directions, not current features. They require protocol design and
security analysis rather than configuration switches.

## 14. Exchange Readiness

The status API intentionally reports:

```json
{"exchange_ready": false}
```

Before changing that status, a real-value launch should complete at least:

1. Independent security audits of protocol, Go node, Web Wallet, and scripts.
2. Public testnet operation with published incidents and fixes.
3. Fuzzing, load, partition, crash, replay, and restore testing.
4. Authenticated snapshots and tested archive recovery.
5. Documented validator admission, rotation, removal, and upgrades.
6. Independent operators across providers, regions, and administrative domains.
7. HSM or threshold custody for validator, treasury, and exchange keys.
8. Monitoring, alerting, DDoS controls, and incident response.
9. Independent exchange deposit/withdrawal adapters with production
   reconciliation and idempotency.
10. Legal, compliance, trademark, and economic review.

Passing local tests is evidence of implemented behavior, not certification.

## 15. Current Verification

The repository includes unit, integration, and race-testable Go packages. Its
four-node integration scenario:

1. creates a shared genesis with four unique validators;
2. starts four independent TEON and CometBFT process pairs;
3. commits the one-time native supply;
4. stops one validator;
5. finalizes a transfer with the remaining `3/4` voting power;
6. restarts the stopped validator;
7. waits for it to catch up;
8. verifies identical committed economic state on all four nodes;
9. generates a fifth non-validator archive node from the trusted genesis;
10. verifies that it block-syncs and reproduces the committed balance;
11. stops every test process.

This test is repeatable locally and should become one part of a wider CI and
long-running testnet program.

## 16. Roadmap

Near-term protocol and operations work:

- application snapshots and CometBFT state sync;
- signed public join manifests and additional operator automation;
- validator lifecycle and coordinated upgrade procedures;
- structured metrics, dashboards, and alerts;
- broader fuzz, fault-injection, and regional load testing;
- hardware-backed and threshold key custody;
- external audits and remediation;
- additional language SDKs and exchange-operated integration certification.

Possible later work:

- governed protocol upgrades;
- independently reviewed token metadata registries;
- issuer-controlled asset extensions where legally appropriate;
- higher-throughput execution layers supported by measured demand.

## 17. Conclusion

TEON now has a clear separation between deterministic asset logic and
independent BFT consensus. Its fixed supply, zero-fee transfers, one-time token
issuance, bounded hot state, and operator tooling are concrete implementation
properties.

The network is still pre-production for real value. The correct path to a
public launch is staged: reproducible testnet, independent operators, measured
failure testing, external audits, custody engineering, and only then a
carefully governed mainnet.
