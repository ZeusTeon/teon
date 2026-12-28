const DEFAULT_NODE_URL =
  window.location.protocol === "http:" || window.location.protocol === "https:"
    ? window.location.origin
    : "http://127.0.0.1:8080";
const LEGACY_WALLET_STORAGE_KEY = "teon.web.wallet";
const VAULT_STORAGE_KEY = "teon.web.wallet.v2";
const NODE_STORAGE_KEY = "teon.web.node";
const THEME_STORAGE_KEY = "teon.web.theme";
const TRADE_ORDER_STORAGE_KEY = "teon.web.trade.order";
const PBKDF2_ITERATIONS = 310000;
const P256_ORDER = BigInt("0xffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551");
const t = (key, parameters) => window.TEON_I18N.t(key, parameters);
const initialTheme = localStorage.getItem(THEME_STORAGE_KEY) === "light" ? "light" : "dark";
if (document.documentElement.dataset) {
  document.documentElement.dataset.theme = initialTheme;
}

const state = {
  apiUrl: localStorage.getItem(NODE_STORAGE_KEY) || DEFAULT_NODE_URL,
  wallet: null,
  vault: null,
  privateKey: null,
  privateKeyHex: "",
  network: null,
  tokens: [],
  receipts: [],
  latestReceipt: null,
  balanceUnits: "0",
  availableBalanceUnits: "0",
  theme: initialTheme,
  tradeSide: "buy",
  tradeConfig: null,
  tradeCreating: false,
  tradeOrder: null,
  tradeAccessToken: "",
};

const $ = (selector) => document.querySelector(selector);
const $$ = (selector) => Array.from(document.querySelectorAll(selector));
const encoder = new TextEncoder();
const decoder = new TextDecoder();

document.addEventListener("DOMContentLoaded", async () => {
  document.addEventListener("teon:languagechange", rerenderLocalizedState);
  bindTheme();
  window.TEON_I18N.init();
  bindTabs();
  bindActions();
  startNetworkCanvas();
  $("#nodeUrl").value = state.apiUrl;
  await restoreWallet();
  await Promise.allSettled([connectNode(), loadTradeConfig()]);
  await restoreTradeOrder();
  window.setInterval(() => {
    if (state.network && !document.hidden) {
      refreshAll(false);
    }
  }, 15000);
  window.setInterval(() => {
    if (state.tradeOrder && !document.hidden) {
      refreshTradeOrder(false);
    }
  }, 12000);
  window.setInterval(() => {
    if (!document.hidden) loadTradeConfig();
  }, 15000);
});

function rerenderLocalizedState() {
  updateNetworkView();
  updateWalletView();
  renderTokenList();
  renderTokenOptions();
  renderHistory(state.receipts);
  renderLatestReceipt();
  renderTrade();
}

function bindTheme() {
  applyTheme(state.theme, false);
  $$("[data-theme-option]").forEach((button) => {
    button.addEventListener("click", () => applyTheme(button.dataset.themeOption, true));
  });
}

function applyTheme(theme, persist) {
  state.theme = theme === "light" ? "light" : "dark";
  if (document.documentElement.dataset) {
    document.documentElement.dataset.theme = state.theme;
  }
  if (persist) localStorage.setItem(THEME_STORAGE_KEY, state.theme);
  $$("[data-theme-option]").forEach((button) => {
    const active = button.dataset.themeOption === state.theme;
    button.classList.toggle("is-active", active);
    button.setAttribute("aria-pressed", String(active));
  });
}

function bindTabs() {
  $$(".tab").forEach((tab) => {
    tab.addEventListener("click", () => activateTab(tab.dataset.tab));
  });
  const parameters = new URLSearchParams(window.location.search);
  const requested = parameters.has("trade_order") ? "trade" : parameters.get("tab");
  if (["wallet", "send", "tokens", "trade", "network"].includes(requested)) {
    activateTab(requested);
  }
}

function activateTab(name) {
  $$(".tab").forEach((item) => item.classList.toggle("is-active", item.dataset.tab === name));
  $$(".panel").forEach((item) => item.classList.toggle("is-active", item.id === name));
}

function bindActions() {
  bindForm("#nodeForm", async () => {
    state.apiUrl = cleanApiUrl($("#nodeUrl").value);
    localStorage.setItem(NODE_STORAGE_KEY, state.apiUrl);
    await connectNode();
  });
  bindForm("#createWalletForm", createWalletFromForm);
  bindForm("#unlockWalletForm", unlockWalletFromForm);
  bindForm("#importWalletForm", importWalletFromForm);
  bindForm("#sendTeonForm", sendTEON);
  bindForm("#createTokenForm", createToken);
  bindForm("#sendTokenForm", sendToken);
  bindForm("#tradeForm", createTradeOrder);

  bindButton("#reloadTokensBtn", () => loadTokens(true));
  bindButton("#reloadHistoryBtn", () => loadHistory(true));
  bindButton("#refreshBtn", () => refreshAll(true));
  bindButton("#exportWalletBtn", exportWallet);
  bindButton("#copyAddressBtn", copyAddress);
  bindButton("#lockWalletBtn", lockWallet);
  bindButton("#protectWalletBtn", protectLegacyWallet);
  bindButton("#refreshTradeOrderBtn", () => refreshTradeOrder(true));
  bindButton("#openTradeCheckoutBtn", openTradeCheckout);
  bindButton("#sendTradeTeonBtn", sendTradeTEON);
  bindButton("#connectPayoutWalletBtn", connectTradePayoutWallet);
  $("#tokenSelect").addEventListener("change", refreshSelectedTokenBalance);
  $("#tradeAmount").addEventListener("input", renderTradeQuote);
  $("#tradeRail").addEventListener("change", () => {
    $("#tradePayoutAddress").value = "";
    $("#tradePayoutMemo").value = "";
    renderTrade();
  });
  $$("[data-trade-side]").forEach((button) => {
    button.addEventListener("click", () => setTradeSide(button.dataset.tradeSide));
  });
}

function bindForm(selector, action) {
  $(selector).addEventListener("submit", async (event) => {
    event.preventDefault();
    const button = event.currentTarget.querySelector('button[type="submit"]');
    await runAction(button, action);
  });
}

function bindButton(selector, action) {
  $(selector).addEventListener("click", async (event) => {
    await runAction(event.currentTarget, action);
  });
}

function setTradeSide(side) {
  state.tradeSide = side === "sell" ? "sell" : "buy";
  renderTrade();
}

async function loadTradeConfig() {
  try {
    const response = await tradeAPI("/trade/v1/config", { method: "GET" });
    state.tradeConfig = response.data;
  } catch {
    state.tradeConfig = {
      enabled: false,
      rails: [],
      teon_usd_price: "",
      minimum_teon: "",
      maximum_teon: "",
    };
  }
  renderTrade();
}

