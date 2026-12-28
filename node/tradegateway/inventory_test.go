package tradegateway

import (
	"bytes"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestAdminInventoryIsPrivateAndPublicStockIsShared(t *testing.T) {
	cfg, buyer := testTradeConfig(t)
	cfg.Rails = []Rail{
		{ID: "btc", Asset: "BTC", Network: "Bitcoin"},
		{ID: "ton", Asset: "TON", Network: "TON"},
	}
	server := testTradeServer(t, cfg, &fakeProvider{}, &fakeVerifier{})
	unauthorized := httptest.NewRecorder()
	server.Handler().ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/trade/v1/admin/inventory", nil))
	if unauthorized.Code != http.StatusNotFound {
		t.Fatalf("unauthorized inventory returned %d", unauthorized.Code)
	}
	request := httptest.NewRequest(http.MethodPut, "/trade/v1/admin/inventory", bytes.NewBufferString(`{"available_teon":"1000"}`))
	request.Header.Set(adminTokenHeader, cfg.AdminToken)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("set inventory returned %d: %s", response.Code, response.Body.String())
	}
	createTestOrder(t, server, map[string]string{
		"side": "buy", "teon_amount": "250", "rail": "ton", "teon_address": buyer,
	})
	public := httptest.NewRecorder()
	server.Handler().ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/trade/v1/config", nil))
	var payload struct {
		Data struct {
			SaleInventory SaleInventory `json:"sale_inventory"`
			Rails         []Rail        `json:"rails"`
		} `json:"data"`
	}
	if err := json.Unmarshal(public.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Data.SaleInventory.Configured || payload.Data.SaleInventory.AvailableTEON != "750" ||
		payload.Data.SaleInventory.ReservedTEON != "250" || len(payload.Data.Rails) != 2 {
		t.Fatalf("public shared inventory mismatch: %+v", payload.Data)
	}
}

func TestSharedInventoryAcrossRailsAndRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetAvailable(big.NewInt(1000)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, rail := range []string{"btc", "ton"} {
		wg.Add(1)
		go func(rail string) {
			defer wg.Done()
			results <- store.Create(Order{
				ID: rail, Side: "buy", Status: "creating_invoice",
				TEONAmountUnits: "600", Rail: Rail{ID: rail},
			})
		}(rail)
	}
	wg.Wait()
	close(results)
	successes := 0
	for result := range results {
		if result == nil {
			successes++
		}
	}
	if successes != 1 || store.Inventory().AvailableTEON != "0.000004" {
		t.Fatalf("inventory overbooked: successes=%d, state=%+v", successes, store.Inventory())
	}
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Inventory().ReservedTEON != "0.000006" {
		t.Fatalf("reservation lost on restart: %+v", reloaded.Inventory())
	}
	id := "btc"
	if _, ok := reloaded.Get(id); !ok {
		id = "ton"
	}
	if _, err := reloaded.Update(id, func(order *Order) error {
		order.Status = "expired"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reloaded.Inventory().AvailableTEON != "0.00001" || reloaded.Inventory().ReservedTEON != "0" {
		t.Fatalf("terminal invoice did not release stock: %+v", reloaded.Inventory())
	}
	if _, err := reloaded.Update(id, func(order *Order) error {
		order.Status = "payment_received"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reloaded.Inventory().AvailableTEON != "0.000004" {
		t.Fatalf("late payment did not re-reserve stock: %+v", reloaded.Inventory())
	}
	if _, err := reloaded.Update(id, func(order *Order) error {
		order.Status = "completed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reloaded.Inventory().AvailableTEON != "0.000004" || reloaded.Inventory().ReservedTEON != "0" {
		t.Fatalf("completed sale must consume stock: %+v", reloaded.Inventory())
	}
}

func TestLatePaymentWithoutStockNeedsOperatorReview(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetAvailable(big.NewInt(100)); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(Order{ID: "buy", Side: "buy", Status: "awaiting_payment", TEONAmountUnits: "100"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update("buy", func(order *Order) error { order.Status = "expired"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAvailable(big.NewInt(0)); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Update("buy", func(order *Order) error { order.Status = "payment_received"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "attention_required" || updated.FailureReason != "late_payment_inventory_unavailable" {
		t.Fatalf("late payment was not flagged: %+v", updated)
	}
}
