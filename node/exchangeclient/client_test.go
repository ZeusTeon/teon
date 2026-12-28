package exchangeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"teon.network/exchangeapi"
)

func TestClientReadsEventsAndPreservesCursor(t *testing.T) {
	httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/exchange/v1/events" || r.URL.Query().Get("cursor") != "saved" {
			t.Fatalf("unexpected request: %s", r.URL.String())
		}
		payload, _ := json.Marshal(exchangeapi.EventsResponse{
			APIVersion: "1.0.0",
			NetworkID:  "teon-mainnet",
			NextCursor: "next",
		})
		return jsonResponse(http.StatusOK, payload), nil
	})}

	client, err := New("https://node.example.com", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	page, err := client.Events(context.Background(), "saved", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "next" {
		t.Fatalf("unexpected cursor %q", page.NextCursor)
	}
}

func TestClientReturnsStructuredAPIError(t *testing.T) {
	httpClient := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		payload, _ := json.Marshal(exchangeapi.ErrorResponse{
			Error: exchangeapi.Error{Code: "node_not_ready", Message: "node is not ready"},
		})
		return jsonResponse(http.StatusServiceUnavailable, payload), nil
	})}

	client, err := New("https://node.example.com", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Network(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "node_not_ready" {
		t.Fatalf("unexpected error: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func jsonResponse(status int, payload []byte) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(payload)),
	}
}

func TestClientRejectsUnsafeBaseURL(t *testing.T) {
	for _, value := range []string{
		"",
		"ftp://example.com",
		"https://user:pass@example.com",
		"https://example.com?token=secret",
	} {
		if _, err := New(value, nil); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}