function renderTrade() {
  const config = state.tradeConfig;
  const enabled = Boolean(config?.enabled);
  const sell = state.tradeSide === "sell";
  const inventory = config?.sale_inventory;
  const availableUnits = inventory?.configured
    ? BigInt(decimalToUnits(inventory.available_teon, 8))
    : 0n;
  const minimumUnits = config?.minimum_teon
    ? BigInt(decimalToUnits(config.minimum_teon, 8))
    : 0n;
  const canBuy = enabled && inventory?.configured && availableUnits >= minimumUnits;
  $("#tradeAvailability").textContent = t(enabled ? "trade.available" : "trade.unavailableShort");
  $("#tradeAvailability").classList.toggle("is-online", enabled);
  $("#tradeAvailability").classList.toggle("is-offline", Boolean(config) && !enabled);
  $("#tradeUnavailable").classList.toggle("is-hidden", enabled || !config);
  $("#tradeReceiveLabel").classList.toggle("is-hidden", sell);
  $("#tradePayoutField").classList.toggle("is-hidden", !sell);
  $("#tradeMemoLabel").classList.toggle("is-hidden", !sell);
  $("#tradeNotice").textContent = t(sell ? "trade.sellNotice" : "trade.buyNotice");
  $("#createTradeOrderBtn").textContent = t(sell ? "trade.createSell" : "trade.createBuy");
  $$("[data-trade-side]").forEach((button) => {
    const active = button.dataset.tradeSide === state.tradeSide;
    button.classList.toggle("is-active", active);
    button.setAttribute("aria-pressed", String(active));
  });

  const railSelect = $("#tradeRail");
  const previousRail = railSelect.value;
  railSelect.innerHTML = "";
  for (const rail of config?.rails || []) {
    const option = document.createElement("option");
    option.value = rail.id;
    option.textContent = `${rail.asset} - ${rail.network}`;
    railSelect.appendChild(option);
  }
  if ((config?.rails || []).some((rail) => rail.id === previousRail)) {
    railSelect.value = previousRail;
  }

  const rail = selectedTradeRail();
  const connector = rail?.wallet_connector || "manual";
  const canConnect = ["evm", "solana", "tron"].includes(connector);
  $("#connectPayoutWalletBtn").classList.toggle("is-hidden", !sell || !canConnect);
  $("#tradeXrpTagHint").classList.toggle("is-hidden", !sell || rail?.id !== "xrp");
  $("#tradePayoutHint").textContent = rail
    ? t(canConnect ? "trade.walletConnectHint" : "trade.walletManualHint", {
        asset: rail.asset,
        network: rail.network,
      })
    : "";

  if (!sell && state.wallet && !$("#tradeTeonAddress").value.trim()) {
    $("#tradeTeonAddress").value = state.wallet.public_key;
  }
  $("#tradePrice").textContent = config?.teon_usd_price
    ? `1 TEON = $${config.teon_usd_price}`
    : "-";
  $("#tradeInventoryRow").classList.toggle("is-hidden", sell);
  $("#tradeInventory").textContent = inventory?.configured
    ? `${inventory.available_teon} TEON`
    : t("trade.notListed");
  $("#tradeForm")
    .querySelectorAll("input, select, button")
    .forEach((control) => {
      control.disabled = !enabled;
    });
  $("#createTradeOrderBtn").disabled = state.tradeCreating || !enabled || (!sell && !canBuy);
  renderTradeQuote();
  renderTradeOrder();
}

function selectedTradeRail() {
  const id = $("#tradeRail")?.value || "";
  return (state.tradeConfig?.rails || []).find((rail) => rail.id === id) || null;
}

async function connectTradePayoutWallet() {
  const rail = selectedTradeRail();
  if (!rail || rail.wallet_connector === "manual") {
    $("#tradePayoutAddress").focus();
    return;
  }
  $("#tradePayoutAddress").value = await requestExternalWalletAddress(
    rail.wallet_connector,
  );
  setToast(t("trade.walletConnected"), "ok");
}

async function requestExternalWalletAddress(connector) {
  let address = "";
  if (connector === "evm") {
    if (!window.ethereum?.request) throw new Error(t("trade.walletUnavailable"));
    const accounts = await window.ethereum.request({ method: "eth_requestAccounts" });
    address = accounts?.[0] || "";
  } else if (connector === "solana") {
    const provider = window.phantom?.solana || window.solana;
    if (!provider?.connect) throw new Error(t("trade.walletUnavailable"));
    const result = await provider.connect();
    address = result?.publicKey?.toString?.() || provider.publicKey?.toString?.() || "";
  } else if (connector === "tron") {
    if (!window.tronLink?.request) throw new Error(t("trade.walletUnavailable"));
    await window.tronLink.request({ method: "tron_requestAccounts" });
    address =
      window.tronWeb?.defaultAddress?.base58 ||
      window.tronLink?.tronWeb?.defaultAddress?.base58 ||
      "";
  } else {
    throw new Error(t("trade.walletUnavailable"));
  }
  address = String(address).trim();
  if (!address || address.length > 256) throw new Error(t("trade.walletUnavailable"));
  return address;
}

function renderTradeQuote() {
  const config = state.tradeConfig;
  try {
    const quoteMicros = calculateTradeQuoteMicros(
      $("#tradeAmount").value,
      config?.teon_usd_price,
    );
    $("#tradeQuote").textContent = `$${unitsToDecimal(quoteMicros, 6, 6)}`;
  } catch {
    $("#tradeQuote").textContent = "-";
  }
}

function calculateTradeQuoteMicros(amount, price) {
  const amountUnits = BigInt(decimalToUnits(amount, 8));
  const priceMicros = BigInt(decimalToUnits(price, 6));
  const scale = 100000000n;
  return (amountUnits * priceMicros + scale - 1n) / scale;
}

