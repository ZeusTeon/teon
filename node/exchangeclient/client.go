package exchangeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"teon.network/exchangeapi"
)

const defaultMaxResponseBytes = int64(8 << 20)

type Client struct {
	baseURL          *url.URL
	httpClient       *http.Client
	maxResponseBytes int64
}

type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TEON exchange API error (%d %s): %s", e.StatusCode, e.Code, e.Message)
}

func New(baseURL string, httpClient *http.Client) (*Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" ||
		parsed.User != nil ||
		parsed.RawQuery != "" ||
		parsed.Fragment != "" {
		return nil, fmt.Errorf("base URL must be an absolute HTTP(S) root URL")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:          parsed,
		httpClient:       httpClient,
		maxResponseBytes: defaultMaxResponseBytes,
	}, nil
}

func (c *Client) Network(ctx context.Context) (exchangeapi.NetworkResponse, error) {
	var response exchangeapi.NetworkResponse
	err := c.do(ctx, http.MethodGet, "/exchange/v1/network", nil, nil, &response)
	return response, err
}

func (c *Client) Assets(ctx context.Context) (exchangeapi.AssetsResponse, error) {
	var response exchangeapi.AssetsResponse
	err := c.do(ctx, http.MethodGet, "/exchange/v1/assets", nil, nil, &response)
	return response, err
}

func (c *Client) ValidateAddress(ctx context.Context, address string) (exchangeapi.AddressValidationResponse, error) {
	var response exchangeapi.AddressValidationResponse
	err := c.do(
		ctx,
		http.MethodPost,
		"/exchange/v1/addresses/validate",
		nil,
		exchangeapi.AddressValidationRequest{Address: address},
		&response,
	)
	return response, err
}

func (c *Client) Account(ctx context.Context, address string, assetID string) (exchangeapi.AccountResponse, error) {
	query := make(url.Values)
	if assetID != "" {
		query.Set("asset_id", assetID)
	}
	var response exchangeapi.AccountResponse
	err := c.do(
		ctx,
		http.MethodGet,
		"/exchange/v1/accounts/"+url.PathEscape(address),
		query,
		nil,
		&response,
	)
	return response, err
}

func (c *Client) Events(ctx context.Context, cursor string, limit int) (exchangeapi.EventsResponse, error) {
	query := make(url.Values)
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	var response exchangeapi.EventsResponse
	err := c.do(ctx, http.MethodGet, "/exchange/v1/events", query, nil, &response)
	return response, err
}

func (c *Client) Transaction(ctx context.Context, transactionID string) (exchangeapi.TransactionResponse, error) {
	var response exchangeapi.TransactionResponse
	err := c.do(
		ctx,
		http.MethodGet,
		"/exchange/v1/transactions/"+url.PathEscape(transactionID),
		nil,
		nil,
		&response,
	)
	return response, err
}

func (c *Client) Broadcast(
	ctx context.Context,
	signed exchangeapi.BroadcastTransaction,
) (exchangeapi.BroadcastResponse, error) {
	var response exchangeapi.BroadcastResponse
	err := c.do(
		ctx,
		http.MethodPost,
		"/exchange/v1/transactions/broadcast",
		nil,
		exchangeapi.BroadcastRequest{Transaction: signed},
		&response,
	)
	return response, err
}

func (c *Client) do(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	requestBody interface{},
	responseBody interface{},
) error {
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawQuery = query.Encode()

	var body io.Reader
	if requestBody != nil {
		payload, err := json.Marshal(requestBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "teon-exchange-go/"+exchangeapi.Version)
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	limited := io.LimitReader(response.Body, c.maxResponseBytes+1)
	payload, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if int64(len(payload)) > c.maxResponseBytes {
		return fmt.Errorf("TEON exchange API response exceeds %d bytes", c.maxResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var apiResponse exchangeapi.ErrorResponse
		if json.Unmarshal(payload, &apiResponse) == nil && apiResponse.Error.Code != "" {
			return &APIError{
				StatusCode: response.StatusCode,
				Code:       apiResponse.Error.Code,
				Message:    apiResponse.Error.Message,
			}
		}
		return &APIError{
			StatusCode: response.StatusCode,
			Code:       "unexpected_response",
			Message:    strings.TrimSpace(string(payload)),
		}
	}
	if responseBody == nil {
		return nil
	}
	if err := json.Unmarshal(payload, responseBody); err != nil {
		return fmt.Errorf("decode TEON exchange API response: %w", err)
	}
	return nil
}
