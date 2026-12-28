package tradegateway

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const maxStoredTradeOrders = 50000

type Order struct {
	ID                    string    `json:"id"`
	AccessTokenHash       string    `json:"access_token_hash"`
	Side                  string    `json:"side"`
	Status                string    `json:"status"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
	ExpiresAt             time.Time `json:"expires_at"`
	TEONAmount            string    `json:"teon_amount"`
	TEONAmountUnits       string    `json:"teon_amount_units"`
	TEONUSDPrice          string    `json:"teon_usd_price"`
	QuoteUSD              string    `json:"quote_usd"`
	Rail                  Rail      `json:"rail"`
	TEONAddress           string    `json:"teon_address"`
	PayoutAddress         string    `json:"payout_address,omitempty"`
	PayoutMemo            string    `json:"payout_memo,omitempty"`
	EstimatedPayoutAmount string    `json:"estimated_payout_amount,omitempty"`
	SettlementAddress     string    `json:"settlement_address,omitempty"`
	CheckoutURL           string    `json:"checkout_url,omitempty"`
	ProviderInvoiceID     string    `json:"provider_invoice_id,omitempty"`
	ProviderPaymentID     string    `json:"provider_payment_id,omitempty"`
	ProviderStatus        string    `json:"provider_status,omitempty"`
	TEONTransactionID     string    `json:"teon_transaction_id,omitempty"`
	PayoutTransactionID   string    `json:"payout_transaction_id,omitempty"`
	FailureReason         string    `json:"failure_reason,omitempty"`
	InventoryReserved     bool      `json:"inventory_reserved,omitempty"`
}

type PublicOrder struct {
	ID                    string    `json:"id"`
	Side                  string    `json:"side"`
	Status                string    `json:"status"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
	ExpiresAt             time.Time `json:"expires_at"`
	TEONAmount            string    `json:"teon_amount"`
	TEONAmountUnits       string    `json:"teon_amount_units"`
	TEONUSDPrice          string    `json:"teon_usd_price"`
	QuoteUSD              string    `json:"quote_usd"`
	Rail                  Rail      `json:"rail"`
	TEONAddress           string    `json:"teon_address"`
	PayoutAddress         string    `json:"payout_address,omitempty"`
	PayoutMemo            string    `json:"payout_memo,omitempty"`
	EstimatedPayoutAmount string    `json:"estimated_payout_amount,omitempty"`
	SettlementAddress     string    `json:"settlement_address,omitempty"`
	CheckoutURL           string    `json:"checkout_url,omitempty"`
	ProviderStatus        string    `json:"provider_status,omitempty"`
	TEONTransactionID     string    `json:"teon_transaction_id,omitempty"`
	PayoutTransactionID   string    `json:"payout_transaction_id,omitempty"`
	FailureReason         string    `json:"failure_reason,omitempty"`
}

func (order Order) Public() PublicOrder {
	return PublicOrder{
		ID:                    order.ID,
		Side:                  order.Side,
		Status:                order.Status,
		CreatedAt:             order.CreatedAt,
		UpdatedAt:             order.UpdatedAt,
		ExpiresAt:             order.ExpiresAt,
		TEONAmount:            order.TEONAmount,
		TEONAmountUnits:       order.TEONAmountUnits,
		TEONUSDPrice:          order.TEONUSDPrice,
		QuoteUSD:              order.QuoteUSD,
		Rail:                  order.Rail,
		TEONAddress:           order.TEONAddress,
		PayoutAddress:         order.PayoutAddress,
		PayoutMemo:            order.PayoutMemo,
		EstimatedPayoutAmount: order.EstimatedPayoutAmount,
		SettlementAddress:     order.SettlementAddress,
		CheckoutURL:           order.CheckoutURL,
		ProviderStatus:        order.ProviderStatus,
		TEONTransactionID:     order.TEONTransactionID,
		PayoutTransactionID:   order.PayoutTransactionID,
		FailureReason:         order.FailureReason,
	}
}