async function createTradeOrder() {
  const config = state.tradeConfig;
  if (!config?.enabled) throw new Error(t("trade.unavailable"));
  if (state.tradeSide === "buy" && !config.sale_inventory?.configured) {
    throw new Error(t("trade.notListed"));
  }
  const amountUnits = decimalToUnits($("#tradeAmount").value, 8);
  const minimumUnits = decimalToUnits(config.minimum_teon, 8);
  const maximumUnits = decimalToUnits(config.maximum_teon, 8);
  if (BigInt(amountUnits) < BigInt(minimumUnits) || BigInt(amountUnits) > BigInt(maximumUnits)) {
    throw new Error(
      t("trade.amountRange", {
        minimum: config.minimum_teon,
        maximum: config.maximum_teon,
      }),
    );
  }
  if (state.tradeSide === "buy" &&
      BigInt(amountUnits) > BigInt(decimalToUnits(config.sale_inventory.available_teon, 8))) {
    throw new Error(t("trade.insufficientStock"));
  }

  const sell = state.tradeSide === "sell";
  if (sell) ensureUnlockedWallet();
  const teonAddress = sell
    ? state.wallet.public_key
    : $("#tradeTeonAddress").value.trim().toLowerCase();
  if (!isAddressFormat(teonAddress)) throw new Error(t("error.invalidAddressLength"));
  const body = {
    side: state.tradeSide,
    teon_amount: unitsToDecimal(amountUnits, 8, 8),
    rail: $("#tradeRail").value,
    teon_address: teonAddress,
  };
  if (sell) {
    body.payout_address = $("#tradePayoutAddress").value.trim();
    body.payout_memo = $("#tradePayoutMemo").value.trim();
    if (!body.payout_address) throw new Error(t("trade.payoutRequired"));
  }

  state.tradeCreating = true;
  let response;
  try {
    response = await tradeAPI("/trade/v1/orders", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } finally {
    state.tradeCreating = false;
  }
  await loadTradeConfig();
  state.tradeOrder = response.data.order;
  state.tradeAccessToken = response.data.access_token;
  persistTradeOrder();
  renderTradeOrder();
  setToast(t("trade.orderCreated"), "ok");
  if (!sell) {
    window.location.assign(validTradeCheckoutURL());
  }
}

async function restoreTradeOrder() {
  const saved = localStorage.getItem(TRADE_ORDER_STORAGE_KEY);
  if (!saved) {
    renderTradeOrder();
    return;
  }
  try {
    const parsed = JSON.parse(saved);
    if (
      typeof parsed.id !== "string" ||
      !/^[a-f0-9]{32}$/.test(parsed.id) ||
      typeof parsed.token !== "string" ||
      !/^[a-f0-9]{64}$/.test(parsed.token)
    ) {
      throw new Error("invalid saved order");
    }
    state.tradeOrder = { id: parsed.id };
    state.tradeAccessToken = parsed.token;
    await refreshTradeOrder(false);
  } catch {
    localStorage.removeItem(TRADE_ORDER_STORAGE_KEY);
    state.tradeOrder = null;
    state.tradeAccessToken = "";
    renderTradeOrder();
  }
}

function persistTradeOrder() {
  if (!state.tradeOrder?.id || !state.tradeAccessToken) return;
  localStorage.setItem(
    TRADE_ORDER_STORAGE_KEY,
    JSON.stringify({ id: state.tradeOrder.id, token: state.tradeAccessToken }),
  );
}

async function refreshTradeOrder(showToast) {
  if (!state.tradeOrder?.id || !state.tradeAccessToken) {
    if (showToast) throw new Error(t("trade.noOrder"));
    return;
  }
  const response = await tradeAPI(`/trade/v1/orders/${state.tradeOrder.id}`, {
    method: "GET",
    headers: { "X-TEON-Trade-Token": state.tradeAccessToken },
  });
  state.tradeOrder = response.data;
  persistTradeOrder();
  renderTradeOrder();
  if (showToast) setToast(t("trade.orderRefreshed"), "ok");
}

function renderTradeOrder() {
  const order = state.tradeOrder;
  const details = $("#tradeOrderDetails");
  const checkoutButton = $("#openTradeCheckoutBtn");
  const sendButton = $("#sendTradeTeonBtn");
  checkoutButton.classList.add("is-hidden");
  sendButton.classList.add("is-hidden");
  if (!order?.status) {
    details.className = "empty-state";
    details.textContent = t("trade.noOrder");
    return;
  }

  const statusKey = `trade.status.${order.status}`;
  const rows = [
    [t("trade.status"), t(statusKey)],
    [t("trade.side"), t(order.side === "sell" ? "trade.sell" : "trade.buy")],
    [t("trade.amount"), `${order.teon_amount} TEON`],
    [t("trade.quote"), `$${order.quote_usd}`],
    [t("trade.assetNetwork"), `${order.rail?.asset || "-"} - ${order.rail?.network || "-"}`],
    [t("trade.expires"), formatTradeDate(order.expires_at)],
  ];
  if (order.side === "sell" && order.estimated_payout_amount) {
    rows.push([
      t("trade.estimatedPayout"),
      `${order.estimated_payout_amount} ${order.rail?.asset || ""}`.trim(),
    ]);
  }
  if (order.teon_transaction_id) {
    rows.push([t("trade.teonTransaction"), order.teon_transaction_id]);
  }
  if (order.payout_transaction_id) {
    rows.push([t("trade.payoutTransaction"), order.payout_transaction_id]);
  }
  const warning =
    order.status === "payment_received" || order.status === "awaiting_payout"
      ? `<p class="trade-warning">${escapeHTML(t("trade.operatorPending"))}</p>`
      : "";
  details.className = "";
  details.innerHTML = `
    <dl class="trade-detail-list">
      ${rows
        .map(
          ([label, value], index) =>
            `<div><dt>${escapeHTML(label)}</dt><dd class="${index === 0 ? "trade-status" : ""}">${escapeHTML(value)}</dd></div>`,
        )
        .join("")}
    </dl>
    ${warning}
  `;

  if (
    order.side === "buy" &&
    order.checkout_url &&
    ["awaiting_payment", "payment_confirming"].includes(order.status)
  ) {
    checkoutButton.classList.remove("is-hidden");
  }
  if (order.side === "sell" && order.status === "awaiting_teon") {
    sendButton.classList.remove("is-hidden");
  }
}

function formatTradeDate(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "-";
  return new Intl.DateTimeFormat(window.TEON_I18N.language || "en", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
}

function openTradeCheckout() {
  window.open(validTradeCheckoutURL(), "_blank", "noopener,noreferrer");
}

function validTradeCheckoutURL() {
  let url;
  try {
    url = new URL(state.tradeOrder?.checkout_url || "");
  } catch {
    throw new Error(t("trade.invalidCheckout"));
  }
  if (url.protocol !== "https:") throw new Error(t("trade.invalidCheckout"));
  return url.toString();
}

async function sendTradeTEON() {
  ensureUnlockedWallet();
  const order = state.tradeOrder;
  if (!order || order.side !== "sell" || order.status !== "awaiting_teon") {
    throw new Error(t("trade.orderNotReady"));
  }
  if (state.wallet.public_key !== order.teon_address) {
    throw new Error(t("trade.wrongWallet"));
  }
  if (BigInt(order.teon_amount_units) > BigInt(state.availableBalanceUnits)) {
    throw new Error(t("error.insufficientTeon"));
  }
  const confirmed = await confirmAction(t("trade.sendTeon"), [
    [t("transaction.recipient"), order.settlement_address],
    [t("common.amount"), `${order.teon_amount} TEON`],
    [t("common.fee"), "0 TEON"],
  ]);
  if (!confirmed) return;

  const transaction = await signedTransaction({
    from: state.wallet.public_key,
    to: order.settlement_address,
    amount_units: order.teon_amount_units,
  });
  const sent = await apiPost("/api/transaction/send", transaction);
  const response = await tradeAPI(`/trade/v1/orders/${order.id}/teon-transaction`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-TEON-Trade-Token": state.tradeAccessToken,
    },
    body: JSON.stringify({ transaction_id: sent.data.transaction_id }),
  });
  state.tradeOrder = response.data;
  persistTradeOrder();
  renderTradeOrder();
  await refreshBalance();
  monitorTransaction(sent.data.transaction_id);
  setToast(t("trade.teonSubmitted"), "ok");
}

async function tradeAPI(path, options) {
  const baseURL =
    window.location.protocol === "http:" || window.location.protocol === "https:"
      ? window.location.origin
      : state.apiUrl;
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), 15000);
  try {
    const response = await fetch(`${baseURL}${path}`, {
      ...options,
      cache: "no-store",
      credentials: "omit",
      signal: controller.signal,
    });
    const contentType = response.headers.get("content-type") || "";
    const payload = contentType.includes("application/json")
      ? await response.json()
      : { success: false, message: "" };
    if (!response.ok || payload.success === false) {
      throw new Error(payload.message || t("trade.gatewayHttp", { status: response.status }));
    }
    return payload;
  } catch (error) {
    if (error.name === "AbortError") throw new Error(t("trade.gatewayTimeout"));
    throw error;
  } finally {
    window.clearTimeout(timeout);
  }
}

async function runAction(button, action) {
  if (button?.disabled) return;
  if (button) button.disabled = true;
  try {
    await action();
  } catch (error) {
    setToast(error.message || t("error.operationFailed"), "error");
  } finally {
    if (button) button.disabled = false;
  }
}

async function connectNode() {
  try {
    setToast(t("node.connecting"));
    await connectStatus();
    await Promise.allSettled([refreshBalance(), loadTokens(false), loadHistory(false)]);
    setToast(t("node.connected"), "ok");
  } catch (error) {
    state.network = null;
    updateNetworkView();
    setToast(error.message, "error");
  }
}

async function refreshAll(showToast) {
  try {
    await connectStatus();
    await Promise.allSettled([refreshBalance(), loadTokens(false), loadHistory(false)]);
    if (showToast) setToast(t("status.dataRefreshed"), "ok");
  } catch (error) {
    state.network = null;
    updateNetworkView();
    throw error;
  }
}

async function connectStatus() {
  const response = await apiGet("/api/status");
  state.network = response.data;
  updateNetworkView();
}

function updateNetworkView() {
  const connected = Boolean(state.network);
  $("#connectionDot").classList.toggle("is-online", connected);
  $("#connectionText").textContent = t(connected ? "node.connected" : "node.disconnected");
  $("#networkId").textContent = state.network?.network_id || "offline";
  $("#chainHeight").textContent = String(state.network?.height ?? 0);
  const feeUnits = state.network?.token_creation_fee_units;
  const feeText = feeUnits ? `${unitsToDecimal(feeUnits, 8, 2)} TEON` : "-";
  $("#tokenFee").textContent = feeText;
  $("#createTokenFee").textContent = feeText;

  const details = $("#networkDetails");
  if (!state.network) {
    details.innerHTML = `<div class="surface empty-state">${escapeHTML(t("node.unavailable"))}</div>`;
    return;
  }
  const rows = [
    [t("common.network"), state.network.network_id],
    [t("network.consensus"), state.network.consensus_mode || "-"],
    [t("network.validators"), state.network.validator_count ?? "-"],
    [t("network.stateAccounts"), state.network.state_accounts ?? "-"],
    [t("network.tokensCreated"), state.network.tokens ?? "-"],
    [
      t("network.exchangeProduction"),
      t(state.network.exchange_ready ? "network.exchangeReady" : "network.exchangeNeedsAudit"),
    ],
    [t("network.height"), state.network.height],
    [t("network.pendingBlock"), state.network.pending_transactions],
    [t("network.transferFee"), "0 TEON"],
    [t("network.nextTokenCreation"), feeText],
    [t("network.hotChainLimit"), formatBytes(state.network.max_chain_bytes)],
    [t("network.memoryBlocks"), state.network.max_blocks_in_memory],
    [t("network.finalityConfirmations"), state.network.required_confirmations],
  ];
  details.innerHTML = rows
    .map(
      ([label, value]) =>
        `<div><span>${escapeHTML(label)}</span><strong>${escapeHTML(value ?? "-")}</strong></div>`,
    )
    .join("");
}

