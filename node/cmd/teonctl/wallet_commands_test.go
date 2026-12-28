package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"teon.network/exchangeapi"
	"teon.network/exchangeclient"
	"teon.network/transaction"
)

func TestCreateWalletFileRefusesOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "treasury.wallet.json")
	created, _, err := createWalletFile("Treasury", path)
	if err != nil {
		t.Fatal(err)
	}
	if created.PublicKey == "" {
		t.Fatal("wallet has no address")
	}
	if _, _, err := createWalletFile("Second", path); err == nil {
		t.Fatal("expected wallet overwrite to be refused")
	}
}

func TestClaimInitialSupplySignsProofAndWaitsForBalance(t *testing.T) {
	treasury, _, err := createWalletFile(
		"Treasury",
		filepath.Join(t.TempDir(), "treasury.wallet.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	claimed := false
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		body := ""
		switch r.URL.Path {
		case "/api/status":
			body = encodeTestResponse(t, map[string]any{
				"success": true,
				"data": map[string]any{
					"network_id":               "teon-testnet",
					"production_mode":          true,
					"initial_supply_available": !claimed,
				},
			})
		case "/api/genesis/claim":
			if r.Header.Get("X-TEON-Admin-Token") != "test-admin-token" {
				status = http.StatusUnauthorized
				body = `{"success":false,"message":"unauthorized"}`
				break
			}
			var proof transaction.Transaction
			if err := json.NewDecoder(r.Body).Decode(&proof); err != nil ||
				proof.From != treasury.PublicKey ||
				proof.To != treasury.PublicKey ||
				proof.NetworkID != "teon-testnet" ||
				proof.Nonce != 1 ||
				!proof.IsValid() {
				status = http.StatusBadRequest
				body = `{"success":false,"message":"invalid proof"}`
				break
			}
			claimed = true
			body = `{"success":true,"data":{}}`
		case "/api/wallet/balance":
			balance := "0"
			if claimed {
				balance = transaction.InitialSupplyUnitsString
			}
			body = encodeTestResponse(t, map[string]any{
				"success": true,
				"data":    map[string]any{"balance_units": balance},
			})
		default:
			status = http.StatusNotFound
			body = `{"success":false,"message":"not found"}`
		}
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := claimInitialSupply(
		ctx,
		client,
		"http://127.0.0.1:8080",
		"test-admin-token",
		treasury,
	); err != nil {
		t.Fatal(err)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func encodeTestResponse(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSafeServerURLRejectsRemotePlainHTTP(t *testing.T) {
	if _, err := safeServerURL("http://198.51.100.10:8080"); err == nil {
		t.Fatal("expected remote plain HTTP URL to be rejected")
	}
	if _, err := safeServerURL("http://127.0.0.1:8080"); err != nil {
		t.Fatal(err)
	}
}

func TestSendNativeTransferSignsBroadcastAndWaitsForFinality(t *testing.T) {
	source, _, err := createWalletFile(
		"Distribution",
		filepath.Join(t.TempDir(), "distribution.wallet.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	destination, _, err := createWalletFile(
		"Buyer",
		filepath.Join(t.TempDir(), "buyer.wallet.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	var broadcastID string
	httpClient := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		var body string
		switch {
		case r.URL.Path == "/exchange/v1/network":
			body = encodeTestResponse(t, exchangeapi.NetworkResponse{
				NetworkID:           "teon-testnet",
				NodeReady:           true,
				IntegrationAPIReady: true,
			})
		case strings.HasPrefix(r.URL.Path, "/exchange/v1/accounts/"):
			body = encodeTestResponse(t, exchangeapi.AccountResponse{
				Address:               source.PublicKey,
				AvailableBalanceUnits: "50000000000",
				NextNonce:             7,
			})
		case r.URL.Path == "/exchange/v1/transactions/broadcast":
			var request exchangeapi.BroadcastRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			timestamp, err := strconv.ParseInt(request.Transaction.Timestamp, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			tx := &transaction.Transaction{
				ID:          request.Transaction.ID,
				NetworkID:   request.Transaction.NetworkID,
				From:        request.Transaction.From,
				To:          request.Transaction.To,
				AmountUnits: request.Transaction.AmountUnits,
				FeeUnits:    request.Transaction.FeeUnits,
				Nonce:       request.Transaction.Nonce,
				Timestamp:   timestamp,
				Signature:   request.Transaction.Signature,
				Memo:        request.Transaction.Memo,
			}
			if tx.From != source.PublicKey || tx.To != destination.PublicKey ||
				tx.AmountUnits != "1250000000" || tx.Nonce != 7 || tx.Memo != "order:42" || !tx.IsValid() {
				t.Fatalf("invalid signed transfer: %+v", tx)
			}
			broadcastID = tx.ID
			body = encodeTestResponse(t, exchangeapi.BroadcastResponse{TransactionID: tx.ID})
		case strings.HasPrefix(r.URL.Path, "/exchange/v1/transactions/"):
			body = encodeTestResponse(t, exchangeapi.TransactionResponse{
				Final:       broadcastID != "",
				Transaction: exchangeapi.LedgerTransaction{ID: broadcastID},
			})
		default:
			status = http.StatusNotFound
			body = `{"error":{"code":"not_found","message":"not found"}}`
		}
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})}
	client, err := exchangeclient.New("http://127.0.0.1:8080", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	id, err := sendNativeTransfer(ctx, client, source, destination.PublicKey, "1250000000", "order:42")
	if err != nil {
		t.Fatal(err)
	}
	if id == "" || id != broadcastID {
		t.Fatalf("transaction id = %q, broadcast = %q", id, broadcastID)
	}
}