type Store struct {
	mu             sync.RWMutex
	path           string
	orders         map[string]Order
	availableUnits *big.Int
	reservedUnits  *big.Int
}

type storedTradeState struct {
	Orders         map[string]Order `json:"orders"`
	AvailableUnits *string          `json:"sale_available_units"`
}

type SaleInventory struct {
	Configured    bool   `json:"configured"`
	AvailableTEON string `json:"available_teon"`
	ReservedTEON  string `json:"reserved_teon"`
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create trade data directory: %w", err)
	}
	store := &Store{
		path:          filepath.Join(dataDir, "orders.json"),
		orders:        make(map[string]Order),
		reservedUnits: new(big.Int),
	}
	data, err := os.ReadFile(store.path)
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read trade orders: %w", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode trade orders: %w", err)
	}
	if _, newFormat := raw["orders"]; newFormat {
		var state storedTradeState
		if err := json.Unmarshal(data, &state); err != nil || state.Orders == nil {
			return nil, fmt.Errorf("decode trade state: %v", err)
		}
		store.orders = state.Orders
		if state.AvailableUnits != nil {
			store.availableUnits = new(big.Int)
			if _, ok := store.availableUnits.SetString(*state.AvailableUnits, 10); !ok || store.availableUnits.Sign() < 0 {
				return nil, fmt.Errorf("invalid sale inventory")
			}
		}
	} else if err := json.Unmarshal(data, &store.orders); err != nil {
		return nil, fmt.Errorf("decode legacy trade orders: %w", err)
	}
	for _, order := range store.orders {
		if order.Side == "buy" && order.InventoryReserved {
			units, ok := new(big.Int).SetString(order.TEONAmountUnits, 10)
			if !ok || units.Sign() <= 0 {
				return nil, fmt.Errorf("invalid reserved buy amount")
			}
			store.reservedUnits.Add(store.reservedUnits, units)
		}
	}
	if store.availableUnits == nil && store.reservedUnits.Sign() != 0 {
		return nil, fmt.Errorf("reserved inventory without a sale listing")
	}
	return store, nil
}

func (store *Store) Inventory() SaleInventory {
	store.mu.RLock()
	defer store.mu.RUnlock()
	result := SaleInventory{AvailableTEON: "0", ReservedTEON: "0"}
	if store.availableUnits == nil {
		return result
	}
	result.Configured = true
	result.AvailableTEON = formatDecimal(store.availableUnits, teonDecimals)
	result.ReservedTEON = formatDecimal(store.reservedUnits, teonDecimals)
	return result
}

// SetAvailable sets free sale inventory. Existing reservations remain untouched.
func (store *Store) SetAvailable(units *big.Int) error {
	if units == nil || units.Sign() < 0 {
		return fmt.Errorf("invalid sale inventory")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	previous := store.availableUnits
	store.availableUnits = new(big.Int).Set(units)
	if err := store.saveLocked(); err != nil {
		store.availableUnits = previous
		return err
	}
	return nil
}

func (store *Store) Create(order Order) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if order.InventoryReserved {
		return fmt.Errorf("new orders cannot carry a reservation")
	}
	if _, exists := store.orders[order.ID]; exists {
		return fmt.Errorf("order already exists")
	}
	if len(store.orders) >= maxStoredTradeOrders {
		return fmt.Errorf("trade order storage capacity reached")
	}
	var amount *big.Int
	if order.Side == "buy" {
		amount = new(big.Int)
		if _, ok := amount.SetString(order.TEONAmountUnits, 10); !ok || amount.Sign() <= 0 {
			return fmt.Errorf("invalid buy amount")
		}
		if store.availableUnits == nil {
			return fmt.Errorf("sale inventory is not configured")
		}
		if store.availableUnits.Cmp(amount) < 0 {
			return fmt.Errorf("not enough TEON available for sale")
		}
		store.availableUnits.Sub(store.availableUnits, amount)
		store.reservedUnits.Add(store.reservedUnits, amount)
		order.InventoryReserved = true
	}
	store.orders[order.ID] = order
	if err := store.saveLocked(); err != nil {
		delete(store.orders, order.ID)
		if amount != nil {
			store.availableUnits.Add(store.availableUnits, amount)
			store.reservedUnits.Sub(store.reservedUnits, amount)
		}
		return err
	}
	return nil
}