async function createWalletFromForm() {
  ensureWebCrypto();
  const password = $("#walletPassword").value;
  if (password !== $("#walletPasswordConfirm").value) {
    throw new Error(t("error.passwordsMismatch"));
  }
  validateStoragePassword(password);

  const keyPair = await crypto.subtle.generateKey(
    { name: "ECDSA", namedCurve: "P-256" },
    true,
    ["sign", "verify"],
  );
  const rawWallet = await walletFromKeyPair(
    $("#walletInputName").value.trim() || t("wallet.mainName"),
    keyPair,
  );
  await activateWallet(rawWallet);
  await saveEncryptedWallet(rawWallet, password);
  $("#walletPassword").value = "";
  $("#walletPasswordConfirm").value = "";
  updateWalletView();
  await refreshBalance();
  setToast(t("status.walletCreated"), "ok");
}

async function restoreWallet() {
  const rawVault = localStorage.getItem(VAULT_STORAGE_KEY);
  if (rawVault) {
    try {
      const vault = JSON.parse(rawVault);
      validateVault(vault);
      state.vault = vault;
      state.wallet = { public_key: vault.public_key, name: vault.name };
      updateWalletView();
      return;
    } catch (error) {
      localStorage.removeItem(VAULT_STORAGE_KEY);
      setToast(t("error.walletStorageDamaged", { message: error.message }), "error");
    }
  }

  const legacyRaw = localStorage.getItem(LEGACY_WALLET_STORAGE_KEY);
  if (!legacyRaw) {
    updateWalletView();
    return;
  }
  try {
    await activateWallet(JSON.parse(legacyRaw));
    $("#securityNotice").classList.remove("is-hidden");
    setToast(t("error.protectLegacyWallet"), "error");
  } catch (error) {
    localStorage.removeItem(LEGACY_WALLET_STORAGE_KEY);
    setToast(t("error.legacyWalletNotLoaded", { message: error.message }), "error");
  }
}

async function unlockWalletFromForm() {
  if (!state.vault) throw new Error(t("error.noEncryptedWallet"));
  const rawWallet = await decryptVault(state.vault, $("#unlockPassword").value);
  await activateWallet(rawWallet);
  $("#unlockPassword").value = "";
  updateWalletView();
  setToast(t("status.walletUnlocked"), "ok");
}

async function importWalletFromForm() {
  const file = $("#walletFile").files[0];
  const text = file ? await file.text() : $("#walletJson").value.trim();
  if (!text) throw new Error(t("error.selectWalletFile"));
  const password = $("#importPassword").value;
  validateStoragePassword(password);

  const parsed = JSON.parse(text);
  let rawWallet = parsed;
  if (parsed?.version === 2 && parsed?.ciphertext) {
    validateVault(parsed);
    rawWallet = await decryptVault(parsed, password);
  }
  await activateWallet(rawWallet);
  await saveEncryptedWallet(rawWallet, password);
  $("#importPassword").value = "";
  $("#walletJson").value = "";
  $("#walletFile").value = "";
  updateWalletView();
  await refreshBalance();
  setToast(t("status.walletImported"), "ok");
}

async function activateWallet(wallet) {
  validateWallet(wallet);
  const privateKey = await importPrivateKey(wallet);
  await verifyWalletPair(wallet, privateKey);
  state.privateKey = privateKey;
  state.privateKeyHex = wallet.private_key.padStart(64, "0").toLowerCase();
  state.wallet = {
    public_key: wallet.public_key.toLowerCase(),
    name: String(wallet.name || t("wallet.importedName")).slice(0, 48),
  };
  updateWalletView();
}

async function protectLegacyWallet() {
  ensureUnlockedWallet();
  const password = $("#migrationPassword").value;
  validateStoragePassword(password);
  const rawWallet = exportableWallet();
  await saveEncryptedWallet(rawWallet, password);
  localStorage.removeItem(LEGACY_WALLET_STORAGE_KEY);
  $("#migrationPassword").value = "";
  $("#securityNotice").classList.add("is-hidden");
  setToast(t("status.keyProtected"), "ok");
}

async function saveEncryptedWallet(rawWallet, password) {
  const vault = await encryptWallet(rawWallet, password);
  localStorage.setItem(VAULT_STORAGE_KEY, JSON.stringify(vault));
  state.vault = vault;
}

async function encryptWallet(rawWallet, password) {
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const key = await deriveVaultKey(password, salt, ["encrypt"]);
  const plaintext = encoder.encode(
    JSON.stringify({
      public_key: rawWallet.public_key.toLowerCase(),
      private_key: rawWallet.private_key.padStart(64, "0").toLowerCase(),
      name: rawWallet.name || t("common.wallet"),
    }),
  );
  const ciphertext = await crypto.subtle.encrypt({ name: "AES-GCM", iv }, key, plaintext);
  return {
    version: 2,
    name: rawWallet.name || t("common.wallet"),
    public_key: rawWallet.public_key.toLowerCase(),
    kdf: "PBKDF2-SHA256",
    iterations: PBKDF2_ITERATIONS,
    salt: bytesToBase64url(salt),
    cipher: "AES-256-GCM",
    iv: bytesToBase64url(iv),
    ciphertext: bytesToBase64url(new Uint8Array(ciphertext)),
  };
}

async function decryptVault(vault, password) {
  validateVault(vault);
  if (!password) throw new Error(t("error.enterPassword"));
  try {
    const salt = base64urlToBytes(vault.salt);
    const iv = base64urlToBytes(vault.iv);
    const key = await deriveVaultKey(password, salt, ["decrypt"], vault.iterations);
    const plaintext = await crypto.subtle.decrypt(
      { name: "AES-GCM", iv },
      key,
      base64urlToBytes(vault.ciphertext),
    );
    const wallet = JSON.parse(decoder.decode(plaintext));
    if (wallet.public_key.toLowerCase() !== vault.public_key.toLowerCase()) {
      throw new Error(t("error.backupAddressMismatch"));
    }
    return wallet;
  } catch {
    throw new Error(t("error.invalidPasswordOrBackup"));
  }
}

async function deriveVaultKey(password, salt, usages, iterations = PBKDF2_ITERATIONS) {
  const material = await crypto.subtle.importKey(
    "raw",
    encoder.encode(password),
    "PBKDF2",
    false,
    ["deriveKey"],
  );
  return crypto.subtle.deriveKey(
    { name: "PBKDF2", hash: "SHA-256", salt, iterations },
    material,
    { name: "AES-GCM", length: 256 },
    false,
    usages,
  );
}

function validateVault(vault) {
  if (
    !vault ||
    vault.version !== 2 ||
    vault.kdf !== "PBKDF2-SHA256" ||
    vault.cipher !== "AES-256-GCM" ||
    !Number.isInteger(vault.iterations) ||
    vault.iterations < 200000 ||
    vault.iterations > 1000000 ||
    !isAddressFormat(vault.public_key) ||
    typeof vault.salt !== "string" ||
    typeof vault.iv !== "string" ||
    typeof vault.ciphertext !== "string"
  ) {
    throw new Error(t("error.unsupportedVault"));
  }
}

