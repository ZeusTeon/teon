package tradegateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"teon.network/wallet"
)

type fakeProvider struct {
	mu                sync.Mutex
	invoiceRequest    InvoiceRequest
	validated         bool
	validatedCurrency string
	validatedMemo     string
	estimatedCurrency string
	estimatedAmount   string
}

func (provider *fakeProvider) CreateInvoice(
	_ context.Context,
	input InvoiceRequest,
) (Invoice, error) {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	provider.invoiceRequest = input
	return Invoice{ID: "invoice-123", CheckoutURL: "https://pay.example/order/123"}, nil
}

func (provider *fakeProvider) EstimateUSD(
	_ context.Context,
	_ string,
	currency string,
) (string, error) {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	provider.estimatedCurrency = currency
	if provider.estimatedAmount == "" {
		return "0.0005", nil
	}
	return provider.estimatedAmount, nil
}

func (provider *fakeProvider) ValidateAddress(
	_ context.Context,
	address string,
	currency string,
	memo string,
) error {
	if address == "" {
		return errors.New("empty address")
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	provider.validated = true
	provider.validatedCurrency = currency
	provider.validatedMemo = memo
	return nil
}

func TestAdditionalRailsRouteToProviderAndKeepPayoutTag(t *testing.T) {
	t.Parallel()
	cfg, address := testTradeConfig(t)
	rails, err := parseRails(defaultRails)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Rails = rails
	provider := &fakeProvider{}
	server := testTradeServer(t, cfg, provider, &fakeVerifier{})

	for _, currency := range []string{"ton", "xrp", "xmr", "ada"} {
		buy := createTestOrder(t, server, map[string]string{
			"side": "buy", "teon_amount": "250", "rail": currency,
			"teon_address": address,
		})
		if buy.Order.Rail.ID != currency || provider.invoiceRequest.PayCurrency != currency {
			t.Fatalf("buy rail %q was not sent to provider: %+v", currency, buy.Order)
		}

		memo := ""
		if currency == "xrp" {
			memo = "123456"
		}
		sell := createTestOrder(t, server, map[string]string{
			"side": "sell", "teon_amount": "250", "rail": currency,
			"teon_address": address, "payout_address": "recipient-address",
			"payout_memo": memo,
		})
		if sell.Order.Rail.ID != currency || sell.Order.PayoutMemo != memo ||
			provider.validatedCurrency != currency || provider.validatedMemo != memo ||
			provider.estimatedCurrency != currency {
			t.Fatalf("sell rail %q did not preserve provider validation or tag: %+v", currency, sell.Order)
		}
	}
}

type fakeVerifier struct {
	mu   sync.Mutex
	err  error
	last []string
}

func (verifier *fakeVerifier) VerifyFinalTransfer(
	_ context.Context,
	id string,
	from string,
	to string,
	amount string,
) error {
	verifier.mu.Lock()
	defer verifier.mu.Unlock()
	verifier.last = []string{id, from, to, amount}
	return verifier.err
}

func TestBuyOrderRequiresSignedPaymentAndVerifiedSettlement(t *testing.T) {
	t.Parallel()
	cfg, buyerAddress := testTradeConfig(t)
	provider := &fakeProvider{}
	verifier := &fakeVerifier{}
	server := testTradeServer(t, cfg, provider, verifier)

	created := createTestOrder(t, server, map[string]string{
		"side":         "buy",
		"teon_amount":  "250",
		"rail":         "btc",
		"teon_address": buyerAddress,
	})
	if created.Order.Status != "awaiting_payment" || created.Order.QuoteUSD != "2.5" {
		t.Fatalf("unexpected buy order: %+v", created.Order)
	}
	if provider.invoiceRequest.OrderID != created.Order.ID ||
		provider.invoiceRequest.CallbackURL != cfg.PublicURL+"/trade/v1/webhooks/nowpayments" {
		t.Fatalf("provider invoice does not match order: %+v", provider.invoiceRequest)
	}

	wrongToken := httptest.NewRequest(
		http.MethodGet,
		"/trade/v1/orders/"+created.Order.ID,
		nil,
	)
	wrongToken.Header.Set(orderTokenHeader, "wrong")
	wrongResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(wrongResponse, wrongToken)
	if wrongResponse.Code != http.StatusNotFound {
		t.Fatalf("wrong order token returned %d", wrongResponse.Code)
	}

	wrongInvoiceBody := []byte(`{"invoice_id":"invoice-other","order_id":"` +
		created.Order.ID +
		`","pay_currency":"btc","payment_status":"finished",` +
		`"price_amount":2.5,"price_currency":"usd"}`)
	wrongInvoice := httptest.NewRequest(
		http.MethodPost,
		"/trade/v1/webhooks/nowpayments",
		bytes.NewReader(wrongInvoiceBody),
	)
	wrongInvoice.Header.Set(
		"x-nowpayments-sig",
		webhookSignature(t, wrongInvoiceBody, cfg.ProviderIPNSecret),
	)
	wrongInvoiceResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(wrongInvoiceResponse, wrongInvoice)
	if wrongInvoiceResponse.Code != http.StatusBadRequest {
		t.Fatalf("mismatched invoice returned %d", wrongInvoiceResponse.Code)
	}

	webhookBody := []byte(`{"invoice_id":"invoice-123","order_id":"` +
		created.Order.ID +
		`","pay_currency":"btc","payment_id":321,"payment_status":"finished",` +
		`"price_amount":2.5,"price_currency":"usd"}`)
	webhook := httptest.NewRequest(
		http.MethodPost,
		"/trade/v1/webhooks/nowpayments",
		bytes.NewReader(webhookBody),
	)
	webhook.Header.Set("x-nowpayments-sig", webhookSignature(t, webhookBody, cfg.ProviderIPNSecret))
	webhookResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(webhookResponse, webhook)
	if webhookResponse.Code != http.StatusOK {
		t.Fatalf("signed webhook returned %d: %s", webhookResponse.Code, webhookResponse.Body.String())
	}
	adminList := httptest.NewRequest(
		http.MethodGet,
		"/trade/v1/admin/orders?status=payment_received&limit=10",
		nil,
	)
	adminList.Header.Set(adminTokenHeader, cfg.AdminToken)
	adminListResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(adminListResponse, adminList)
	if adminListResponse.Code != http.StatusOK {
		t.Fatalf("admin order list returned %d: %s", adminListResponse.Code, adminListResponse.Body.String())
	}
	var listPayload struct {
		Data struct {
			Orders []PublicOrder `json:"orders"`
		} `json:"data"`
	}
	decodeResponse(t, adminListResponse, &listPayload)
	if len(listPayload.Data.Orders) != 1 || listPayload.Data.Orders[0].ID != created.Order.ID {
		t.Fatalf("admin order list mismatch: %+v", listPayload.Data.Orders)
	}

	completed := adminComplete(t, server, cfg.AdminToken, created.Order.ID, map[string]string{
		"transaction_id": testTransactionID("a"),
	})
	if completed.Status != "completed" || completed.TEONTransactionID == "" {
		t.Fatalf("buy settlement was not completed: %+v", completed)
	}
	if len(verifier.last) != 4 || verifier.last[1] != cfg.SettlementAddress ||
		verifier.last[2] != buyerAddress || verifier.last[3] != "25000000000" {
		t.Fatalf("settlement verification mismatch: %v", verifier.last)
	}
}

func TestSellOrderWaitsForFinalTEONBeforePayout(t *testing.T) {
	t.Parallel()
	cfg, sellerAddress := testTradeConfig(t)
	provider := &fakeProvider{estimatedAmount: "0.0042"}
	verifier := &fakeVerifier{err: ErrTransactionNotFinal}
	server := testTradeServer(t, cfg, provider, verifier)

	created := createTestOrder(t, server, map[string]string{
		"side":           "sell",
		"teon_amount":    "500",
		"rail":           "btc",
		"teon_address":   sellerAddress,
		"payout_address": "bc1qexampleaddress",
	})
	if created.Order.Status != "awaiting_teon" || !provider.validated {
		t.Fatalf("unexpected sell order: %+v", created.Order)
	}

	txBody := map[string]string{"transaction_id": testTransactionID("b")}
	pending := orderRequest(
		t,
		server,
		http.MethodPost,
		"/trade/v1/orders/"+created.Order.ID+"/teon-transaction",
		created.AccessToken,
		txBody,
	)
	if pending.Code != http.StatusAccepted {
		t.Fatalf("pending TEON transfer returned %d: %s", pending.Code, pending.Body.String())
	}

	verifier.mu.Lock()
	verifier.err = nil
	verifier.mu.Unlock()
	status := orderRequest(
		t,
		server,
		http.MethodGet,
		"/trade/v1/orders/"+created.Order.ID,
		created.AccessToken,
		nil,
	)
	var statusPayload struct {
		Data PublicOrder `json:"data"`
	}
	decodeResponse(t, status, &statusPayload)
	if statusPayload.Data.Status != "awaiting_payout" {
		t.Fatalf("final TEON transfer did not unlock payout: %+v", statusPayload.Data)
	}

	completed := adminComplete(t, server, cfg.AdminToken, created.Order.ID, map[string]string{
		"payout_transaction_id": "btc:abcdef123456",
	})
	if completed.Status != "completed" ||
		completed.PayoutTransactionID != "btc:abcdef123456" {
		t.Fatalf("sell payout was not completed: %+v", completed)
	}
}

func TestDisabledGatewayHidesPrivilegedRoutes(t *testing.T) {
	t.Parallel()
	cfg, _ := testTradeConfig(t)
	cfg.Enabled = false
	server := testTradeServer(t, cfg, &fakeProvider{}, &fakeVerifier{})

	for _, path := range []string{
		"/trade/v1/webhooks/nowpayments",
		"/trade/v1/admin/orders/missing/complete",
	} {
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		request.Header.Set(adminTokenHeader, cfg.AdminToken)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatalf("disabled route %s returned %d", path, response.Code)
		}
	}
}

