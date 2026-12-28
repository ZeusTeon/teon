package tradegateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"teon.network/transaction"
)

const (
	maxTradeRequestBytes = 64 << 10
	maxRateLimitClients  = 100000
	orderTokenHeader     = "X-TEON-Trade-Token"
	adminTokenHeader     = "X-TEON-Trade-Admin"
)

var payoutReferencePattern = regexp.MustCompile(`^[A-Za-z0-9:_-]{6,256}$`)

type apiResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data,omitempty"`
}

type CreatedOrder struct {
	Order       PublicOrder `json:"order"`
	AccessToken string      `json:"access_token"`
}

type createOrderRequest struct {
	Side          string `json:"side"`
	TEONAmount    string `json:"teon_amount"`
	Rail          string `json:"rail"`
	TEONAddress   string `json:"teon_address"`
	PayoutAddress string `json:"payout_address,omitempty"`
	PayoutMemo    string `json:"payout_memo,omitempty"`
}

type transactionRequest struct {
	TransactionID string `json:"transaction_id"`
}

type completionRequest struct {
	TransactionID       string `json:"transaction_id,omitempty"`
	PayoutTransactionID string `json:"payout_transaction_id,omitempty"`
}

type inventoryRequest struct {
	AvailableTEON string `json:"available_teon"`
}

type rateWindow struct {
	start time.Time
	count int
}

type Server struct {
	Config    Config
	Store     *Store
	Provider  PaymentProvider
	Verifier  TransferVerifier
	now       func() time.Time
	rateMu    sync.Mutex
	rates     map[string]rateWindow
	rateSweep time.Time
}

func NewServer(
	cfg Config,
	store *Store,
	provider PaymentProvider,
	verifier TransferVerifier,
) (*Server, error) {
	if store == nil || provider == nil || verifier == nil {
		return nil, fmt.Errorf("trade store, provider, and TEON verifier are required")
	}
	return &Server{
		Config:   cfg,
		Store:    store,
		Provider: provider,
		Verifier: verifier,
		now:      func() time.Time { return time.Now().UTC() },
		rates:    make(map[string]rateWindow),
	}, nil
}

func (server *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health/live", server.handleLive)
	mux.HandleFunc("/trade/v1/config", server.handleConfig)
	mux.HandleFunc("/trade/v1/orders", server.handleOrders)
	mux.HandleFunc("/trade/v1/orders/", server.handleOrder)
	mux.HandleFunc("/trade/v1/webhooks/nowpayments", server.handleWebhook)
	mux.HandleFunc("/trade/v1/admin/orders", server.handleAdminOrders)
	mux.HandleFunc("/trade/v1/admin/orders/", server.handleAdminOrder)
	mux.HandleFunc("/trade/v1/admin/inventory", server.handleAdminInventory)
	return server.security(server.cors(server.rateLimit(mux)))
}

func (server *Server) handleLive(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeError(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(writer, http.StatusOK, apiResponse{
		Success: true,
		Data: map[string]any{
			"status":  "running",
			"enabled": server.Config.Enabled,
		},
	})
}

func (server *Server) handleConfig(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeError(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	public := server.Config.Public()
	public.SaleInventory = server.Store.Inventory()
	writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: public})
}

func (server *Server) handleAdminInventory(writer http.ResponseWriter, request *http.Request) {
	if !server.adminAuthorized(request) {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	if request.Method == http.MethodGet {
		writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: server.Store.Inventory()})
		return
	}
	if request.Method != http.MethodPut {
		writeError(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var input inventoryRequest
	if err := decodeJSON(writer, request, &input); err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	units, err := parseDecimal(input.AvailableTEON, teonDecimals)
	initialSupply, _ := new(big.Int).SetString(transaction.InitialSupplyUnitsString, 10)
	if err != nil || units.Sign() < 0 || units.Cmp(initialSupply) > 0 {
		writeError(writer, "available_teon must be between 0 and the initial supply", http.StatusBadRequest)
		return
	}
	if err := server.Store.SetAvailable(units); err != nil {
		writeError(writer, "could not save inventory", http.StatusInternalServerError)
		return
	}
	writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: server.Store.Inventory()})
}

