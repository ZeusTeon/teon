# Joining TEON And Validator Admission

## Start An Independent Node

Official releases contain the public genesis, its SHA-256 fingerprint, and
bootstrap peers in `networks/teon-mainnet/`. Extract a release into a new
directory, then run:

```bash
sh scripts/teon-up.sh
sh scripts/teon-status.sh
sh scripts/teon-down.sh
```

On Windows, use the corresponding `.cmd` launchers. The first start initializes
a unique full node and joins the bundled network without editing configuration.
The full node verifies consensus and transactions but has no voting power.
Source-tree `make up` still creates a disposable local development network.
Never copy another node's data directory or private keys.

The genesis fingerprint is a trust anchor. Verify the release checksum using a
trusted independent source before starting. Public network files contain no
private keys. A new node needs an archive peer that still retains the history
from genesis; snapshot state sync is not implemented yet.

## Apply To Become A Validator

First join as a full node, verify that it has caught up, and arrange reliable
hosting, time synchronization, monitoring, backups, and reachable P2P TCP
`26656`. Keep HTTP API, ABCI, and CometBFT RPC on loopback. Do not clone a
validator key onto a second active machine.

Create a signed request using your own inactive validator key:

```bash
./bin/teonctl validator-request \
  --server https://teon.nexus \
  --key-file ./data/cometbft/config/priv_validator_key.json \
  --output candidate.json
```

Send only `candidate.json` to the existing validator operators. It contains the
candidate public key and an ownership proof, never the private key. Requests
are specific to a network, a governance sequence, and an expiration height.

## Approve A Candidate

Each current validator independently reviews the candidate's public key and
request, then signs the original request on its own server:

```bash
./bin/teonctl validator-approve \
  --server http://127.0.0.1:8080 \
  --key-file ./data/cometbft/config/priv_validator_key.json \
  --request candidate.json \
  --output approval-1.json
```

Use the local API port configured on that validator, such as `18080` on ZEUS.
The signatures are domain-separated from CometBFT block signatures. This
command does not modify CometBFT's double-signing state or send the key to an
API server. Approval means endorsing that exact candidate and admission
sequence; inspect the request before signing.

More than two thirds of current voting power must approve. With two validators
both must sign; with four equal-power validators three must sign. Each approval
file should be made independently from the original candidate request.

Collect the signed files and submit:

```bash
./bin/teonctl validator-submit \
  --server https://teon.nexus \
  --request candidate.json \
  --approval approval-1.json \
  --approval approval-2.json
./bin/teonctl validator-status --server https://teon.nexus
```

Add a third approval for a four-validator network. Submission is not finality:
verify the committed policy using `validator-status`. A change committed at
height H takes effect in consensus at H+2. Subsequent blocks activate the new
set; a second admission waits for the previous change to activate. No genesis
replacement, balance reset, or new token issuance occurs. Duplicate approvals,
unknown signers, altered payloads, expired requests, and replayed sequence
numbers are rejected.

## Bootstrap And Limits

Four independent equal-power validators tolerate one unavailable or faulty
validator. The explicit `init-network --bootstrap` option allows a two-validator
start, which requires both validators online for every commit. It does not
provide single-server failover. The treasury's public address must be reserved
with `--treasury-address`; only its valid ownership proof can claim the fixed
initial supply.

Admissions have equal voting power 10 and are capped at 128 validators. Joining
does not grant TEON, mining rewards, or authority to mint coins. Node operators
pay their own hosting costs. Current validators control admission, so this is
not permissionless proof of stake.

This version supports additions. Validator removal, key rotation, punishment,
and emergency recovery require further governance work. In particular, loss of
one key in the two-validator bootstrap cannot be repaired by the other
validator alone. Preserve offline backups and expand the set promptly.

For automatic Linux startup, root runs the one-time installer:

```bash
sh scripts/install-systemd.sh --home /absolute/path/to/teon-node --user teon
```

Use `--user dev` for an existing unprivileged account. The node itself runs as
that account, not root. Stop or restart with `systemctl stop teon-node` and
`systemctl restart teon-node`; the consensus service follows it.