function validateStoragePassword(password) {
  if (String(password || "").length < 10) {
    throw new Error(t("error.passwordTooShort"));
  }
}

function lockWallet() {
  if (!state.wallet) throw new Error(t("error.walletNotSelected"));
  state.privateKey = null;
  state.privateKeyHex = "";
  updateWalletView();
  setToast(t("status.walletLocked"), "ok");
}

function updateWalletView() {
  const wallet = state.wallet;
  const unlocked = Boolean(state.privateKey);
  $("#walletName").textContent = wallet?.name || t("wallet.notSelected");
  $("#walletAddress").textContent = wallet?.public_key || "-";
  $("#lockWalletBtn").disabled = !unlocked;
  $("#copyAddressBtn").disabled = !wallet;
  $("#exportWalletBtn").disabled = !state.vault;
  $("#unlockWalletForm").classList.toggle("is-hidden", !wallet || unlocked || !state.vault);
  $("#lockedWalletName").textContent = wallet ? `${wallet.name}: ${shortAddress(wallet.public_key)}` : "";
  const tradeAddress = $("#tradeTeonAddress");
  if (wallet && tradeAddress && !tradeAddress.value.trim()) {
    tradeAddress.value = wallet.public_key;
  }
}

async function refreshBalance() {
  if (!state.wallet || !state.network) {
    state.balanceUnits = "0";
    state.availableBalanceUnits = "0";
    renderBalance();
    return;
  }
  const params = new URLSearchParams({ address: state.wallet.public_key });
  const response = await apiGet(`/api/wallet/balance?${params.toString()}`);
  state.balanceUnits = response.data.balance_units || "0";
  state.availableBalanceUnits =
    response.data.available_balance_units || response.data.balance_units || "0";
  renderBalance();
}

function renderBalance() {
  $("#balanceTeon").textContent = unitsToDecimal(state.balanceUnits, 8, 8);
  $("#availableTeon").textContent = `${unitsToDecimal(state.availableBalanceUnits, 8, 8)} TEON`;
  $("#balanceUnits").textContent = state.balanceUnits;
}

async function sendTEON() {
  ensureUnlockedWallet();
  const to = $("#sendTo").value.trim().toLowerCase();
  await validateRecipient(to);
  const amountUnits = decimalToUnits($("#sendAmount").value, 8);
  const memo = validateMemo($("#sendMemo").value);
  if (BigInt(amountUnits) > BigInt(state.availableBalanceUnits)) {
    throw new Error(t("error.insufficientTeon"));
  }
  const reviewRows = [
    [t("transaction.recipient"), to],
    [t("common.amount"), `${unitsToDecimal(amountUnits, 8, 8)} TEON`],
    [t("common.fee"), "0 TEON"],
  ];
  if (memo) reviewRows.splice(2, 0, [t("trade.memo"), memo]);
  const confirmed = await confirmAction(t("send.title"), reviewRows);
  if (!confirmed) return;

  const tx = await signedTransaction({
    from: state.wallet.public_key,
    to,
    amount_units: amountUnits,
    memo,
  });
  const response = await apiPost("/api/transaction/send", tx);
  showReceipt("send.queued", {}, response.data.transaction_id);
  $("#sendAmount").value = "";
  $("#sendMemo").value = "";
  await refreshBalance();
  monitorTransaction(response.data.transaction_id);
  setToast(t("status.transactionAccepted"), "ok");
}

async function createToken() {
  ensureUnlockedWallet();
  const name = $("#tokenName").value.trim();
  const symbol = $("#tokenSymbol").value.trim().toUpperCase();
  const decimals = Number.parseInt($("#tokenDecimals").value, 10);
  if (!/^[A-Za-z0-9 ._-]{3,64}$/.test(name)) {
    throw new Error(t("error.invalidTokenName"));
  }
  if (!/^[A-Z0-9]{2,12}$/.test(symbol)) {
    throw new Error(t("error.invalidTokenSymbol"));
  }
  if (!Number.isInteger(decimals) || decimals < 0 || decimals > 18) {
    throw new Error(t("error.invalidTokenDecimals"));
  }
  await connectStatus();
  const creationFeeUnits = state.network?.token_creation_fee_units;
  if (!creationFeeUnits) throw new Error(t("error.missingCreationFee"));
  if (BigInt(creationFeeUnits) > BigInt(state.availableBalanceUnits)) {
    throw new Error(t("error.insufficientCreationFunds"));
  }
  const supplyUnits = decimalToUnits($("#tokenSupply").value, decimals);
  const confirmed = await confirmAction(t("token.create"), [
    [t("common.name"), `${name} (${symbol})`],
    [t("token.totalSupply"), unitsToDecimal(supplyUnits, decimals, 18)],
    [t("token.reminting"), t("common.impossible")],
    [t("common.cost"), `${unitsToDecimal(creationFeeUnits, 8, 2)} TEON`],
  ]);
  if (!confirmed) return;

  await connectStatus();
  if (state.network.token_creation_fee_units !== creationFeeUnits) {
    throw new Error(t("error.creationFeeChanged"));
  }
  const timestamp = Date.now();
  const tokenID = await calculateTokenID({
    amount_units: supplyUnits,
    creator: state.wallet.public_key,
    decimals,
    name,
    network_id: networkID(),
    symbol,
    timestamp,
    transaction_type: "token_create",
  });
  const tx = await signedTransaction({
    type: "token_create",
    from: state.wallet.public_key,
    to: state.wallet.public_key,
    amount_units: supplyUnits,
    token_id: tokenID,
    token_name: name,
    token_symbol: symbol,
    token_decimals: decimals,
    token_creation_fee: state.network.token_creation_fee || 0,
    token_creation_fee_units: creationFeeUnits,
    timestamp,
  });
  const response = await apiPost("/api/token/create", tx);
  showReceipt("token.creationQueued", { symbol }, response.data.transaction_id);
  await refreshAll(false);
  monitorTransaction(response.data.transaction_id);
  setToast(t("status.tokenCreationAccepted"), "ok");
}

async function sendToken() {
  ensureUnlockedWallet();
  const tokenID = $("#tokenSelect").value;
  const token = state.tokens.find((item) => item.id === tokenID);
  if (!token) throw new Error(t("error.selectToken"));
  const to = $("#sendTokenTo").value.trim().toLowerCase();
  await validateRecipient(to);
  const amountUnits = decimalToUnits($("#sendTokenAmount").value, token.decimals);
  const memo = validateMemo($("#sendTokenMemo").value);
  const balance = await getTokenBalance(tokenID);
  if (BigInt(amountUnits) > BigInt(balance)) {
    throw new Error(t("error.insufficientToken", { symbol: token.symbol }));
  }
  const reviewRows = [
    [t("transaction.recipient"), to],
    [t("common.quantity"), `${unitsToDecimal(amountUnits, token.decimals, 18)} ${token.symbol}`],
    [t("common.fee"), "0 TEON"],
  ];
  if (memo) reviewRows.splice(2, 0, [t("trade.memo"), memo]);
  const confirmed = await confirmAction(t("token.transferNamed", { symbol: token.symbol }), reviewRows);
  if (!confirmed) return;

  const tx = await signedTransaction({
    type: "token_transfer",
    from: state.wallet.public_key,
    to,
    amount_units: amountUnits,
    token_id: tokenID,
    memo,
  });
  const response = await apiPost("/api/token/transfer", tx);
  showReceipt("token.transferQueued", { symbol: token.symbol }, response.data.transaction_id);
  $("#sendTokenAmount").value = "";
  $("#sendTokenMemo").value = "";
  await refreshSelectedTokenBalance();
  monitorTransaction(response.data.transaction_id);
  setToast(t("status.tokenTransferAccepted"), "ok");
}