func (server *Server) handleOrders(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeError(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !server.Config.Enabled {
		writeError(writer, "trading gateway is not configured", http.StatusServiceUnavailable)
		return
	}
	var input createOrderRequest
	if err := decodeJSON(writer, request, &input); err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	created, err := server.createOrder(request.Context(), input)
	if err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(writer, http.StatusCreated, apiResponse{Success: true, Data: created})
}

func (server *Server) createOrder(
	ctx context.Context,
	input createOrderRequest,
) (CreatedOrder, error) {
	side := strings.ToLower(strings.TrimSpace(input.Side))
	if side != "buy" && side != "sell" {
		return CreatedOrder{}, fmt.Errorf("side must be buy or sell")
	}
	rail, ok := server.rail(strings.ToLower(strings.TrimSpace(input.Rail)))
	if !ok {
		return CreatedOrder{}, fmt.Errorf("unsupported payment asset or network")
	}
	teonAddress := strings.ToLower(strings.TrimSpace(input.TEONAddress))
	if !transaction.IsAddress(teonAddress) {
		return CreatedOrder{}, fmt.Errorf("valid TEON wallet address required")
	}
	amountUnits, err := parseDecimal(input.TEONAmount, teonDecimals)
	if err != nil || amountUnits.Sign() <= 0 {
		return CreatedOrder{}, fmt.Errorf("invalid TEON amount")
	}
	if amountUnits.Cmp(server.Config.MinimumTEONUnits) < 0 ||
		amountUnits.Cmp(server.Config.MaximumTEONUnits) > 0 {
		return CreatedOrder{}, fmt.Errorf(
			"TEON amount must be between %s and %s",
			server.Config.MinimumTEON,
			server.Config.MaximumTEON,
		)
	}
	quoteMicros := quoteUSD(amountUnits, server.Config.PriceMicros)
	if quoteMicros.Sign() <= 0 {
		return CreatedOrder{}, fmt.Errorf("quote is below provider precision")
	}
	orderID, err := randomHex(16)
	if err != nil {
		return CreatedOrder{}, fmt.Errorf("create order id: %w", err)
	}
	accessToken, err := randomHex(32)
	if err != nil {
		return CreatedOrder{}, fmt.Errorf("create order token: %w", err)
	}
	now := server.now()
	order := Order{
		ID:              orderID,
		AccessTokenHash: hashToken(accessToken),
		Side:            side,
		CreatedAt:       now,
		UpdatedAt:       now,
		ExpiresAt:       now.Add(server.Config.QuoteTTL),
		TEONAmount:      formatDecimal(amountUnits, teonDecimals),
		TEONAmountUnits: amountUnits.String(),
		TEONUSDPrice:    server.Config.PriceUSD,
		QuoteUSD:        formatDecimal(quoteMicros, usdDecimals),
		Rail:            rail,
		TEONAddress:     teonAddress,
	}

	if side == "buy" {
		order.Status = "creating_invoice"
		if err := server.Store.Create(order); err != nil {
			return CreatedOrder{}, fmt.Errorf("reserve sale inventory: %w", err)
		}
		invoice, invoiceErr := server.Provider.CreateInvoice(ctx, InvoiceRequest{
			OrderID:      order.ID,
			PriceUSD:     order.QuoteUSD,
			PayCurrency:  rail.ID,
			Description:  fmt.Sprintf("Buy %s TEON", order.TEONAmount),
			CallbackURL:  server.Config.PublicURL + "/trade/v1/webhooks/nowpayments",
			SuccessURL:   server.Config.PublicURL + "/?trade_order=" + order.ID,
			CancelURL:    server.Config.PublicURL + "/?trade_order=" + order.ID,
			FixedRate:    true,
			UserPaysFees: true,
		})
		if invoiceErr != nil {
			_, _ = server.Store.Update(order.ID, func(current *Order) error {
				current.Status = "failed"
				current.FailureReason = "invoice_creation_failed"
				return nil
			})
			return CreatedOrder{}, invoiceErr
		}
		order, err = server.Store.Update(order.ID, func(current *Order) error {
			current.Status = "awaiting_payment"
			current.ProviderInvoiceID = invoice.ID
			current.CheckoutURL = invoice.CheckoutURL
			return nil
		})
		if err != nil {
			return CreatedOrder{}, fmt.Errorf("save payment invoice: %w", err)
		}
	} else {
		payoutAddress := strings.TrimSpace(input.PayoutAddress)
		payoutMemo := strings.TrimSpace(input.PayoutMemo)
		if payoutAddress == "" || len(payoutAddress) > 256 || len(payoutMemo) > 128 {
			return CreatedOrder{}, fmt.Errorf("valid payout address required")
		}
		if err := server.Provider.ValidateAddress(
			ctx,
			payoutAddress,
			rail.ID,
			payoutMemo,
		); err != nil {
			return CreatedOrder{}, fmt.Errorf("invalid payout address: %w", err)
		}
		estimated, err := server.Provider.EstimateUSD(ctx, order.QuoteUSD, rail.ID)
		if err != nil {
			return CreatedOrder{}, fmt.Errorf("could not calculate payout: %w", err)
		}
		order.Status = "awaiting_teon"
		order.PayoutAddress = payoutAddress
		order.PayoutMemo = payoutMemo
		order.EstimatedPayoutAmount = estimated
		order.SettlementAddress = server.Config.SettlementAddress
		if err := server.Store.Create(order); err != nil {
			return CreatedOrder{}, fmt.Errorf("save trade order: %w", err)
		}
	}
	return CreatedOrder{Order: order.Public(), AccessToken: accessToken}, nil
}

func (server *Server) handleOrder(writer http.ResponseWriter, request *http.Request) {
	path := strings.TrimPrefix(request.URL.Path, "/trade/v1/orders/")
	if strings.HasSuffix(path, "/teon-transaction") {
		id := strings.TrimSuffix(path, "/teon-transaction")
		server.handleTEONTransaction(writer, request, id)
		return
	}
	if strings.Contains(path, "/") || path == "" || request.Method != http.MethodGet {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	order, ok := server.authorizedOrder(writer, request, path)
	if !ok {
		return
	}
	order = server.refreshOrder(request.Context(), order)
	writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: order.Public()})
}

