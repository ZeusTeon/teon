const fs = require("node:fs");
const path = require("node:path");
const { webcrypto } = require("node:crypto");

const memoryStorage = new Map();
global.crypto = webcrypto;
global.localStorage = {
  getItem: (key) => memoryStorage.get(key) || null,
  setItem: (key, value) => memoryStorage.set(key, value),
  removeItem: (key) => memoryStorage.delete(key),
};
Object.defineProperty(global, "navigator", {
  configurable: true,
  value: {
    language: "en-US",
    languages: ["en-US"],
    clipboard: { writeText: async () => {} },
  },
});
global.CustomEvent = class CustomEvent {
  constructor(type, options) {
    this.type = type;
    this.detail = options?.detail;
  }
};
global.window = {
  location: { protocol: "http:", origin: "http://127.0.0.1:8080" },
  crypto: webcrypto,
  addEventListener: () => {},
  setInterval,
  setTimeout,
  clearTimeout,
  matchMedia: () => ({ matches: true }),
};
global.document = {
  documentElement: { lang: "", dir: "", dataset: {} },
  addEventListener: () => {},
  dispatchEvent: () => {},
  querySelector: () => null,
  querySelectorAll: () => [],
};

const i18nSource = fs.readFileSync(path.join(__dirname, "i18n.js"), "utf8");
const source = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
const smoke = `
;(async () => {
  const pair = await crypto.subtle.generateKey(
    { name: "ECDSA", namedCurve: "P-256" },
    true,
    ["sign", "verify"],
  );
  const wallet = await walletFromKeyPair("Smoke", pair);
  validateWallet(wallet);
  const importedPrivate = await importPrivateKey(wallet);
  await verifyWalletPair(wallet, importedPrivate);

  const vault = await encryptWallet(wallet, "correct horse battery staple");
  validateVault(vault);
  const restored = await decryptVault(vault, "correct horse battery staple");
  if (restored.public_key !== wallet.public_key || restored.private_key !== wallet.private_key) {
    throw new Error("encrypted wallet round-trip mismatch");
  }

  let wrongPasswordRejected = false;
  try {
    await decryptVault(vault, "wrong password");
  } catch {
    wrongPasswordRejected = true;
  }
  if (!wrongPasswordRejected) throw new Error("wrong vault password was accepted");

  state.privateKey = importedPrivate;
  state.wallet = { public_key: wallet.public_key, name: wallet.name };
  const signatureHex = await signMessage("teon-smoke-message");
  const publicKey = await crypto.subtle.importKey(
    "raw",
    Uint8Array.from([4, ...hexToBytes(wallet.public_key)]),
    { name: "ECDSA", namedCurve: "P-256" },
    false,
    ["verify"],
  );
  const valid = await crypto.subtle.verify(
    { name: "ECDSA", hash: "SHA-256" },
    publicKey,
    hexToBytes(signatureHex),
    encoder.encode("teon-smoke-message"),
  );
  if (!valid) throw new Error("browser-compatible signature verification failed");

  if (decimalToUnits("1.23456789", 8) !== "123456789") {
    throw new Error("decimal conversion mismatch");
  }
  if (calculateTradeQuoteMicros("123.456789", "0.01") !== 1234568n) {
    throw new Error("trade quote conversion mismatch");
  }
  if (validateMemo("exchange:user_123") !== "exchange:user_123") {
    throw new Error("memo validation mismatch");
  }
  let invalidMemoRejected = false;
  try {
    validateMemo("../unsafe");
  } catch {
    invalidMemoRejected = true;
  }
  if (!invalidMemoRejected) throw new Error("unsafe memo was accepted");
  const hashInput = {
    amount_units: "100000000",
    fee_units: "0",
    from: wallet.public_key,
    network_id: "teon-mainnet",
    nonce: 1,
    timestamp: 1,
    to: wallet.public_key,
  };
  const hashWithoutMemo = await calculateTransactionHash(hashInput);
  const hashWithMemo = await calculateTransactionHash({
    ...hashInput,
    memo: "exchange:user_123",
  });
  if (hashWithoutMemo === hashWithMemo) throw new Error("memo was not included in transaction hash");
  const exchangeVector = await calculateTransactionHash({
    amount_units: "100000000",
    fee_units: "0",
    from: "0".repeat(128),
    memo: "exchange:user_123",
    network_id: "teon-mainnet",
    nonce: 1,
    timestamp: 1760000000000,
    to: "1".repeat(128),
  });
  if (exchangeVector !== "136affdde70d0c3ed4a21233bcb13eff2188bf3a05d9f8609fa539c8f3fa8030") {
    throw new Error("Go/browser memo hash vector mismatch");
  }
  applyTheme("light", true);
  if (
    document.documentElement.dataset.theme !== "light" ||
    localStorage.getItem(THEME_STORAGE_KEY) !== "light"
  ) {
    throw new Error("theme preference was not persisted");
  }
  applyTheme("dark", false);

  const evmAddress = "0x" + "1".repeat(40);
  window.ethereum = {
    request: async ({ method }) => {
      if (method !== "eth_requestAccounts") throw new Error("unexpected EVM request");
      return [evmAddress];
    },
  };
  if ((await requestExternalWalletAddress("evm")) !== evmAddress) {
    throw new Error("EVM payout wallet connection failed");
  }
  const solanaAddress = "11111111111111111111111111111111";
  window.phantom = {
    solana: {
      connect: async () => ({ publicKey: { toString: () => solanaAddress } }),
    },
  };
  if ((await requestExternalWalletAddress("solana")) !== solanaAddress) {
    throw new Error("Solana payout wallet connection failed");
  }
  const tronAddress = "T" + "1".repeat(33);
  window.tronLink = { request: async () => ({ code: 200 }) };
  window.tronWeb = { defaultAddress: { base58: tronAddress } };
  if ((await requestExternalWalletAddress("tron")) !== tronAddress) {
    throw new Error("TRON payout wallet connection failed");
  }
  delete window.ethereum;
  delete window.phantom;
  delete window.tronLink;
  delete window.tronWeb;

  async function waitForConfirmation(id) {
    for (let attempt = 0; attempt < 20; attempt += 1) {
      await delay(500);
      const status = await apiGet(
        "/api/transaction/status?" + new URLSearchParams({ id }),
      );
      if (status.data.confirmed) return;
    }
    throw new Error("transaction was not confirmed in time: " + id);
  }

  if (process.env.TEON_SMOKE_URL) {
    state.apiUrl = cleanApiUrl(process.env.TEON_SMOKE_URL);
    state.network = (await apiGet("/api/status")).data;
    if (!state.network.initial_supply_available) {
      throw new Error("integration smoke test requires an empty TEON network");
    }

    const claimProof = await signedTransaction({
      from: wallet.public_key,
      to: wallet.public_key,
      amount_units: "1",
    });
    await apiPost("/api/genesis/claim", claimProof);

    const recipientPair = await crypto.subtle.generateKey(
      { name: "ECDSA", namedCurve: "P-256" },
      true,
      ["sign", "verify"],
    );
    const recipient = await walletFromKeyPair("Recipient", recipientPair);
    const transfer = await signedTransaction({
      from: wallet.public_key,
      to: recipient.public_key,
      amount_units: "100000000",
      memo: "smoke:recipient",
    });
    const transferResponse = await apiPost("/api/transaction/send", transfer);

    state.network = (await apiGet("/api/status")).data;
    const creationFeeUnits = state.network.token_creation_fee_units;
    const timestamp = Date.now();
    const tokenID = await calculateTokenID({
      amount_units: "100000000",
      creator: wallet.public_key,
      decimals: 8,
      name: "Smoke Token",
      network_id: state.network.network_id,
      symbol: "SMK",
      timestamp,
      transaction_type: "token_create",
    });
    const tokenCreate = await signedTransaction({
      type: "token_create",
      from: wallet.public_key,
      to: wallet.public_key,
      amount_units: "100000000",
      token_id: tokenID,
      token_name: "Smoke Token",
      token_symbol: "SMK",
      token_decimals: 8,
      token_creation_fee: state.network.token_creation_fee,
      token_creation_fee_units: creationFeeUnits,
      timestamp,
    });
    const tokenResponse = await apiPost("/api/token/create", tokenCreate);

    await waitForConfirmation(transferResponse.data.transaction_id);
    await waitForConfirmation(tokenResponse.data.transaction_id);
    const recipientBalance = await apiGet(
      "/api/wallet/balance?" + new URLSearchParams({ address: recipient.public_key }),
    );
    if (recipientBalance.data.balance_units !== "100000000") {
      throw new Error("automatic TEON confirmation failed");
    }

    const tokenTransfer = await signedTransaction({
      type: "token_transfer",
      from: wallet.public_key,
      to: recipient.public_key,
      amount_units: "1000",
      token_id: tokenID,
    });
    const tokenTransferResponse = await apiPost("/api/token/transfer", tokenTransfer);
    await waitForConfirmation(tokenTransferResponse.data.transaction_id);
    const tokenBalance = await apiGet(
      "/api/token/balance?" +
        new URLSearchParams({ token_id: tokenID, address: recipient.public_key }),
    );
    if (tokenBalance.data.balance_units !== "1000") {
      throw new Error("automatic token confirmation failed");
    }
  }

  process.stdout.write("TEON web crypto smoke test passed\\n");
})().catch((error) => {
  process.stderr.write(error.stack + "\\n");
  process.exitCode = 1;
});
`;

eval(`${i18nSource}\n${source}\n${smoke}`);