async function loadTokens(showToast) {
  if (!state.network) return;
  const response = await apiGet("/api/token/list");
  state.tokens = response.data?.tokens || [];
  renderTokenList();
  renderTokenOptions();
  await refreshSelectedTokenBalance();
  if (showToast) setToast(t("status.tokenListRefreshed"), "ok");
}

function renderTokenList() {
  const list = $("#tokenList");
  if (state.tokens.length === 0) {
    list.innerHTML = `<div class="surface empty-state">${escapeHTML(t("token.none"))}</div>`;
    return;
  }
  list.innerHTML = state.tokens
    .map(
      (token) => `
        <article class="token-card">
          <header>
            <h2>${escapeHTML(token.name)}</h2>
            <strong>${escapeHTML(token.symbol)}</strong>
          </header>
          <span>${escapeHTML(t("token.supply"))}: ${escapeHTML(unitsToDecimal(token.total_supply_units, token.decimals, 18))}</span>
          <span>${escapeHTML(t("token.decimalsShort"))}: ${escapeHTML(token.decimals)}</span>
          <span>${escapeHTML(t("token.creator"))}: ${escapeHTML(shortAddress(token.creator))}</span>
          <code>${escapeHTML(token.id)}</code>
        </article>
      `,
    )
    .join("");
}

function renderTokenOptions() {
  const select = $("#tokenSelect");
  const previous = select.value;
  select.innerHTML = "";
  if (state.tokens.length === 0) {
    const option = document.createElement("option");
    option.value = "";
    option.textContent = t("token.noneOption");
    select.appendChild(option);
    return;
  }
  for (const token of state.tokens) {
    const option = document.createElement("option");
    option.value = token.id;
    option.textContent = `${token.symbol} - ${token.name}`;
    select.appendChild(option);
  }
  if (previous && state.tokens.some((token) => token.id === previous)) {
    select.value = previous;
  }
}

async function getTokenBalance(tokenID) {
  if (!state.wallet) return "0";
  const params = new URLSearchParams({ token_id: tokenID, address: state.wallet.public_key });
  const response = await apiGet(`/api/token/balance?${params.toString()}`);
  return response.data.balance_units || "0";
}

async function refreshSelectedTokenBalance() {
  if (!state.wallet || state.tokens.length === 0) {
    $("#selectedTokenBalance").textContent = "0";
    return;
  }
  const token = state.tokens.find((item) => item.id === $("#tokenSelect").value);
  if (!token) return;
  try {
    const balance = await getTokenBalance(token.id);
    $("#selectedTokenBalance").textContent =
      `${unitsToDecimal(balance, token.decimals, 18)} ${token.symbol}`;
  } catch {
    $("#selectedTokenBalance").textContent = "0";
  }
}

async function loadHistory(showToast) {
  if (!state.wallet || !state.network) {
    state.receipts = [];
    renderHistory([]);
    return;
  }
  const params = new URLSearchParams({ address: state.wallet.public_key, limit: "20" });
  const response = await apiGet(`/api/transaction/receipts?${params.toString()}`);
  state.receipts = response.data?.receipts || [];
  renderHistory(state.receipts);
  if (showToast) setToast(t("status.historyRefreshed"), "ok");
}

function renderHistory(receipts) {
  const list = $("#historyList");
  if (!receipts.length) {
    list.innerHTML = `<p class="empty-state">${escapeHTML(t("history.empty"))}</p>`;
    return;
  }
  list.innerHTML = [...receipts]
    .reverse()
    .map((receipt) => {
      const tx = receipt.transaction || {};
      const outgoing = tx.from === state.wallet?.public_key;
      const token = state.tokens.find((item) => item.id === tx.token_id);
      const decimals = token?.decimals ?? 8;
      const symbol = token?.symbol || (tx.type === "token_create" ? tx.token_symbol : "TEON");
      const amount = unitsToDecimal(tx.amount_units || "0", decimals, 18);
      const label =
        tx.type === "token_create"
          ? t("history.issued", { symbol: tx.token_symbol })
          : outgoing
            ? t("history.sent", { symbol })
            : t("history.received", { symbol });
      return `
        <article class="history-item">
          <div>
            <strong>${escapeHTML(label)}</strong>
            <span>${escapeHTML(t("history.block", { block: receipt.block_index }))}</span>
          </div>
          <strong class="${outgoing ? "is-outgoing" : "is-incoming"}">${outgoing ? "-" : "+"}${escapeHTML(amount)} ${escapeHTML(symbol)}</strong>
          <code>${escapeHTML(tx.id || receipt.id)}</code>
        </article>
      `;
    })
    .join("");
}

async function signedTransaction(input) {
  const tx = {
    id: "",
    type: input.type || "",
    network_id: networkID(),
    from: input.from,
    to: input.to,
    amount: 0,
    amount_units: input.amount_units,
    fee: 0,
    fee_units: "0",
    nonce: await nextNonce(input.from),
    timestamp: input.timestamp || Date.now(),
    signature: "",
    memo: input.memo || "",
    token_id: input.token_id || "",
    token_name: input.token_name || "",
    token_symbol: input.token_symbol || "",
    token_decimals: input.token_decimals || 0,
    token_creation_fee: input.token_creation_fee || 0,
    token_creation_fee_units: input.token_creation_fee_units || "",
  };
  if (tx.type === "token_create") {
    tx.token_id = await calculateTokenID({
      amount_units: tx.amount_units,
      creator: tx.from,
      decimals: tx.token_decimals,
      name: tx.token_name.trim(),
      network_id: tx.network_id,
      symbol: tx.token_symbol.trim().toUpperCase(),
      timestamp: tx.timestamp,
      transaction_type: "token_create",
    });
  }
  tx.id = await calculateTransactionHash(tx);
  tx.signature = await signMessage(tx.id);
  return compactTransaction(tx);
}

async function nextNonce(address) {
  const params = new URLSearchParams({ address });
  const response = await apiGet(`/api/wallet/nonce?${params.toString()}`);
  const nonce = response.data.next_nonce;
  if (!Number.isSafeInteger(nonce) || nonce <= 0) {
    throw new Error(t("error.invalidNonce"));
  }
  return nonce;
}

function compactTransaction(tx) {
  const compact = { ...tx };
  if (!compact.type) delete compact.type;
  if (!compact.memo) delete compact.memo;
  if (!compact.token_id) delete compact.token_id;
  if (compact.type !== "token_create") {
    delete compact.token_name;
    delete compact.token_symbol;
    delete compact.token_decimals;
    delete compact.token_creation_fee;
    delete compact.token_creation_fee_units;
  }
  return compact;
}

async function calculateTransactionHash(tx) {
  const payload = {
    amount_units: tx.amount_units,
    fee_units: tx.fee_units,
    from: tx.from,
    network_id: tx.network_id,
    nonce: tx.nonce,
    timestamp: tx.timestamp,
    to: tx.to,
  };
  if (tx.memo) payload.memo = tx.memo;
  if (tx.type) {
    payload.type = tx.type;
    payload.token_id = tx.token_id;
    if (tx.type === "token_create") {
      payload.token_name = tx.token_name.trim();
      payload.token_symbol = tx.token_symbol.trim().toUpperCase();
      payload.token_decimals = tx.token_decimals;
      payload.token_creation_fee_units = tx.token_creation_fee_units;
    }
  }
  return sha256Hex(canonicalStringify(payload));
}

async function calculateTokenID(payload) {
  return sha256Hex(canonicalStringify(payload));
}

async function signMessage(message) {
  ensureUnlockedWallet();
  const signature = await crypto.subtle.sign(
    { name: "ECDSA", hash: "SHA-256" },
    state.privateKey,
    encoder.encode(message),
  );
  return bytesToHex(toLowSSignature(normalizeECDSASignature(new Uint8Array(signature))));
}

function toLowSSignature(signature) {
  const out = new Uint8Array(signature);
  const s = bytesToBigInt(out.slice(32));
  if (s > P256_ORDER / 2n) {
    out.set(bigIntToBytes(P256_ORDER - s, 32), 32);
  }
  return out;
}

