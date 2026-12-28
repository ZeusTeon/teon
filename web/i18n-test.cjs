const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const memoryStorage = new Map();
const dispatched = [];
global.localStorage = {
  getItem: (key) => memoryStorage.get(key) || null,
  setItem: (key, value) => memoryStorage.set(key, value),
};
Object.defineProperty(global, "navigator", {
  configurable: true,
  value: { language: "ar-EG", languages: ["ar-EG", "en-US"] },
});
global.CustomEvent = class CustomEvent {
  constructor(type, options) {
    this.type = type;
    this.detail = options?.detail;
  }
};
global.window = {};
global.document = {
  documentElement: { lang: "", dir: "" },
  querySelector: () => null,
  querySelectorAll: () => [],
  dispatchEvent: (event) => dispatched.push(event),
};

require("./i18n.js");

const i18n = window.TEON_I18N;
assert.equal(i18n.languages.length, 16, "expected 16 supported languages");
assert.equal(i18n.detectLanguage(), "en", "English should be the first-visit default");

const englishKeys = Object.keys(i18n.dictionaries.en).sort();
assert.ok(englishKeys.length >= 170, "translation catalog is unexpectedly small");
for (const language of i18n.languages) {
  assert.deepEqual(
    Object.keys(i18n.dictionaries[language.code]).sort(),
    englishKeys,
    `${language.code} dictionary is incomplete`,
  );
  for (const key of englishKeys) {
    assert.ok(i18n.dictionaries[language.code][key].trim(), `${language.code}.${key} is empty`);
  }
}

i18n.setLanguage("ar");
assert.equal(document.documentElement.lang, "ar");
assert.equal(document.documentElement.dir, "rtl");
assert.equal(i18n.t("network.everySeconds", { seconds: 5 }), "كل 5 ث");

i18n.setLanguage("uk-UA");
assert.equal(document.documentElement.lang, "uk");
assert.equal(document.documentElement.dir, "ltr");
assert.equal(memoryStorage.get("teon.web.language"), "uk");
assert.equal(dispatched.at(-1).detail.language, "uk");
assert.equal(i18n.detectLanguage(), "uk", "saved language should override the English default");

const referencedKeys = new Set();
const appSource = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
for (const match of appSource.matchAll(/\bt\("([^"]+)"/g)) referencedKeys.add(match[1]);
const htmlSource = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
for (const match of htmlSource.matchAll(/data-i18n(?:-placeholder|-aria-label)?="([^"]+)"/g)) {
  referencedKeys.add(match[1]);
}
for (const key of [
  "node.connected",
  "node.disconnected",
  "network.exchangeReady",
  "network.exchangeNeedsAudit",
  "trade.available",
  "trade.unavailableShort",
  "trade.status.awaiting_payment",
  "trade.status.payment_confirming",
  "trade.status.payment_received",
  "trade.status.awaiting_teon",
  "trade.status.teon_confirming",
  "trade.status.awaiting_payout",
  "trade.status.completed",
  "trade.status.failed",
  "trade.status.expired",
  "trade.status.attention_required",
]) {
  referencedKeys.add(key);
}
for (const key of referencedKeys) {
  assert.ok(i18n.dictionaries.en[key], `missing translation key referenced by UI: ${key}`);
}

const optionCodes = [...htmlSource.matchAll(/<option value="([^"]+)"/g)].map((match) => match[1]);
assert.deepEqual(
  optionCodes,
  i18n.languages.map(({ code }) => code),
  "language selector and catalog are out of sync",
);

process.stdout.write(
  `TEON i18n test passed: ${i18n.languages.length} languages, ${englishKeys.length} keys\n`,
);