func (store *Store) PruneTerminal(before time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	changed := false
	pruned := make(map[string]Order)
	for id, order := range store.orders {
		if !order.UpdatedAt.Before(before) {
			continue
		}
		switch order.Status {
		case "completed", "failed", "expired":
			pruned[id] = order
			delete(store.orders, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := store.saveLocked(); err != nil {
		for id, order := range pruned {
			store.orders[id] = order
		}
		return err
	}
	return nil
}

func (store *Store) Get(id string) (Order, bool) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	order, ok := store.orders[id]
	return order, ok
}

func (store *Store) List(status string, limit int) []Order {
	store.mu.RLock()
	defer store.mu.RUnlock()
	orders := make([]Order, 0, len(store.orders))
	for _, order := range store.orders {
		if status == "" || order.Status == status {
			orders = append(orders, order)
		}
	}
	sort.Slice(orders, func(left int, right int) bool {
		return orders[left].CreatedAt.After(orders[right].CreatedAt)
	})
	if limit > 0 && len(orders) > limit {
		orders = orders[:limit]
	}
	return orders
}

func (store *Store) Update(id string, update func(*Order) error) (Order, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	order, ok := store.orders[id]
	if !ok {
		return Order{}, fmt.Errorf("order not found")
	}
	previous := order
	if err := update(&order); err != nil {
		return Order{}, err
	}
	previousAvailable := store.availableUnits
	previousReserved := new(big.Int).Set(store.reservedUnits)
	if previousAvailable != nil {
		store.availableUnits = new(big.Int).Set(previousAvailable)
	}
	if order.Side == "buy" {
		amount, ok := new(big.Int).SetString(order.TEONAmountUnits, 10)
		if !ok || amount.Sign() <= 0 {
			store.availableUnits = previousAvailable
			return Order{}, fmt.Errorf("invalid buy amount")
		}
		if order.InventoryReserved && (order.Status == "failed" || order.Status == "expired") {
			store.availableUnits.Add(store.availableUnits, amount)
			order.InventoryReserved = false
		} else if order.InventoryReserved && order.Status == "completed" {
			order.InventoryReserved = false
		} else if !order.InventoryReserved && order.Status == "payment_received" {
			if store.availableUnits == nil || store.availableUnits.Cmp(amount) < 0 {
				order.Status = "attention_required"
				order.FailureReason = "late_payment_inventory_unavailable"
			} else {
				store.availableUnits.Sub(store.availableUnits, amount)
				order.InventoryReserved = true
			}
		}
		if previous.InventoryReserved && !order.InventoryReserved {
			store.reservedUnits.Sub(store.reservedUnits, amount)
		} else if !previous.InventoryReserved && order.InventoryReserved {
			store.reservedUnits.Add(store.reservedUnits, amount)
		}
	}
	order.UpdatedAt = time.Now().UTC()
	store.orders[id] = order
	if err := store.saveLocked(); err != nil {
		store.orders[id] = previous
		store.availableUnits = previousAvailable
		store.reservedUnits = previousReserved
		return Order{}, err
	}
	return order, nil
}

func (store *Store) saveLocked() error {
	state := storedTradeState{Orders: store.orders}
	if store.availableUnits != nil {
		value := store.availableUnits.String()
		state.AvailableUnits = &value
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode trade orders: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(store.path)
	temp, err := os.CreateTemp(dir, "orders.tmp-*")
	if err != nil {
		return fmt.Errorf("create trade order temp file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, store.path); err != nil {
		return fmt.Errorf("replace trade orders: %w", err)
	}
	return nil
}