func (server *Server) handleTEONTransaction(
	writer http.ResponseWriter,
	request *http.Request,
	id string,
) {
	if request.Method != http.MethodPost || id == "" || strings.Contains(id, "/") {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	order, ok := server.authorizedOrder(writer, request, id)
	if !ok {
		return
	}
	if order.Side != "sell" || (order.Status != "awaiting_teon" &&
		order.Status != "teon_confirming") {
		writeError(writer, "order is not waiting for TEON", http.StatusConflict)
		return
	}
	if server.now().After(order.ExpiresAt) && order.TEONTransactionID == "" {
		updated, _ := server.Store.Update(order.ID, func(current *Order) error {
			current.Status = "expired"
			return nil
		})
		writeJSON(writer, http.StatusConflict, apiResponse{Success: false, Data: updated.Public()})
		return
	}
	var input transactionRequest
	if err := decodeJSON(writer, request, &input); err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	transactionID := strings.ToLower(strings.TrimSpace(input.TransactionID))
	err := server.Verifier.VerifyFinalTransfer(
		request.Context(),
		transactionID,
		order.TEONAddress,
		order.SettlementAddress,
		order.TEONAmountUnits,
	)
	if err != nil && !errors.Is(err, ErrTransactionNotFinal) {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	updated, updateErr := server.Store.Update(order.ID, func(current *Order) error {
		current.TEONTransactionID = transactionID
		if errors.Is(err, ErrTransactionNotFinal) {
			current.Status = "teon_confirming"
		} else {
			current.Status = "awaiting_payout"
		}
		return nil
	})
	if updateErr != nil {
		writeError(writer, "could not update order", http.StatusInternalServerError)
		return
	}
	status := http.StatusOK
	if errors.Is(err, ErrTransactionNotFinal) {
		status = http.StatusAccepted
	}
	writeJSON(writer, status, apiResponse{Success: true, Data: updated.Public()})
}

func (server *Server) refreshOrder(ctx context.Context, order Order) Order {
	if order.Status == "teon_confirming" && order.TEONTransactionID != "" {
		err := server.Verifier.VerifyFinalTransfer(
			ctx,
			order.TEONTransactionID,
			order.TEONAddress,
			order.SettlementAddress,
			order.TEONAmountUnits,
		)
		if err == nil {
			updated, updateErr := server.Store.Update(order.ID, func(current *Order) error {
				if current.Status == "teon_confirming" {
					current.Status = "awaiting_payout"
				}
				return nil
			})
			if updateErr == nil {
				return updated
			}
		}
	}
	if server.now().After(order.ExpiresAt) &&
		order.Status == "awaiting_teon" {
		updated, err := server.Store.Update(order.ID, func(current *Order) error {
			current.Status = "expired"
			return nil
		})
		if err == nil {
			return updated
		}
	}
	return order
}

func (server *Server) handleWebhook(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeError(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !server.Config.Enabled {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, maxTradeRequestBytes))
	if err != nil {
		writeError(writer, "webhook is too large", http.StatusRequestEntityTooLarge)
		return
	}
	payload, err := verifyNOWPaymentsSignature(
		raw,
		request.Header.Get("x-nowpayments-sig"),
		server.Config.ProviderIPNSecret,
	)
	if err != nil {
		writeError(writer, err.Error(), http.StatusUnauthorized)
		return
	}
	orderID := payloadString(payload, "order_id")
	providerStatus := strings.ToLower(payloadString(payload, "payment_status"))
	if orderID == "" || providerStatus == "" {
		writeError(writer, "webhook order and status are required", http.StatusBadRequest)
		return
	}
	order, found := server.Store.Get(orderID)
	if !found || order.Side != "buy" {
		writeJSON(writer, http.StatusOK, apiResponse{Success: true})
		return
	}
	if err := validateWebhookOrder(payload, order); err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	_, err = server.Store.Update(orderID, func(current *Order) error {
		current.ProviderStatus = providerStatus
		if paymentID := payloadString(payload, "payment_id"); paymentID != "" {
			current.ProviderPaymentID = paymentID
		}
		switch providerStatus {
		case "finished":
			if current.Status == "awaiting_payment" || current.Status == "payment_confirming" ||
				current.Status == "expired" || current.Status == "failed" {
				current.Status = "payment_received"
			}
		case "confirming", "confirmed", "sending", "spending":
			if current.Status == "awaiting_payment" {
				current.Status = "payment_confirming"
			}
		case "failed":
			if current.Status == "awaiting_payment" || current.Status == "payment_confirming" {
				current.Status = "failed"
				current.FailureReason = "payment_failed"
			}
		case "expired":
			if current.Status == "awaiting_payment" || current.Status == "payment_confirming" {
				current.Status = "expired"
			}
		case "refunded":
			current.Status = "attention_required"
			current.FailureReason = "payment_refunded"
		case "waiting", "partially_paid":
		default:
			return fmt.Errorf("unsupported payment status")
		}
		return nil
	})
	if err != nil {
		writeError(writer, "could not process webhook", http.StatusBadRequest)
		return
	}
	writeJSON(writer, http.StatusOK, apiResponse{Success: true})
}

func validateWebhookOrder(payload map[string]any, order Order) error {
	if payloadString(payload, "invoice_id") != order.ProviderInvoiceID {
		return fmt.Errorf("webhook invoice does not match the order")
	}
	if strings.ToLower(payloadString(payload, "price_currency")) != "usd" ||
		strings.ToLower(payloadString(payload, "pay_currency")) != order.Rail.ID {
		return fmt.Errorf("webhook currency does not match the order")
	}
	price, err := parseDecimal(payloadString(payload, "price_amount"), usdDecimals)
	expected, expectedErr := parseDecimal(order.QuoteUSD, usdDecimals)
	if err != nil || expectedErr != nil || price.Cmp(expected) != 0 {
		return fmt.Errorf("webhook amount does not match the order")
	}
	return nil
}

func (server *Server) handleAdminOrder(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || !server.adminAuthorized(request) {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	path := strings.TrimPrefix(request.URL.Path, "/trade/v1/admin/orders/")
	if !strings.HasSuffix(path, "/complete") {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	id := strings.TrimSuffix(path, "/complete")
	order, found := server.Store.Get(id)
	if !found {
		writeError(writer, "order not found", http.StatusNotFound)
		return
	}
	var input completionRequest
	if err := decodeJSON(writer, request, &input); err != nil {
		writeError(writer, err.Error(), http.StatusBadRequest)
		return
	}
	if order.Side == "buy" {
		if order.Status != "payment_received" {
			writeError(writer, "buy order is not ready for TEON settlement", http.StatusConflict)
			return
		}
		txID := strings.ToLower(strings.TrimSpace(input.TransactionID))
		if err := server.Verifier.VerifyFinalTransfer(
			request.Context(),
			txID,
			server.Config.SettlementAddress,
			order.TEONAddress,
			order.TEONAmountUnits,
		); err != nil {
			writeError(writer, err.Error(), http.StatusBadRequest)
			return
		}
		updated, err := server.Store.Update(order.ID, func(current *Order) error {
			current.TEONTransactionID = txID
			current.Status = "completed"
			return nil
		})
		if err != nil {
			writeError(writer, "could not update order", http.StatusInternalServerError)
			return
		}
		order = updated
	} else {
		if order.Status != "awaiting_payout" {
			writeError(writer, "sell order is not ready for payout", http.StatusConflict)
			return
		}
		payoutID := strings.TrimSpace(input.PayoutTransactionID)
		if !payoutReferencePattern.MatchString(payoutID) {
			writeError(writer, "valid payout transaction reference required", http.StatusBadRequest)
			return
		}
		updated, err := server.Store.Update(order.ID, func(current *Order) error {
			current.PayoutTransactionID = payoutID
			current.Status = "completed"
			return nil
		})
		if err != nil {
			writeError(writer, "could not update order", http.StatusInternalServerError)
			return
		}
		order = updated
	}
	writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: order.Public()})
}

func (server *Server) handleAdminOrders(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || !server.adminAuthorized(request) {
		writeError(writer, "not found", http.StatusNotFound)
		return
	}
	status := strings.TrimSpace(request.URL.Query().Get("status"))
	limit := 100
	if rawLimit := request.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(writer, "limit must be between 1 and 200", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	orders := server.Store.List(status, limit)
	public := make([]PublicOrder, 0, len(orders))
	for _, order := range orders {
		public = append(public, order.Public())
	}
	writeJSON(writer, http.StatusOK, apiResponse{Success: true, Data: map[string]any{
		"orders": public,
	}})
}

func (server *Server) authorizedOrder(
	writer http.ResponseWriter,
	request *http.Request,
	id string,
) (Order, bool) {
	order, found := server.Store.Get(id)
	if !found {
		writeError(writer, "order not found", http.StatusNotFound)
		return Order{}, false
	}
	if !constantTimeToken(hashToken(request.Header.Get(orderTokenHeader)), order.AccessTokenHash) {
		writeError(writer, "order not found", http.StatusNotFound)
		return Order{}, false
	}
	return order, true
}

func (server *Server) adminAuthorized(request *http.Request) bool {
	if !server.Config.Enabled || strings.TrimSpace(server.Config.AdminToken) == "" {
		return false
	}
	return constantTimeToken(
		hashToken(request.Header.Get(adminTokenHeader)),
		hashToken(server.Config.AdminToken),
	)
}

func (server *Server) rail(id string) (Rail, bool) {
	for _, rail := range server.Config.Rails {
		if rail.ID == id {
			return rail, true
		}
	}
	return Rail{}, false
}

func (server *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(writer, request)
	})
}

func (server *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		origin := strings.TrimRight(request.Header.Get("Origin"), "/")
		if origin != "" {
			if server.Config.AllowedOrigin == "" || origin != server.Config.AllowedOrigin {
				writeError(writer, "origin not allowed", http.StatusForbidden)
				return
			}
			writer.Header().Set("Access-Control-Allow-Origin", origin)
			writer.Header().Set("Vary", "Origin")
			writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, "+orderTokenHeader)
			writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if request.Method == http.MethodOptions {
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func (server *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/trade/v1/webhooks/nowpayments" {
			next.ServeHTTP(writer, request)
			return
		}
		host := tradeClientIP(request)
		now := server.now()
		server.rateMu.Lock()
		if server.rateSweep.IsZero() || now.Sub(server.rateSweep) >= time.Minute {
			for client, item := range server.rates {
				if now.Sub(item.start) >= 2*time.Minute {
					delete(server.rates, client)
				}
			}
			server.rateSweep = now
		}
		window := server.rates[host]
		if window.start.IsZero() && len(server.rates) >= maxRateLimitClients {
			server.rateMu.Unlock()
			writeError(writer, "rate limiter capacity exceeded", http.StatusServiceUnavailable)
			return
		}
		if window.start.IsZero() || now.Sub(window.start) >= time.Minute {
			window = rateWindow{start: now}
		}
		window.count++
		server.rates[host] = window
		allowed := window.count <= server.Config.RequestLimit
		server.rateMu.Unlock()
		if !allowed {
			writeError(writer, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func tradeClientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	remoteIP := net.ParseIP(strings.TrimSpace(host))
	if remoteIP == nil || !remoteIP.IsLoopback() {
		return strings.TrimSpace(host)
	}
	forwarded := strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-For"), ",")[0])
	if parsed := net.ParseIP(forwarded); parsed != nil {
		return parsed.String()
	}
	return remoteIP.String()
}

func decodeJSON(writer http.ResponseWriter, request *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxTradeRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid request body")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return fmt.Errorf("request must contain one JSON object")
	}
	return nil
}

func writeJSON(writer http.ResponseWriter, status int, payload apiResponse) {
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(payload)
}

func writeError(writer http.ResponseWriter, message string, status int) {
	writeJSON(writer, status, apiResponse{Success: false, Message: message})
}

func randomHex(size int) (string, error) {
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func hashToken(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(sum[:])
}

func constantTimeToken(left string, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func payloadString(payload map[string]any, key string) string {
	value, ok := payload[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}
