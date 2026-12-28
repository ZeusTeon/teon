package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"teon.network/blockchain"
	"teon.network/exchangeapi"
	"teon.network/storage"
	"teon.network/transaction"
	"teon.network/wallet"
)

func TestExchangeAPIProvidesCursorBasedDepositFlow(t *testing.T) {
	srv, sender, recipient, transfer := exchangeTestServer(t)

	networkRecorder := httptest.NewRecorder()
	srv.HandleExchangeNetwork(
		networkRecorder,
		httptest.NewRequest(http.MethodGet, "/exchange/v1/network", nil),
	)
	if networkRecorder.Code != http.StatusOK {
		t.Fatalf("network status %d: %s", networkRecorder.Code, networkRecorder.Body.String())
	}
	var network exchangeapi.NetworkResponse
	if err := json.Unmarshal(networkRecorder.Body.Bytes(), &network); err != nil {
		t.Fatal(err)
	}
	if !network.IntegrationAPIReady ||
		network.ExchangeReady ||
		network.NativeAsset.Decimals != 8 ||
		network.GenesisHash == "" ||
		network.TipHash == "" {
		t.Fatalf("unexpected network response: %+v", network)
	}

	accountRecorder := httptest.NewRecorder()
	srv.HandleExchangeAccount(
		accountRecorder,
		httptest.NewRequest(http.MethodGet, "/exchange/v1/accounts/"+recipient.PublicKey, nil),
	)
	if accountRecorder.Code != http.StatusOK {
		t.Fatalf("account status %d: %s", accountRecorder.Code, accountRecorder.Body.String())
	}
	var account exchangeapi.AccountResponse
	if err := json.Unmarshal(accountRecorder.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	if account.BalanceUnits != transfer.AmountUnits || account.NextNonce != 1 {
		t.Fatalf("unexpected account response: %+v", account)
	}

	firstPage := exchangeEventsRequest(t, srv, "", 1)
	if len(firstPage.Events) != 1 || firstPage.Events[0].Kind != "genesis_allocation" || !firstPage.HasMore {
		t.Fatalf("unexpected first event page: %+v", firstPage)
	}
	secondPage := exchangeEventsRequest(t, srv, firstPage.NextCursor, 1)
	if len(secondPage.Events) != 1 ||
		secondPage.Events[0].ID != transfer.ID ||
		secondPage.Events[0].Transaction.To != recipient.PublicKey ||
		secondPage.Events[0].Transaction.AmountUnits != transfer.AmountUnits ||
		!secondPage.Events[0].Final ||
		secondPage.HasMore {
		t.Fatalf("unexpected second event page: %+v", secondPage)
	}

	statusRecorder := httptest.NewRecorder()
	srv.HandleExchangeTransaction(
		statusRecorder,
		httptest.NewRequest(http.MethodGet, "/exchange/v1/transactions/"+transfer.ID, nil),
	)
	if statusRecorder.Code != http.StatusOK {
		t.Fatalf("transaction status %d: %s", statusRecorder.Code, statusRecorder.Body.String())
	}
	var status exchangeapi.TransactionResponse
	if err := json.Unmarshal(statusRecorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Final || status.Transaction.From != sender.PublicKey {
		t.Fatalf("unexpected transaction response: %+v", status)
	}
}

func TestExchangeAddressValidationReturnsResultInsteadOfGuessing(t *testing.T) {
	srv, _, recipient, _ := exchangeTestServer(t)
	for _, test := range []struct {
		address string
		valid   bool
	}{
		{address: recipient.PublicKey, valid: true},
		{address: "not-an-address", valid: false},
	} {
		body, err := json.Marshal(exchangeapi.AddressValidationRequest{Address: test.address})
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		srv.HandleExchangeValidateAddress(
			recorder,
			httptest.NewRequest(http.MethodPost, "/exchange/v1/addresses/validate", bytes.NewReader(body)),
		)
		if recorder.Code != http.StatusOK {
			t.Fatalf("validation status %d: %s", recorder.Code, recorder.Body.String())
		}
		var response exchangeapi.AddressValidationResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Valid != test.valid {
			t.Fatalf("unexpected validation for %q: %+v", test.address, response)
		}
	}
}

func TestExchangeBroadcastAcceptsOnlyValidSignedTransfer(t *testing.T) {
	srv, sender, recipient, _ := exchangeTestServer(t)
	tx := transaction.NewTransactionFromUnits(sender.PublicKey, recipient.PublicKey, "25")
	tx.NetworkID = srv.Blockchain.NetworkID
	tx.Nonce = srv.Blockchain.GetNextNonce(sender.PublicKey)
	tx.Memo = "customer:12345"
	if err := sender.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(exchangeapi.BroadcastRequest{
		Transaction: broadcastExchangeTransaction(tx),
	})
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	srv.HandleExchangeBroadcast(
		recorder,
		httptest.NewRequest(http.MethodPost, "/exchange/v1/transactions/broadcast", bytes.NewReader(payload)),
	)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("broadcast status %d: %s", recorder.Code, recorder.Body.String())
	}
	status := srv.Blockchain.GetTransactionStatus(tx.ID, 1)
	if !status.Found || status.Status != "pending" {
		t.Fatalf("expected pending transaction, got %+v", status)
	}

	var request exchangeapi.BroadcastRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		t.Fatal(err)
	}
	request.Transaction.FeeUnits = "1"
	payload, _ = json.Marshal(request)
	recorder = httptest.NewRecorder()
	srv.HandleExchangeBroadcast(
		recorder,
		httptest.NewRequest(http.MethodPost, "/exchange/v1/transactions/broadcast", bytes.NewReader(payload)),
	)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected non-zero fee to be rejected, got %d", recorder.Code)
	}
}