function normalizeECDSASignature(signature) {
  if (signature.length === 64) return signature;
  return derSignatureToP1363(signature);
}

function derSignatureToP1363(der) {
  let offset = 0;
  if (der[offset++] !== 0x30) throw new Error(t("error.unsupportedSignature"));
  const sequence = readDERLength(der, offset);
  offset += sequence.bytes;
  if (sequence.length !== der.length - offset || der[offset++] !== 0x02) {
    throw new Error(t("error.invalidSignature"));
  }
  const rLength = readDERLength(der, offset);
  offset += rLength.bytes;
  const r = der.slice(offset, offset + rLength.length);
  offset += rLength.length;
  if (der[offset++] !== 0x02) throw new Error(t("error.invalidSignature"));
  const sLength = readDERLength(der, offset);
  offset += sLength.bytes;
  const s = der.slice(offset, offset + sLength.length);
  if (offset + sLength.length !== der.length) throw new Error(t("error.invalidSignature"));
  const out = new Uint8Array(64);
  out.set(trimAndPad(r, 32), 0);
  out.set(trimAndPad(s, 32), 32);
  return out;
}

function readDERLength(bytes, offset) {
  const first = bytes[offset];
  if (first === undefined) throw new Error(t("error.invalidDerLength"));
  if (first < 0x80) return { length: first, bytes: 1 };
  const count = first & 0x7f;
  if (count < 1 || count > 2 || offset + count >= bytes.length) {
    throw new Error(t("error.invalidDerLength"));
  }
  let length = 0;
  for (let i = 0; i < count; i += 1) {
    length = (length << 8) | bytes[offset + 1 + i];
  }
  return { length, bytes: 1 + count };
}

function trimAndPad(bytes, size) {
  let value = bytes;
  while (value.length > size && value[0] === 0) value = value.slice(1);
  if (value.length > size) throw new Error(t("error.signatureComponentTooLarge"));
  const out = new Uint8Array(size);
  out.set(value, size - value.length);
  return out;
}

async function walletFromKeyPair(name, keyPair) {
  const jwk = await crypto.subtle.exportKey("jwk", keyPair.privateKey);
  return {
    public_key: `${bytesToHex(base64urlToBytes(jwk.x))}${bytesToHex(base64urlToBytes(jwk.y))}`,
    private_key: bytesToHex(base64urlToBytes(jwk.d)),
    balance: 0,
    name,
  };
}

async function importPrivateKey(wallet) {
  const publicBytes = hexToBytes(wallet.public_key);
  const privateBytes = hexToBytes(wallet.private_key.padStart(64, "0"));
  return crypto.subtle.importKey(
    "jwk",
    {
      kty: "EC",
      crv: "P-256",
      x: bytesToBase64url(publicBytes.slice(0, 32)),
      y: bytesToBase64url(publicBytes.slice(32)),
      d: bytesToBase64url(privateBytes),
      ext: true,
      key_ops: ["sign"],
    },
    { name: "ECDSA", namedCurve: "P-256" },
    true,
    ["sign"],
  );
}

async function verifyWalletPair(wallet, privateKey) {
  const publicKey = await crypto.subtle.importKey(
    "raw",
    Uint8Array.from([4, ...hexToBytes(wallet.public_key)]),
    { name: "ECDSA", namedCurve: "P-256" },
    false,
    ["verify"],
  );
  const challenge = crypto.getRandomValues(new Uint8Array(32));
  const signature = await crypto.subtle.sign(
    { name: "ECDSA", hash: "SHA-256" },
    privateKey,
    challenge,
  );
  const valid = await crypto.subtle.verify(
    { name: "ECDSA", hash: "SHA-256" },
    publicKey,
    signature,
    challenge,
  );
  if (!valid) throw new Error(t("error.keyPairMismatch"));
}

function validateWallet(wallet) {
  if (!wallet || typeof wallet !== "object") throw new Error(t("error.walletJsonObject"));
  if (!isAddressFormat(wallet.public_key)) {
    throw new Error(t("error.invalidPublicKey"));
  }
  if (!/^[0-9a-fA-F]{1,64}$/.test(wallet.private_key || "")) {
    throw new Error(t("error.invalidPrivateKey"));
  }
}

async function validateRecipient(address) {
  if (!isAddressFormat(address)) throw new Error(t("error.invalidAddressLength"));
  try {
    await crypto.subtle.importKey(
      "raw",
      Uint8Array.from([4, ...hexToBytes(address)]),
      { name: "ECDSA", namedCurve: "P-256" },
      false,
      ["verify"],
    );
  } catch {
    throw new Error(t("error.invalidP256Address"));
  }
}

function isAddressFormat(address) {
  return /^[0-9a-fA-F]{128}$/.test(address || "");
}

function networkID() {
  const id = state.network?.network_id;
  if (!id) throw new Error(t("error.connectFirst"));
  return id;
}

function ensureUnlockedWallet() {
  if (!state.wallet) throw new Error(t("error.createOrImportWallet"));
  if (!state.privateKey) throw new Error(t("error.unlockWallet"));
}

function ensureWebCrypto() {
  if (!window.crypto?.subtle) throw new Error(t("error.webCryptoUnsupported"));
}

function exportableWallet() {
  ensureUnlockedWallet();
  return {
    public_key: state.wallet.public_key,
    private_key: state.privateKeyHex,
    balance: 0,
    name: state.wallet.name,
  };
}

async function apiGet(path) {
  return api(path, { method: "GET" });
}

async function apiPost(path, body) {
  const headers = { "Content-Type": "application/json" };
  return api(path, {
    method: "POST",
    headers,
    body: body ? JSON.stringify(body) : "{}",
  });
}

async function api(path, options) {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), 12000);
  try {
    const response = await fetch(`${state.apiUrl}${path}`, {
      ...options,
      cache: "no-store",
      credentials: "omit",
      signal: controller.signal,
    });
    const contentType = response.headers.get("content-type") || "";
    const payload = contentType.includes("application/json")
      ? await response.json()
      : { success: false, message: "" };
    if (!response.ok || payload.success === false) {
      throw new Error(payload.message || t("error.nodeHttp", { status: response.status }));
    }
    return payload;
  } catch (error) {
    if (error.name === "AbortError") throw new Error(t("error.nodeTimeout"));
    throw error;
  } finally {
    window.clearTimeout(timeout);
  }
}

function decimalToUnits(input, decimals) {
  const value = String(input || "").trim().replace(",", ".");
  if (!/^\d+(\.\d+)?$/.test(value)) throw new Error(t("error.positiveNumber"));
  const [wholeRaw, fractionRaw = ""] = value.split(".");
  if (fractionRaw.length > decimals) {
    throw new Error(t("error.tooManyDecimals", { decimals }));
  }
  const whole = wholeRaw.replace(/^0+/, "") || "0";
  const fraction = fractionRaw.padEnd(decimals, "0");
  const raw = `${whole}${fraction}`.replace(/^0+/, "") || "0";
  if (raw.length > 78) throw new Error(t("error.amountProtocolLimit"));
  if (BigInt(raw) <= 0n) throw new Error(t("error.amountGreaterThanZero"));
  return raw;
}

function validateMemo(input) {
  const memo = String(input || "").trim();
  if (memo && !/^[A-Za-z0-9._:-]{1,64}$/.test(memo)) {
    throw new Error(t("error.invalidMemo"));
  }
  return memo;
}

function unitsToDecimal(units, decimals, maxFraction) {
  const value = BigInt(String(units || "0"));
  const base = 10n ** BigInt(decimals);
  const whole = value / base;
  const fraction = value % base;
  if (decimals === 0 || fraction === 0n) return whole.toString();
  let fractionText = fraction.toString().padStart(decimals, "0").replace(/0+$/, "");
  if (maxFraction && fractionText.length > maxFraction) {
    fractionText = fractionText.slice(0, maxFraction).replace(/0+$/, "");
  }
  return fractionText ? `${whole}.${fractionText}` : whole.toString();
}

