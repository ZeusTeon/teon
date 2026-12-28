# TEON Exchange Integration

This guide defines the deposit and withdrawal boundary for exchanges, brokers,
custodians, and payment processors. Trading, matching, market making, order
books, compliance, and customer accounting remain inside the integrating
exchange. TEON provides settlement through committed transfers.

> TEON currently reports `exchange_ready=false`. The versioned API is ready for
> integration testing, but the network has not completed independent audits,
> public adversarial testnet operation, external custody review, or the other
> production gates listed in `README.md`.

## Contract

The stable integration prefix is `/exchange/v1`.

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

The source contract is `exchangeapi/openapi.yaml`. Every node also serves the
same file at `/exchange/v1/openapi.yaml`, so an exchange can generate a client
for its preferred language. A maintained Go client is available in
`teon.network/exchangeclient`.

All monetary values in this API are base-10 integer strings. Never use the
legacy floating-point display fields for accounting.

```text
native asset id:       TEON
native symbol:         TEON
decimals:              8
1 TEON:                100000000 atomic units
total supply:          1000000000000000000000 atomic units
protocol transfer fee: 0 atomic units
```

Identify user-created tokens by their 64-character `asset.id`, never by symbol
or name. Symbols are not globally unique and a token named USDT is not official
Tether USDt.

## Deposit Ingestion

Run at least two independently monitored API/archive nodes. Verify
`network_id`, the pinned `genesis_hash`, `node_ready`, `integration_api_ready`,
consensus mode, and chain height before ingesting. Pin the genesis hash only
after the one-time initial allocation has committed; that allocation is part
of TEON's genesis block.

1. Call `/exchange/v1/events` without a cursor for the first page.
2. Read events in response order.
3. Use `event.id` as the permanent idempotency key.
4. Accept `native_transfer` for TEON or `token_transfer` for a specifically
   listed token id.
5. Require `event.final=true`, the expected destination address, a positive
   `amount_units`, and the expected asset id.
6. Map the deposit by its unique destination address or signed `memo`.
7. In one database transaction, insert the unique event id, credit the customer,
   and persist `next_cursor`.
8. Continue immediately while `has_more=true`; otherwise poll again.

Do not advance the cursor separately from customer crediting. A process crash
between those writes would otherwise lose a deposit. Put a unique database
constraint on `(network_id, event_id)` so retries cannot double-credit.

TEON supports an optional signed memo for shared exchange addresses:

```text
1 to 64 characters: A-Z a-z 0-9 . _ - :
```

Unknown, missing, or duplicate memos should enter manual review. Never identify
a customer by a deliberately unusual transfer amount.

The example watcher prints matching deposits and the cursor:

```bash
go run ./examples/exchange-deposit-watcher \
  -node https://node.example.com \
  -address YOUR_DEPOSIT_ADDRESS \
  -cursor LAST_COMMITTED_CURSOR
```

It is an integration example, not a production database writer.

## Withdrawals

Private keys, seeds, and unsigned customer withdrawal instructions must never
be sent to a TEON node.

1. Validate the destination with `/exchange/v1/addresses/validate`.
2. Apply the exchange's compliance, approval, velocity, and address controls.
3. Read the hot-wallet account and confirm `available_balance_units`.
4. Serialize every outgoing transaction from that address. TEON uses one
   strictly increasing nonce across native and user-token operations.
5. Build the exact transaction with `fee_units="0"` and the returned
   `next_nonce`.
6. Sign in an HSM, threshold signer, or isolated signing service.
7. Submit only the signed transaction to
   `/exchange/v1/transactions/broadcast`.
8. Poll `/exchange/v1/transactions/{id}` until `final=true`.
9. Reconcile the resulting event and balance before marking the withdrawal
   complete.

If a broadcast times out, query the deterministic transaction id before
signing a replacement. Never blindly issue a second transaction with the same
nonce.

The Go package builds an HSM-ready digest:

```go
payload, err := exchangeclient.BuildTransfer(
    network.NetworkID,
    hotWalletAddress,
    destination,
    exchangeapi.NativeAssetID,
    amountUnits,
    memo,
    account.NextNonce,
    time.Now().UnixMilli(),
)
if err != nil {
    return err
}

// Sign payload.Digest[:] directly with P-256 ECDSA. Do not hash it again.
derSignature, err := hsm.SignP256(payload.Digest[:])
if err != nil {
    return err
}
rawSignature, err := exchangeclient.RawP256SignatureFromDER(derSignature)
if err != nil {
    return err
}
signed, err := exchangeclient.AttachRawSignature(payload, rawSignature)
if err != nil {
    return err
}
result, err := client.Broadcast(ctx, signed)
```

## Signing Format

A TEON address is the lowercase hexadecimal concatenation of the 32-byte P-256
public-key X coordinate and 32-byte Y coordinate. It is 128 characters and has
no `04` prefix.

For a native transfer, create compact JSON with lexicographically sorted keys:

```json
{"amount_units":"100000000","fee_units":"0","from":"...","memo":"customer:123","network_id":"teon-mainnet","nonce":1,"timestamp":1760000000000,"to":"..."}
```

Omit `memo` when empty. A token transfer also includes:

```json
{"token_id":"64 lowercase hex characters","type":"token_transfer"}
```

The transaction id is lowercase hex `SHA-256(canonical_json)`. The signing
digest is `SHA-256(ASCII(transaction_id))`. Sign that 32-byte digest with
ECDSA P-256. The API signature is lowercase hex `r || s`, with each integer
left-padded to 32 bytes. `RawP256SignatureFromDER` converts common DER output.
The HTTP API transports `transaction.timestamp` as a decimal string to avoid
loss of 64-bit precision; it is a JSON integer in the canonical signing object.

## Operations

- Keep validator RPC, ABCI, and private keys off public interfaces.
- Put public API nodes behind TLS, rate limiting, DDoS controls, and monitoring.
- Set `TEON_TRUST_PROXY=true` only when the node accepts HTTP traffic exclusively
  from a trusted local or private reverse proxy; otherwise forwarded client
  addresses can be forged.
- Alert on node readiness, height divergence, archive errors, deposit lag,
  balance drift, failed withdrawals, and nonce conflicts.
- Back up `data/teon/tx_archive` and test restoration.
- Compare heights and event ids across redundant nodes before large credits.
- Reconcile internal liabilities against on-chain balances continuously.
- Pause deposits and withdrawals during upgrades until redundant nodes agree.

The OpenAPI and Go client reduce implementation work, but they do not replace
an exchange's custody design, listing review, legal review, or production
certification.