func broadcastExchangeTransaction(tx *transaction.Transaction) exchangeapi.BroadcastTransaction {
	return exchangeapi.BroadcastTransaction{
		ID:          tx.ID,
		Type:        tx.Type,
		NetworkID:   tx.NetworkID,
		From:        tx.From,
		To:          tx.To,
		AmountUnits: tx.AmountUnits,
		FeeUnits:    tx.FeeUnits,
		Nonce:       tx.Nonce,
		Timestamp:   strconv.FormatInt(tx.Timestamp, 10),
		Signature:   tx.Signature,
		Memo:        tx.Memo,
		TokenID:     tx.TokenID,
	}
}

func TestExchangeEventsRejectInvalidCursor(t *testing.T) {
	srv, _, _, _ := exchangeTestServer(t)
	recorder := httptest.NewRecorder()
	srv.HandleExchangeEvents(
		recorder,
		httptest.NewRequest(http.MethodGet, "/exchange/v1/events?cursor=not-a-cursor", nil),
	)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid cursor rejection, got %d", recorder.Code)
	}
}

func exchangeEventsRequest(t *testing.T, srv *Server, cursor string, limit int) exchangeapi.EventsResponse {
	t.Helper()
	query := make(url.Values)
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	recorder := httptest.NewRecorder()
	srv.HandleExchangeEvents(
		recorder,
		httptest.NewRequest(http.MethodGet, "/exchange/v1/events?"+query.Encode(), nil),
	)
	if recorder.Code != http.StatusOK {
		t.Fatalf("events status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response exchangeapi.EventsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func exchangeTestServer(t *testing.T) (*Server, *wallet.Wallet, *wallet.Wallet, *transaction.Transaction) {
	t.Helper()
	sender, err := wallet.CreateWallet("exchange-sender")
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := wallet.CreateWallet("exchange-recipient")
	if err != nil {
		t.Fatal(err)
	}
	chain := blockchain.NewBlockchain()
	genesis, assigned := chain.AssignInitialSupply(sender.PublicKey)
	if !assigned {
		t.Fatal("failed to assign test supply")
	}

	archive := storage.NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := archive.ArchiveBlock(genesis); err != nil {
		t.Fatal(err)
	}

	transfer := transaction.NewTransactionFromUnits(sender.PublicKey, recipient.PublicKey, "100000000")
	transfer.NetworkID = chain.NetworkID
	transfer.Nonce = chain.GetNextNonce(sender.PublicKey)
	if err := sender.SignTransaction(transfer); err != nil {
		t.Fatal(err)
	}
	if !chain.AddTransaction(transfer) {
		t.Fatal("failed to queue test transfer")
	}
	block, err := chain.FinalizeConsensusBlock(1, time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	srv := NewServer("0", chain, nil)
	srv.TxArchive = archive
	srv.RequiredConfirmations = 1
	return srv, sender, recipient, transfer
}