func TestStorePrunesOnlyOldTerminalOrders(t *testing.T) {
	t.Parallel()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	for _, order := range []Order{
		{ID: "completed", Status: "completed", CreatedAt: old, UpdatedAt: old},
		{ID: "pending", Status: "awaiting_payout", CreatedAt: old, UpdatedAt: old},
	} {
		if err := store.Create(order); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PruneTerminal(time.Now().UTC().Add(-90 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, found := store.Get("completed"); found {
		t.Fatal("old terminal order was not pruned")
	}
	if _, found := store.Get("pending"); !found {
		t.Fatal("pending order was pruned")
	}
}

func testTradeConfig(t *testing.T) (Config, string) {
	t.Helper()
	settlement, err := wallet.CreateWallet("Settlement")
	if err != nil {
		t.Fatal(err)
	}
	user, err := wallet.CreateWallet("User")
	if err != nil {
		t.Fatal(err)
	}
	return Config{
		Enabled:           true,
		PublicURL:         "https://teon.example",
		DataDir:           t.TempDir(),
		AdminToken:        "test-admin-token-with-at-least-32-characters",
		PriceUSD:          "0.01",
		PriceMicros:       bigInteger("10000"),
		MinimumTEON:       "100",
		MinimumTEONUnits:  bigInteger("10000000000"),
		MaximumTEON:       "1000000",
		MaximumTEONUnits:  bigInteger("100000000000000"),
		SettlementAddress: settlement.PublicKey,
		ProviderIPNSecret: "test-provider-ipn-secret-long-value",
		Rails:             []Rail{{ID: "btc", Asset: "BTC", Network: "Bitcoin"}},
		QuoteTTL:          15 * time.Minute,
		RequestLimit:      1000,
	}, user.PublicKey
}

func testTradeServer(
	t *testing.T,
	cfg Config,
	provider PaymentProvider,
	verifier TransferVerifier,
) *Server {
	t.Helper()
	store, err := NewStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetAvailable(bigInteger("100000000000000")); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(cfg, store, provider, verifier)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func createTestOrder(t *testing.T, server *Server, body map[string]string) CreatedOrder {
	t.Helper()
	response := orderRequest(t, server, http.MethodPost, "/trade/v1/orders", "", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("create order returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Data CreatedOrder `json:"data"`
	}
	decodeResponse(t, response, &payload)
	if payload.Data.AccessToken == "" {
		t.Fatal("order access token is empty")
	}
	return payload.Data
}

func adminComplete(
	t *testing.T,
	server *Server,
	token string,
	orderID string,
	body map[string]string,
) PublicOrder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(
		http.MethodPost,
		"/trade/v1/admin/orders/"+orderID+"/complete",
		bytes.NewReader(data),
	)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(adminTokenHeader, token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("complete order returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Data PublicOrder `json:"data"`
	}
	decodeResponse(t, response, &payload)
	return payload.Data
}

func orderRequest(
	t *testing.T,
	server *Server,
	method string,
	path string,
	token string,
	body any,
) *httptest.ResponseRecorder {
	t.Helper()
	var requestBody bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&requestBody).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, &requestBody)
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set(orderTokenHeader, token)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response: %v: %s", err, response.Body.String())
	}
}

func webhookSignature(t *testing.T, raw []byte, secret string) string {
	t.Helper()
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalProviderJSON(payload)
	if err != nil {
		t.Fatal(err)
	}
	signature := hmac.New(sha512.New, []byte(secret))
	_, _ = signature.Write(canonical)
	return hex.EncodeToString(signature.Sum(nil))
}

func testTransactionID(character string) string {
	return strings.Repeat(character, 64)
}

func bigInteger(value string) *big.Int {
	integer, ok := new(big.Int).SetString(value, 10)
	if !ok {
		panic("invalid test integer")
	}
	return integer
}
