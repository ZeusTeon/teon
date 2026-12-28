package exchangeapi

import (
	"bytes"
	"testing"
)

func TestEmbeddedOpenAPIContainsEveryExchangeRoute(t *testing.T) {
	if len(OpenAPISpec) == 0 {
		t.Fatal("embedded OpenAPI contract is empty")
	}
	for _, required := range [][]byte{
		[]byte("version: " + Version),
		[]byte("/exchange/v1/network:"),
		[]byte("/exchange/v1/assets:"),
		[]byte("/exchange/v1/addresses/validate:"),
		[]byte("/exchange/v1/accounts/{address}:"),
		[]byte("/exchange/v1/events:"),
		[]byte("/exchange/v1/transactions/{transaction_id}:"),
		[]byte("/exchange/v1/transactions/broadcast:"),
	} {
		if !bytes.Contains(OpenAPISpec, required) {
			t.Fatalf("OpenAPI contract is missing %q", required)
		}
	}
}