function canonicalStringify(value) {
  if (Array.isArray(value)) {
    return `[${value.map((item) => canonicalStringify(item)).join(",")}]`;
  }
  if (value && typeof value === "object") {
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${canonicalStringify(value[key])}`)
      .join(",")}}`;
  }
  return JSON.stringify(value);
}

async function sha256Hex(text) {
  const digest = await crypto.subtle.digest("SHA-256", encoder.encode(text));
  return bytesToHex(new Uint8Array(digest));
}

function bytesToHex(bytes) {
  return Array.from(bytes)
    .map((byte) => byte.toString(16).padStart(2, "0"))
    .join("");
}

function hexToBytes(hex) {
  const normalized = hex.length % 2 === 0 ? hex : `0${hex}`;
  const bytes = new Uint8Array(normalized.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(normalized.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

function bytesToBigInt(bytes) {
  return BigInt(`0x${bytesToHex(bytes) || "0"}`);
}

function bigIntToBytes(value, size) {
  return hexToBytes(value.toString(16).padStart(size * 2, "0"));
}

function base64urlToBytes(value) {
  const base64 = value.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(value.length / 4) * 4, "=");
  const binary = atob(base64);
  return Uint8Array.from(binary, (char) => char.charCodeAt(0));
}

function bytesToBase64url(bytes) {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function cleanApiUrl(value) {
  const parsed = new URL(String(value || DEFAULT_NODE_URL).trim());
  if (
    (parsed.protocol !== "http:" && parsed.protocol !== "https:") ||
    parsed.username ||
    parsed.password ||
    parsed.search ||
    parsed.hash ||
    (parsed.pathname !== "/" && parsed.pathname !== "")
  ) {
    throw new Error(t("error.rootNodeUrl"));
  }
  return parsed.origin;
}

function showReceipt(titleKey, parameters, id) {
  state.latestReceipt = {
    titleKey,
    parameters: parameters || {},
    id,
    status: "pending",
  };
  renderLatestReceipt();
}

function renderLatestReceipt() {
  const receipt = state.latestReceipt;
  const element = $("#lastReceipt");
  if (!receipt) {
    element.classList.add("empty-state");
    element.textContent = t("transaction.noneSession");
    return;
  }
  element.removeAttribute("data-i18n");
  element.classList.remove("empty-state");
  const detail =
    receipt.status === "confirmed"
      ? t("transaction.blockConfirmations", {
          block: receipt.block,
          confirmations: receipt.confirmations,
        })
      : t("transaction.pending");
  element.innerHTML = `
    <strong>${escapeHTML(t(receipt.titleKey, receipt.parameters))}</strong>
    <span>${escapeHTML(detail)}</span>
    <code>${escapeHTML(receipt.id)}</code>
  `;
}

async function monitorTransaction(id) {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    await delay(2000);
    try {
      const params = new URLSearchParams({ id });
      const response = await apiGet(`/api/transaction/status?${params.toString()}`);
      if (response.data?.confirmed) {
        if (state.latestReceipt?.id === id) {
          state.latestReceipt = {
            titleKey: "transaction.confirmed",
            parameters: {},
            id,
            status: "confirmed",
            block: response.data.block_index,
            confirmations: response.data.confirmations,
          };
          renderLatestReceipt();
        }
        await Promise.allSettled([refreshBalance(), loadHistory(false), loadTokens(false)]);
        setToast(t("status.transactionConfirmed"), "ok");
        return;
      }
    } catch {
      return;
    }
  }
}

function delay(milliseconds) {
  return new Promise((resolve) => window.setTimeout(resolve, milliseconds));
}

async function copyAddress() {
  if (!state.wallet) throw new Error(t("error.walletNotSelected"));
  await navigator.clipboard.writeText(state.wallet.public_key);
  setToast(t("status.addressCopied"), "ok");
}

function exportWallet() {
  if (!state.vault) throw new Error(t("error.encryptWalletFirst"));
  const blob = new Blob([JSON.stringify(state.vault, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `${safeFilename(state.wallet?.name)}.teon-vault.json`;
  link.click();
  URL.revokeObjectURL(url);
  setToast(t("status.backupSaved"), "ok");
}

function safeFilename(value) {
  return String(value || "wallet").trim().replace(/[^A-Za-z0-9_-]+/g, "_") || "wallet";
}

function shortAddress(value) {
  const text = String(value || "");
  return text.length > 20 ? `${text.slice(0, 10)}...${text.slice(-8)}` : text;
}

function formatBytes(value) {
  const bytes = Number(value || 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return "-";
  if (bytes >= 1024 * 1024) {
    return t("format.megabytes", { value: Math.round(bytes / (1024 * 1024)) });
  }
  if (bytes >= 1024) return t("format.kilobytes", { value: Math.round(bytes / 1024) });
  return t("format.bytes", { value: bytes });
}

function confirmAction(title, rows) {
  const dialog = $("#confirmDialog");
  $("#confirmTitle").textContent = title;
  $("#confirmDetails").innerHTML = rows
    .map(
      ([label, value]) =>
        `<div><dt>${escapeHTML(label)}</dt><dd>${escapeHTML(value)}</dd></div>`,
    )
    .join("");
  if (typeof dialog.showModal !== "function") {
    return Promise.resolve(window.confirm(title));
  }
  return new Promise((resolve) => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue === "confirm"), { once: true });
    dialog.showModal();
  });
}

function setToast(message, type) {
  const toast = $("#toast");
  toast.textContent = message;
  toast.classList.toggle("is-error", type === "error");
  toast.classList.toggle("is-ok", type === "ok");
}

function escapeHTML(value) {
  return String(value ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function startNetworkCanvas() {
  const canvas = $("#networkCanvas");
  const context = canvas.getContext("2d");
  if (!context) return;
  const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const nodes = Array.from({ length: 20 }, (_, index) => ({
    x: Math.random() * canvas.width,
    y: Math.random() * canvas.height,
    vx: (Math.random() - 0.5) * 0.35,
    vy: (Math.random() - 0.5) * 0.35,
    r: index % 5 === 0 ? 3.2 : 2.1,
  }));

  function frame() {
    const styles = window.getComputedStyle(document.documentElement);
    context.clearRect(0, 0, canvas.width, canvas.height);
    context.fillStyle = styles.getPropertyValue("--subtle").trim() || "#1d2925";
    context.fillRect(0, 0, canvas.width, canvas.height);
    for (const node of nodes) {
      if (!reducedMotion) {
        node.x += node.vx;
        node.y += node.vy;
        if (node.x < 8 || node.x > canvas.width - 8) node.vx *= -1;
        if (node.y < 8 || node.y > canvas.height - 8) node.vy *= -1;
      }
    }
    for (let i = 0; i < nodes.length; i += 1) {
      for (let j = i + 1; j < nodes.length; j += 1) {
        const dx = nodes[i].x - nodes[j].x;
        const dy = nodes[i].y - nodes[j].y;
        const distance = Math.sqrt(dx * dx + dy * dy);
        if (distance < 82) {
          const alpha = Math.max(0.08, 1 - distance / 90);
          context.strokeStyle =
            state.theme === "light"
              ? `rgba(8, 127, 122, ${alpha})`
              : `rgba(49, 175, 163, ${alpha})`;
          context.beginPath();
          context.moveTo(nodes[i].x, nodes[i].y);
          context.lineTo(nodes[j].x, nodes[j].y);
          context.stroke();
        }
      }
    }
    for (const node of nodes) {
      context.fillStyle = node.r > 3 ? styles.getPropertyValue("--coral") : styles.getPropertyValue("--teal");
      context.beginPath();
      context.arc(node.x, node.y, node.r, 0, Math.PI * 2);
      context.fill();
    }
    if (!reducedMotion) window.requestAnimationFrame(frame);
  }
  frame();
}

window.addEventListener("error", (event) => {
  setToast(event.error?.message || event.message, "error");
});

window.addEventListener("unhandledrejection", (event) => {
  setToast(event.reason?.message || t("error.unexpected"), "error");
});
