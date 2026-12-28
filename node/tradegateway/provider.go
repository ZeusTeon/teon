package tradegateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxProviderResponseBytes = 1 << 20

type InvoiceRequest struct {
	OrderID      string
	PriceUSD     string
	PayCurrency  string
	Description  string
	CallbackURL  string
	SuccessURL   string
	CancelURL    string
	FixedRate    bool
	UserPaysFees bool
}

type Invoice struct {
	ID          string
	CheckoutURL string
}

type PaymentProvider interface {
	CreateInvoice(context.Context, InvoiceRequest) (Invoice, error)
	EstimateUSD(context.Context, string, string) (string, error)
	ValidateAddress(context.Context, string, string, string) error
}

type NOWPayments struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func NewNOWPayments(cfg Config) *NOWPayments {
	return &NOWPayments{
		BaseURL: cfg.ProviderAPIBase,
		APIKey:  cfg.ProviderAPIKey,
		Client:  &http.Client{Timeout: 12 * time.Second},
	}
}

func (provider *NOWPayments) CreateInvoice(ctx context.Context, input InvoiceRequest) (Invoice, error) {
	payload := map[string]any{
		"price_amount":        input.PriceUSD,
		"price_currency":      "usd",
		"pay_currency":        input.PayCurrency,
		"ipn_callback_url":    input.CallbackURL,
		"order_id":            input.OrderID,
		"order_description":   input.Description,
		"success_url":         input.SuccessURL,
		"cancel_url":          input.CancelURL,
		"is_fixed_rate":       input.FixedRate,
		"is_fee_paid_by_user": input.UserPaysFees,
	}
	var response struct {
		ID         json.RawMessage `json:"id"`
		InvoiceURL string          `json:"invoice_url"`
	}
	if err := provider.requestJSON(ctx, http.MethodPost, "/invoice", nil, payload, &response); err != nil {
		return Invoice{}, err
	}
	id := rawIdentifier(response.ID)
	checkout, err := httpsURL(strings.TrimSpace(response.InvoiceURL))
	if id == "" || err != nil {
		return Invoice{}, fmt.Errorf("payment provider returned an invalid invoice")
	}
	return Invoice{ID: id, CheckoutURL: checkout.String()}, nil
}

func (provider *NOWPayments) EstimateUSD(
	ctx context.Context,
	amountUSD string,
	currency string,
) (string, error) {
	query := url.Values{
		"amount":        {amountUSD},
		"currency_from": {"usd"},
		"currency_to":   {currency},
	}
	var response struct {
		EstimatedAmount json.RawMessage `json:"estimated_amount"`
	}
	if err := provider.requestJSON(ctx, http.MethodGet, "/estimate", query, nil, &response); err != nil {
		return "", err
	}
	amount := rawDecimal(response.EstimatedAmount)
	parsed, err := parseDecimal(amount, 18)
	if err != nil || parsed.Sign() <= 0 {
		return "", fmt.Errorf("payment provider returned an invalid estimate")
	}
	return formatDecimal(parsed, 18), nil
}

func (provider *NOWPayments) ValidateAddress(
	ctx context.Context,
	address string,
	currency string,
	extraID string,
) error {
	payload := map[string]any{
		"address":  address,
		"currency": currency,
	}
	if extraID != "" {
		payload["extra_id"] = extraID
	}
	var response struct {
		Result  bool   `json:"result"`
		Message string `json:"message"`
	}
	if err := provider.requestJSON(
		ctx,
		http.MethodPost,
		"/payout/validate-address",
		nil,
		payload,
		&response,
	); err != nil {
		return err
	}
	if !response.Result {
		message := strings.TrimSpace(response.Message)
		if message == "" {
			message = "payout address was rejected"
		}
		return fmt.Errorf("%s", message)
	}
	return nil
}

func (provider *NOWPayments) requestJSON(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	input any,
	output any,
) error {
	endpoint := provider.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("encode provider request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return fmt.Errorf("create provider request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("x-api-key", provider.APIKey)
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := provider.Client.Do(request)
	if err != nil {
		return fmt.Errorf("payment provider unavailable: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxProviderResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read payment provider response: %w", err)
	}
	if len(data) > maxProviderResponseBytes {
		return fmt.Errorf("payment provider response is too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var providerError struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &providerError)
		message := strings.TrimSpace(providerError.Message)
		if message == "" {
			message = http.StatusText(response.StatusCode)
		}
		return fmt.Errorf("payment provider rejected request: %s", message)
	}
	if err := json.Unmarshal(data, output); err != nil {
		return fmt.Errorf("decode payment provider response: %w", err)
	}
	return nil
}

func verifyNOWPaymentsSignature(raw []byte, received string, secret string) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("invalid webhook JSON")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, fmt.Errorf("webhook must contain one JSON object")
	}
	canonical, err := canonicalProviderJSON(payload)
	if err != nil {
		return nil, fmt.Errorf("canonicalize webhook: %w", err)
	}
	expected := hmac.New(sha512.New, []byte(strings.TrimSpace(secret)))
	_, _ = expected.Write(canonical)
	receivedBytes, err := hex.DecodeString(strings.TrimSpace(received))
	if err != nil || !hmac.Equal(expected.Sum(nil), receivedBytes) {
		return nil, fmt.Errorf("invalid webhook signature")
	}
	return payload, nil
}

func canonicalProviderJSON(payload map[string]any) ([]byte, error) {
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(output.Bytes()), nil
}

func rawIdentifier(value json.RawMessage) string {
	if len(value) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		return strings.TrimSpace(text)
	}
	var number json.Number
	if json.Unmarshal(value, &number) == nil {
		return number.String()
	}
	return ""
}

func rawDecimal(value json.RawMessage) string {
	if len(value) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		return strings.TrimSpace(text)
	}
	var number json.Number
	if json.Unmarshal(value, &number) == nil {
		return number.String()
	}
	var floating float64
	if json.Unmarshal(value, &floating) == nil {
		return strconv.FormatFloat(floating, 'f', -1, 64)
	}
	return ""
}
