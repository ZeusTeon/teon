package tradegateway

import (
	"fmt"
	"math/big"
	"strings"
)

const (
	teonDecimals = 8
	usdDecimals  = 6
)

var (
	teonScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(teonDecimals), nil)
	usdScale  = new(big.Int).Exp(big.NewInt(10), big.NewInt(usdDecimals), nil)
)

func parseDecimal(value string, decimals int) (*big.Int, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "-") || strings.HasPrefix(value, "+") {
		return nil, fmt.Errorf("positive decimal value required")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return nil, fmt.Errorf("invalid decimal value")
	}
	if len(parts[0]) > 40 {
		return nil, fmt.Errorf("decimal value is too large")
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
		if fraction == "" || len(fraction) > decimals {
			return nil, fmt.Errorf("no more than %d decimal places are allowed", decimals)
		}
	}
	for _, part := range []string{parts[0], fraction} {
		for _, character := range part {
			if character < '0' || character > '9' {
				return nil, fmt.Errorf("invalid decimal value")
			}
		}
	}
	combined := strings.TrimLeft(parts[0]+fraction+strings.Repeat("0", decimals-len(fraction)), "0")
	if combined == "" {
		combined = "0"
	}
	result, ok := new(big.Int).SetString(combined, 10)
	if !ok {
		return nil, fmt.Errorf("invalid decimal value")
	}
	return result, nil
}

func formatDecimal(units *big.Int, decimals int) string {
	if units == nil {
		return "0"
	}
	value := new(big.Int).Set(units)
	sign := ""
	if value.Sign() < 0 {
		sign = "-"
		value.Abs(value)
	}
	digits := value.String()
	if decimals == 0 {
		return sign + digits
	}
	if len(digits) <= decimals {
		digits = strings.Repeat("0", decimals-len(digits)+1) + digits
	}
	whole := digits[:len(digits)-decimals]
	fraction := strings.TrimRight(digits[len(digits)-decimals:], "0")
	if fraction == "" {
		return sign + whole
	}
	return sign + whole + "." + fraction
}

func quoteUSD(teonUnits *big.Int, priceMicros *big.Int) *big.Int {
	numerator := new(big.Int).Mul(teonUnits, priceMicros)
	quote, remainder := new(big.Int).QuoRem(numerator, teonScale, new(big.Int))
	if remainder.Sign() > 0 {
		quote.Add(quote, big.NewInt(1))
	}
	return quote
}
