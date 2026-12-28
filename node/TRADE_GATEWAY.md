# TEON Crypto Trade Gateway

The optional TEON Trade Gateway connects the Web Wallet to a configured crypto
payment provider. It is a separate operator service, not part of validator
consensus, not a decentralized exchange, and not an atomic cross-chain swap.

The gateway currently integrates NOWPayments invoices, estimates, payout
address validation, and signed IPN callbacks. Review the provider's current
API, fees, supported assets, account security, and jurisdiction requirements
before enabling it:

- [NOWPayments API endpoints](https://nowpayments.zendesk.com/hc/en-us/articles/21345824322717-API-and-endpoint-description)
- [NOWPayments IPN signatures](https://nowpayments.zendesk.com/hc/en-us/articles/21395546303389-IPN-and-how-to-setup)
- [NOWPayments supported coins](https://nowpayments.io/supported-coins)

The default payment choices are BTC on Bitcoin, ETH on Ethereum, SOL on Solana,
TON on TON, XRP on XRP Ledger, XMR on Monero, ADA on Cardano, and USDT on
Ethereum (ERC20), TRON (TRC20), or Solana. TON is Toncoin, not a token named
GRAM. NOWPayments currency and payout availability can change, so verify each
enabled asset and the supported payout workflow in the operator account before
opening trading. TON, XRP, XMR, and ADA payout addresses are entered manually.
For a custodial XRP receiving address, copy its destination tag into the memo
field exactly as supplied by the recipient.

## Security Model

The service stores order records and provider identifiers. It does not store a
TEON private key, validator key, treasury key, user wallet password, or
decrypted browser key.

Buy flow:

1. the gateway atomically reserves TEON from one shared sale inventory across
   all enabled payment assets, then creates a provider-hosted crypto invoice;
2. a signed provider IPN moves the order to `payment_received`;
3. the operator sends the exact TEON amount from the settlement wallet;
4. the gateway independently verifies the final TEON transfer before marking
   the order complete.

Sell flow:

1. the provider validates the user's selected payout address and network;
2. the browser signs one exact zero-protocol-fee transfer to the public
   settlement address;
3. the gateway verifies finality and moves the order to `awaiting_payout`;
4. the operator pays the selected crypto asset and records the payout reference.

This operator settlement design prevents a public web process from holding an
unprotected TEON hot-wallet key. It also means settlement is not trustless or
fully automatic. Automated production settlement requires a separately
audited custody signer, reconciliation worker, payout controls, compliance
workflow, and provider account protections.

## Configure

Create a dedicated settlement wallet outside the web server:

```bash
./bin/teonctl create-wallet \
  --name "TEON Trade Settlement" \
  --output /secure/offline/TEON-Trade-Settlement.wallet.json
```

Only its public address goes into the gateway configuration. Keep the private
wallet in the operator custody workflow.

Configure the operator's destination wallets and settlement currency in the
NOWPayments account. A buyer pays the provider-hosted invoice; funds are
delivered according to that provider account's payout settings. Do not place
external-asset private keys in the website or gateway environment.

On the website/API server:

```bash
cp env.trade.example .env.trade
chmod 0600 .env.trade
openssl rand -hex 32
```

Edit `.env.trade`:

```dotenv
TEON_TRADE_ENABLED=true
TEON_TRADE_PUBLIC_URL=https://teon.io
TEON_TRADE_ALLOWED_ORIGIN=https://teon.io
TEON_TRADE_NODE_URL=http://127.0.0.1:8080
TEON_TRADE_ADMIN_TOKEN=<generated-random-value>
TEON_TRADE_SETTLEMENT_ADDRESS=<public-TEON-address>
TEON_TRADE_NOWPAYMENTS_API_KEY=<provider-api-key>
TEON_TRADE_NOWPAYMENTS_IPN_SECRET=<provider-ipn-secret>
TEON_TRADE_RAILS=btc|BTC|Bitcoin;eth|ETH|Ethereum;sol|SOL|Solana;ton|TON|TON;xrp|XRP|XRP Ledger;xmr|XMR|Monero;ada|ADA|Cardano;usdterc20|USDT|Ethereum (ERC20);usdttrc20|USDT|TRON (TRC20);usdtsol|USDT|Solana
```

`TEON_TRADE_TEON_USD_PRICE` is an operator quote. It does not peg TEON to one
dollar, create market liquidity, or guarantee that another venue will use that
price. Start with conservative minimum and maximum order sizes.

When upgrading an existing gateway, keep its `.env.trade` secrets. Replace the
old `TEON_TRADE_RAILS` value with the list above, or remove that line to use
the compiled defaults. Restart `teon-trade-gateway.service` after editing.
The new assets will not appear if the old environment value still overrides
the defaults. Back up `data/trade/orders.json` before upgrading: the first
write migrates its previous order-map format to an inventory-aware envelope.
An upgraded gateway has no listed sale inventory until the operator sets it;
buys fail closed, while sells remain available.

Before accepting buys, set the **free** amount of TEON listed for sale from
the loopback-only admin API. Move at least that amount into the custody wallet
used for buyer settlements, verify its on-chain balance, and keep enough
unlisted liquidity for pending settlements. This listing is an operator limit,
not proof of custody or an automatic on-chain balance check. Selling TEON to
the operator does not automatically add it to the listed amount.

## Start And Stop

For a release installed at `/opt/teon-node`:

```bash
sudo install -d -o teon -g teon -m 0700 /opt/teon-node/data/trade
sudo cp deploy/systemd/teon-trade-gateway.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now teon-trade-gateway.service
```

Check health:

```bash
curl --fail http://127.0.0.1:8090/health/live
curl --fail http://127.0.0.1:8090/trade/v1/config
sudo systemctl status teon-trade-gateway.service
```

Stop, start, or restart:

```bash
sudo systemctl stop teon-trade-gateway.service
sudo systemctl start teon-trade-gateway.service
sudo systemctl restart teon-trade-gateway.service
```

The supplied Caddy example proxies public `/trade/*` routes but returns `404`
for `/trade/v1/admin/*`. The gateway itself listens on loopback by default.

## Operator Settlement

Load the local secret without printing it:

```bash
set -a
. /opt/teon-node/.env.trade
set +a
```

List 50,000 TEON of free inventory (existing order reservations are separate):

```bash
curl --fail -X PUT \
  -H "Content-Type: application/json" \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  --data '{"available_teon":"50000"}' \
  http://127.0.0.1:8090/trade/v1/admin/inventory
```

Check `available_teon` and `reserved_teon`:

```bash
curl --fail \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  http://127.0.0.1:8090/trade/v1/admin/inventory
```

Every buy decreases the shared free amount when the order is created,
regardless of the chosen payment asset. A provider-confirmed failed or expired
invoice releases its reservation; a completed sale consumes it. The local
quote timeout alone does **not** release a buy reservation, because a late
provider payment may still arrive. Reconcile stale `creating_invoice` orders
and provider callbacks before adjusting inventory manually. If a late payment
arrives after stock was relisted, the order requires operator review rather
than silently overbooking. The website refreshes its displayed free amount
every 15 seconds; an in-flight order may change it before the next refresh.

List orders waiting for an operator action:

```bash
curl --fail \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  "http://127.0.0.1:8090/trade/v1/admin/orders?status=payment_received&limit=100"

curl --fail \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  "http://127.0.0.1:8090/trade/v1/admin/orders?status=awaiting_payout&limit=100"
```

For a buy, send the exact TEON amount to the order's `teon_address`, wait for
finality, and submit the TEON transaction ID:

```bash
curl --fail -X POST \
  -H "Content-Type: application/json" \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  --data '{"transaction_id":"TEON_TRANSACTION_ID"}' \
  "http://127.0.0.1:8090/trade/v1/admin/orders/ORDER_ID/complete"
```

For a sell, send the exact estimated asset to the recorded payout address on
the recorded network. Verify memo/tag requirements, wait for the provider
transaction ID, then record it:

```bash
curl --fail -X POST \
  -H "Content-Type: application/json" \
  -H "X-TEON-Trade-Admin: $TEON_TRADE_ADMIN_TOKEN" \
  --data '{"payout_transaction_id":"PROVIDER_OR_CHAIN_REFERENCE"}' \
  "http://127.0.0.1:8090/trade/v1/admin/orders/ORDER_ID/complete"
```

Never complete an order based on a screenshot, email, browser callback, or an
unconfirmed transaction.

## Operational Limits

The built-in JSON order store is capped at 50,000 records and removes terminal
orders older than 90 days on startup. This is suitable for controlled testing
and modest operator volume. High-volume or regulated operation needs a
transactional database, replicated event processing, idempotent jobs,
accounting export, backup/restore tests, fraud controls, sanctions screening,
refund handling, and independent security review.

Run only **one** active trade gateway against its order store. The JSON-file
mutex protects concurrent requests within that process, not two processes on
different hosts. Back up the trade data directory and reconcile provider
invoices after an unclean shutdown. Multiple gateway replicas require a
transactional shared database and distributed reservation mechanism.

Provider payment fees and operator service fees are separate from the TEON
protocol. The TEON transfer itself remains `0 TEON`.
