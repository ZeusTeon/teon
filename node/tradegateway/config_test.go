package tradegateway

import (
	"net/http/httptest"
	"testing"
)

func TestDefaultTradeRailsExposeRequestedAssetsAndWalletConnectors(t *testing.T) {
	t.Parallel()
	rails, err := parseRails(defaultRails)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"btc":       "manual",
		"eth":       "evm",
		"sol":       "solana",
		"ton":       "manual",
		"xrp":       "manual",
		"xmr":       "manual",
		"ada":       "manual",
		"usdterc20": "evm",
		"usdttrc20": "tron",
		"usdtsol":   "solana",
	}
	if len(rails) != len(want) {
		t.Fatalf("default rail count = %d, want %d", len(rails), len(want))
	}
	for _, rail := range rails {
		connector, ok := want[rail.ID]
		if !ok {
			t.Fatalf("unexpected default rail %q", rail.ID)
		}
		if rail.WalletConnector != connector {
			t.Fatalf("rail %q connector = %q, want %q", rail.ID, rail.WalletConnector, connector)
		}
	}
}

func TestLoadConfigRejectsInvalidEnabledBoolean(t *testing.T) {
	t.Setenv("TEON_TRADE_ENABLED", "sometimes")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("invalid TEON_TRADE_ENABLED was accepted")
	}
}

func TestHTTPSOriginRejectsPaths(t *testing.T) {
	t.Parallel()
	if _, err := httpsOrigin("https://teon.io/trade"); err == nil {
		t.Fatal("HTTPS origin with a path was accepted")
	}
	if _, err := httpsOrigin("https://teon.io"); err != nil {
		t.Fatalf("valid HTTPS origin was rejected: %v", err)
	}
}

func TestTradeClientIPTrustsForwardedHeaderOnlyFromLoopback(t *testing.T) {
	t.Parallel()
	loopback := httptest.NewRequest("GET", "/", nil)
	loopback.RemoteAddr = "127.0.0.1:12345"
	loopback.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := tradeClientIP(loopback); got != "203.0.113.9" {
		t.Fatalf("loopback proxy client IP = %q", got)
	}

	remote := httptest.NewRequest("GET", "/", nil)
	remote.RemoteAddr = "198.51.100.10:12345"
	remote.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := tradeClientIP(remote); got != "198.51.100.10" {
		t.Fatalf("untrusted forwarded client IP = %q", got)
	}
}
