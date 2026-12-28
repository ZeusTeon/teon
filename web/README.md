# TEON Web Wallet

TEON Web Wallet is a dependency-free static client for the TEON API. It is
included in node releases but is not part of validator consensus.

For local development:

```bash
make up
```

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/). The local node serves
the same `web/` files for convenience.

For public deployment, host the files on a dedicated HTTPS website such as
`teon.io` and reverse proxy `/api/*` and `/health/*` to a private API node.
Stopping the website does not stop validators.

The supplied Caddy example also routes `/trade/*` to the optional loopback
trade gateway while blocking its administrative route from the public edge.

## Languages

English is the default on first visit. The language selector stores the user's
choice in `localStorage`.

The wallet includes 16 languages:

- English;
- Russian;
- Spanish;
- Simplified Chinese;
- Hindi;
- Arabic;
- Portuguese;
- French;
- German;
- Japanese;
- Korean;
- Turkish;
- Indonesian;
- Italian;
- Ukrainian;
- Polish.

Arabic switches the layout to RTL. Addresses, identifiers, and hashes remain
left-to-right. Translation completeness is checked by `i18n-test.cjs`.

## Themes

The first visit uses the dark theme. A segmented theme control switches between
dark and light modes and stores the choice in `localStorage`. Both themes use
the same semantic status colors, focus indicators, responsive constraints, and
RTL behavior.

## User Features

- create, lock, unlock, import, and export a wallet;
- verify matching public/private key material during import;
- show exact TEON and token balances;
- sign and send zero-protocol-fee TEON transfers with an optional exchange memo;
- create fixed-supply user tokens using the current TEON creation charge;
- transfer user tokens without a protocol transfer fee, including an optional memo;
- show receipts and committed confirmation status;
- select and remember a compatible API endpoint;
- show network identity and readiness before signing.
- buy TEON through a configured provider-hosted crypto invoice;
- sell TEON to a configured settlement operator and choose the payout asset,
  network, wallet address, and optional memo/tag;
- use BTC/Bitcoin, ETH/Ethereum, SOL/Solana, TON/Toncoin, XRP/XRP Ledger,
  XMR/Monero, ADA/Cardano, and USDT on Ethereum, TRON, or Solana with the
  default gateway configuration;
- connect an injected Ethereum, Solana, or TRON wallet to fill only its public
  payout address, while retaining manual entry for every network;
- enter TON, XRP, XMR, and ADA payout addresses manually; include an XRP
  destination tag if the receiving wallet or exchange requires one;
- restore and poll a protected trade order using an unguessable order token.
- see one shared operator sale inventory across all enabled payment assets;
  it refreshes every 15 seconds and a buy reserves stock before checkout;
- see the current CometBFT validator-set size when the connected node can
  reach its local consensus RPC (this is not an online-server count).

The wallet uses string-valued atomic units and does not rely on floating-point
math for consensus amounts.

Trade quoting also uses integer arithmetic. The displayed USD price comes from
the operator gateway and is not a protocol peg or a market-price guarantee.
The displayed sale inventory is operator-managed and is not proof of on-chain
custody. The website does not store or connect the operator's external crypto
wallets; those destinations are configured in the payment-provider account.

## Key Storage

New private keys are stored in `localStorage` only as AES-256-GCM ciphertext.
PBKDF2-SHA256 with a random salt and 310,000 iterations derives the encryption
key from the wallet password. The password, decrypted private key, and
administrator token are not persisted by the wallet.

An exported `*.teon-vault.json` file is encrypted. Legacy plaintext wallet
storage is migrated only after successful encryption and then removed.

This protects against simple local disclosure, but not against:

- a compromised browser or operating system;
- malicious extensions;
- phishing domains;
- a modified frontend;
- stolen passwords;
- vulnerable client-side dependencies or platform cryptography.

Large balances, project treasury funds, and exchange withdrawals require an
independently reviewed hardware or threshold signer and an isolated approval
workflow.

## Initial Supply

Creating the first browser wallet does not reserve the native supply. The first
valid claim committed by validator consensus receives the complete fixed TEON
supply.

For an operated network, create the treasury offline and use `teonctl
claim-supply` through a loopback-only administrator API. Do not expose the
administrator token in a public website and do not use an ordinary browser
profile for the treasury ceremony.

## API And CORS

The default API URL is the website's own origin. A same-origin reverse proxy
means users do not need to configure CORS:

```text
https://teon.io/          -> static Web Wallet
https://teon.io/api/*     -> private TEON API
https://teon.io/health/*  -> private TEON API
https://teon.io/trade/*   -> optional loopback trade gateway
```

When the frontend and API intentionally use different origins, configure exact
HTTPS origins:

```dotenv
TEON_CORS_ORIGINS=https://teon.io,https://www.teon.io
```

Production configuration rejects wildcard and opaque origins. Public API nodes
need reverse-proxy limits, DDoS controls, monitoring, and no validator or
treasury keys.

## Run Checks

From the repository root:

```bash
make web-test
```

This checks JavaScript syntax, translation coverage, signing compatibility,
wallet encryption/import, API flows, and basic DOM behavior.

The project still needs real-device accessibility, browser compatibility,
content-security-policy, phishing-resistance, and independent frontend security
review before a real-value launch.

## Trade Boundary

The browser never receives payment-provider secrets, a gateway administrator
token, or the settlement-wallet private key. Provider checkout runs on the
provider's HTTPS page. For a sell, the browser signs only the exact TEON
transfer after user confirmation, and the gateway independently checks finality.
Connecting an external payout wallet only reads its public receiving address;
the site never asks that wallet to sign or send BTC, ETH, SOL, or USDT.

The current gateway uses operator settlement. It is not an atomic swap and is
not fully automatic. Read [the gateway guide](../node/TRADE_GATEWAY.md) before
enabling it.

## Scope

The wallet does not provide bank-card/fiat purchasing, an exchange order book,
token-sale escrow, an AMM, liquidity pools, official issuer verification, or
institutional custody. Those systems require separately designed and audited
protocols, licensed providers where applicable, and legal/compliance controls.

A user-created token called `USDT` is not official Tether USDt.
