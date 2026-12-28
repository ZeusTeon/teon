package tradegateway

import (
	"math/big"
	"testing"
)

func TestDecimalRoundTrip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		decimals int
		want     string
	}{
		{input: "1", decimals: 8, want: "1"},
		{input: "1.23000000", decimals: 8, want: "1.23"},
		{input: "0.000001", decimals: 6, want: "0.000001"},
		{input: "10000000000000", decimals: 8, want: "10000000000000"},
	}
	for _, test := range tests {
		units, err := parseDecimal(test.input, test.decimals)
		if err != nil {
			t.Fatalf("parse %q: %v", test.input, err)
		}
		if got := formatDecimal(units, test.decimals); got != test.want {
			t.Fatalf("format %q: got %q, want %q", test.input, got, test.want)
		}
	}
}

func TestDecimalRejectsLossyOrSignedValues(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", "-1", "+1", "1e3", "1.000000001", "1,5", "abc"} {
		if _, err := parseDecimal(value, 8); err == nil {
			t.Fatalf("parseDecimal accepted %q", value)
		}
	}
}

func TestQuoteUSDUsesIntegerArithmetic(t *testing.T) {
	t.Parallel()
	amount := new(big.Int)
	amount.SetString("123456789", 10)
	price := big.NewInt(10_000)
	got := formatDecimal(quoteUSD(amount, price), usdDecimals)
	if got != "0.012346" {
		t.Fatalf("unexpected quote: %s", got)
	}
}
