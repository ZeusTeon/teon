package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"teon.network/blockchain"
	"teon.network/buildinfo"
	"teon.network/exchangeapi"
	"teon.network/storage"
	"teon.network/transaction"
)

func (s *Server) HandleExchangeNetwork(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	nodeReady := s.exchangeNodeReady(r.Context())
	genesis := s.Blockchain.GetBlockByIndex(0)
	tip := s.Blockchain.GetLatestBlock()
	genesisHash := ""
	tipHash := ""
	if genesis != nil {
		genesisHash = genesis.Hash
	}
	if tip != nil {
		tipHash = tip.Hash
	}
	writeExchangeJSON(w, http.StatusOK, exchangeapi.NetworkResponse{
		APIVersion:            exchangeapi.Version,
		NodeVersion:           buildinfo.Version,
		NetworkID:             s.Blockchain.NetworkID,
		ChainHeight:           s.Blockchain.GetLatestIndex(),
		GenesisHash:           genesisHash,
		TipHash:               tipHash,
		Consensus:             s.consensusModeLabel(),
		NodeReady:             nodeReady,
		IntegrationAPIReady:   nodeReady && s.TxArchive != nil,
		ExchangeReady:         false,
		FinalityModel:         s.exchangeFinalityModel(),
		RequiredConfirmations: s.RequiredConfirmations,
		TransferFeeUnits:      "0",
		NativeAsset:           nativeExchangeAsset(),
	})
}

func (s *Server) HandleExchangeAssets(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	assets := []exchangeapi.Asset{nativeExchangeAsset()}
	for _, token := range s.Blockchain.ListTokens() {
		assets = append(assets, tokenExchangeAsset(token))
	}
	writeExchangeJSON(w, http.StatusOK, exchangeapi.AssetsResponse{
		APIVersion: exchangeapi.Version,
		NetworkID:  s.Blockchain.NetworkID,
		Assets:     assets,
	})
}

func (s *Server) HandleExchangeValidateAddress(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodPost) {
		return
	}
	var request exchangeapi.AddressValidationRequest
	if err := s.decodeJSON(w, r, &request); err != nil {
		writeExchangeError(w, http.StatusBadRequest, "invalid_request", "request must contain one address")
		return
	}
	request.Address = strings.TrimSpace(request.Address)
	response := exchangeapi.AddressValidationResponse{
		NetworkID: s.Blockchain.NetworkID,
		Address:   request.Address,
		Valid:     transaction.IsAddress(request.Address),
	}
	if !response.Valid {
		response.Reason = "address must be a canonical lowercase 128-character P-256 public key"
	}
	writeExchangeJSON(w, http.StatusOK, response)
}

func (s *Server) HandleExchangeAccount(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	if !s.exchangeNodeReady(r.Context()) {
		writeExchangeError(w, http.StatusServiceUnavailable, "node_not_ready", "node is not ready")
		return
	}

	address := strings.TrimPrefix(r.URL.Path, "/exchange/v1/accounts/")
	if strings.Contains(address, "/") || !transaction.IsAddress(address) {
		writeExchangeError(w, http.StatusBadRequest, "invalid_address", "a canonical TEON address is required")
		return
	}

	assetID := strings.TrimSpace(r.URL.Query().Get("asset_id"))
	if assetID == "" {
		assetID = exchangeapi.NativeAssetID
	}

	var asset exchangeapi.Asset
	var balanceUnits string
	var availableUnits string
	switch {
	case assetID == exchangeapi.NativeAssetID:
		asset = nativeExchangeAsset()
		balanceUnits = s.Blockchain.GetBalanceUnits(address)
		availableUnits = s.Blockchain.GetAvailableBalanceUnits(address)
	case transaction.IsTokenID(assetID):
		token, ok := s.Blockchain.GetToken(assetID)
		if !ok {
			writeExchangeError(w, http.StatusNotFound, "asset_not_found", "asset was not found")
			return
		}
		asset = tokenExchangeAsset(token)
		balanceUnits = s.Blockchain.GetTokenBalanceUnits(assetID, address)
		availableUnits = s.Blockchain.GetAvailableTokenBalanceUnits(assetID, address)
	default:
		writeExchangeError(w, http.StatusBadRequest, "invalid_asset", "asset_id must be TEON or a token id")
		return
	}

	writeExchangeJSON(w, http.StatusOK, exchangeapi.AccountResponse{
		NetworkID:             s.Blockchain.NetworkID,
		ChainHeight:           s.Blockchain.GetLatestIndex(),
		Address:               address,
		Asset:                 asset,
		BalanceUnits:          balanceUnits,
		AvailableBalanceUnits: availableUnits,
		NextNonce:             s.Blockchain.GetNextNonce(address),
	})
}

func (s *Server) HandleExchangeEvents(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	if !s.exchangeNodeReady(r.Context()) {
		writeExchangeError(w, http.StatusServiceUnavailable, "node_not_ready", "node is not ready")
		return
	}
	if s.TxArchive == nil {
		writeExchangeError(w, http.StatusServiceUnavailable, "archive_unavailable", "transaction archive is unavailable")
		return
	}

	limit, err := exchangeLimit(r)
	if err != nil {
		writeExchangeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	cursor := r.URL.Query().Get("cursor")
	if _, _, err := storage.DecodeReceiptCursor(cursor); err != nil {
		writeExchangeError(w, http.StatusBadRequest, "invalid_cursor", "cursor is invalid")
		return
	}
	height := s.Blockchain.GetLatestIndex()
	receipts, nextCursor, hasMore, err := s.TxArchive.GetReceiptsAfterHeight(cursor, limit, height)
	if err != nil {
		writeExchangeError(w, http.StatusInternalServerError, "archive_unavailable", "transaction archive cannot be read")
		return
	}

	events := make([]exchangeapi.AssetEvent, 0, len(receipts))
	for _, receipt := range receipts {
		event, ok := s.exchangeEvent(receipt, height)
		if !ok {
			writeExchangeError(w, http.StatusInternalServerError, "archive_corrupt", "transaction archive contains an invalid event")
			return
		}
		events = append(events, event)
	}
	writeExchangeJSON(w, http.StatusOK, exchangeapi.EventsResponse{
		APIVersion:  exchangeapi.Version,
		NetworkID:   s.Blockchain.NetworkID,
		ChainHeight: height,
		Events:      events,
		NextCursor:  nextCursor,
		HasMore:     hasMore,
	})
}

func (s *Server) HandleExchangeTransaction(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	if !s.exchangeNodeReady(r.Context()) {
		writeExchangeError(w, http.StatusServiceUnavailable, "node_not_ready", "node is not ready")
		return
	}

	txID := strings.TrimPrefix(r.URL.Path, "/exchange/v1/transactions/")
	if strings.Contains(txID, "/") || !transaction.IsTokenID(txID) {
		writeExchangeError(w, http.StatusBadRequest, "invalid_transaction_id", "a canonical transaction id is required")
		return
	}
	status := s.Blockchain.GetTransactionStatus(txID, s.RequiredConfirmations)
	if !status.Found {
		if archived, ok := s.transactionStatusFromArchive(txID); ok {
			status = archived
		}
	}
	if !status.Found || status.Transaction == nil {
		writeExchangeError(w, http.StatusNotFound, "transaction_not_found", "transaction was not found")
		return
	}

	response := exchangeapi.TransactionResponse{
		APIVersion:            exchangeapi.Version,
		NetworkID:             s.Blockchain.NetworkID,
		ChainHeight:           s.Blockchain.GetLatestIndex(),
		Status:                status.Status,
		Confirmed:             status.Confirmed,
		Final:                 status.Final,
		Confirmations:         status.Confirmations,
		RequiredConfirmations: status.RequiredConfirmations,
		BlockHash:             status.BlockHash,
		Transaction:           ledgerExchangeTransaction(status.Transaction),
	}
	if status.Confirmed {
		blockHeight := status.BlockIndex
		response.BlockHeight = &blockHeight
	}
	writeExchangeJSON(w, http.StatusOK, response)
}

func (s *Server) HandleExchangeBroadcast(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodPost) {
		return
	}
	if !s.exchangeNodeReady(r.Context()) {
		writeExchangeError(w, http.StatusServiceUnavailable, "node_not_ready", "node is not ready")
		return
	}

	var request exchangeapi.BroadcastRequest
	if err := s.decodeJSON(w, r, &request); err != nil {
		writeExchangeError(w, http.StatusBadRequest, "invalid_request", "request must contain one signed transaction")
		return
	}
	signed := request.Transaction
	timestamp, err := parseExchangeTimestamp(signed.Timestamp)
	if err != nil {
		writeExchangeError(w, http.StatusBadRequest, "invalid_transaction", "transaction timestamp is invalid")
		return
	}
	tx := &transaction.Transaction{
		ID:          signed.ID,
		Type:        signed.Type,
		NetworkID:   signed.NetworkID,
		From:        signed.From,
		To:          signed.To,
		AmountUnits: signed.AmountUnits,
		FeeUnits:    signed.FeeUnits,
		Nonce:       signed.Nonce,
		Timestamp:   timestamp,
		Signature:   signed.Signature,
		Memo:        signed.Memo,
		TokenID:     signed.TokenID,
	}
	if tx.NetworkID != s.Blockchain.NetworkID ||
		(!tx.IsTEONTransfer() && !tx.IsTokenTransfer()) ||
		tx.FeeUnits != "0" ||
		!tx.IsValid() {
		writeExchangeError(w, http.StatusBadRequest, "invalid_transaction", "signed transaction is invalid for this network")
		return
	}

	consensusHash := ""
	if s.ConsensusClient != nil {
		var err error
		consensusHash, err = s.ConsensusClient.SubmitTransaction(r.Context(), tx)
		if err != nil {
			writeExchangeError(w, http.StatusBadRequest, "transaction_rejected", err.Error())
			return
		}
	} else {
		if !s.Blockchain.AddTransaction(tx) {
			writeExchangeError(w, http.StatusBadRequest, "transaction_rejected", "transaction was rejected")
			return
		}
		if s.Node != nil {
			s.Node.BroadcastTransaction(tx)
		}
		s.saveBlockchain()
	}

	writeExchangeJSON(w, http.StatusAccepted, exchangeapi.BroadcastResponse{
		APIVersion:    exchangeapi.Version,
		NetworkID:     s.Blockchain.NetworkID,
		Status:        "accepted",
		TransactionID: tx.ID,
		ConsensusHash: consensusHash,
	})
}

func (s *Server) HandleExchangeOpenAPI(w http.ResponseWriter, r *http.Request) {
	if !exchangeMethod(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(exchangeapi.OpenAPISpec)
}

func (s *Server) exchangeNodeReady(ctx context.Context) bool {
	if !s.Blockchain.IsOperational() {
		return false
	}
	if s.ConsensusClient == nil {
		return true
	}
	readyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.ConsensusClient.Ready(readyCtx) == nil
}

func (s *Server) exchangeFinalityModel() string {
	if s.ConsensusClient != nil || s.ConsensusMode == "cometbft" {
		return "cometbft_commit"
	}
	return "legacy_confirmations"
}

func (s *Server) exchangeEvent(receipt *storage.TransactionReceipt, chainHeight int64) (exchangeapi.AssetEvent, bool) {
	if receipt == nil || receipt.Transaction == nil {
		return exchangeapi.AssetEvent{}, false
	}
	tx := receipt.Transaction
	asset := nativeExchangeAsset()
	kind := "native_transfer"
	switch {
	case tx.IsTokenCreate():
		kind = "token_create"
		asset = exchangeapi.Asset{
			Type:             "token",
			ID:               tx.TokenID,
			Name:             tx.TokenName,
			Symbol:           tx.TokenSymbol,
			Decimals:         tx.TokenDecimals,
			TotalSupplyUnits: tx.AmountUnits,
		}
	case tx.IsTokenTransfer():
		kind = "token_transfer"
		token, ok := s.Blockchain.GetToken(tx.TokenID)
		if !ok {
			return exchangeapi.AssetEvent{}, false
		}
		asset = tokenExchangeAsset(token)
	case tx.From == "SYSTEM":
		kind = "genesis_allocation"
	}

	confirmations := chainHeight - receipt.BlockIndex + 1
	if confirmations < 0 {
		confirmations = 0
	}
	return exchangeapi.AssetEvent{
		Cursor:                receipt.Cursor,
		ID:                    receipt.ID,
		Kind:                  kind,
		NetworkID:             receipt.NetworkID,
		BlockHeight:           receipt.BlockIndex,
		BlockHash:             receipt.BlockHash,
		BlockTimestamp:        receipt.BlockTimestamp,
		TransactionIndex:      receipt.TransactionIndex,
		ConfirmedAt:           receipt.ConfirmedAt,
		Confirmations:         confirmations,
		RequiredConfirmations: s.RequiredConfirmations,
		Final:                 s.RequiredConfirmations <= 0 || confirmations >= s.RequiredConfirmations,
		Asset:                 asset,
		Transaction:           ledgerExchangeTransaction(tx),
	}, true
}

func nativeExchangeAsset() exchangeapi.Asset {
	return exchangeapi.Asset{
		Type:             "native",
		ID:               exchangeapi.NativeAssetID,
		Name:             "The Extensible Open Network",
		Symbol:           exchangeapi.NativeAssetSymbol,
		Decimals:         exchangeapi.NativeDecimals,
		TotalSupplyUnits: transaction.InitialSupplyUnitsString,
	}
}

func tokenExchangeAsset(token blockchain.TokenDefinition) exchangeapi.Asset {
	return exchangeapi.Asset{
		Type:             "token",
		ID:               token.ID,
		Name:             token.Name,
		Symbol:           token.Symbol,
		Decimals:         token.Decimals,
		TotalSupplyUnits: token.TotalSupplyUnits,
	}
}

func ledgerExchangeTransaction(tx *transaction.Transaction) exchangeapi.LedgerTransaction {
	if tx == nil {
		return exchangeapi.LedgerTransaction{}
	}
	feeUnits := tx.FeeUnits
	if feeUnits == "" {
		feeUnits = "0"
	}
	result := exchangeapi.LedgerTransaction{
		ID:                    tx.ID,
		Type:                  tx.Type,
		NetworkID:             tx.NetworkID,
		From:                  tx.From,
		To:                    tx.To,
		AmountUnits:           tx.AmountUnits,
		FeeUnits:              feeUnits,
		Nonce:                 tx.Nonce,
		Timestamp:             strconv.FormatInt(tx.Timestamp, 10),
		Signature:             tx.Signature,
		Memo:                  tx.Memo,
		TokenID:               tx.TokenID,
		TokenName:             tx.TokenName,
		TokenSymbol:           tx.TokenSymbol,
		TokenCreationFeeUnits: tx.TokenCreationFeeUnits,
	}
	if tx.IsTokenCreate() {
		decimals := tx.TokenDecimals
		result.TokenDecimals = &decimals
	}
	return result
}

func exchangeMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	writeExchangeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method is not allowed")
	return false
}

func writeExchangeError(w http.ResponseWriter, status int, code string, message string) {
	writeExchangeJSON(w, status, exchangeapi.ErrorResponse{
		Error: exchangeapi.Error{Code: code, Message: message},
	})
}

func writeExchangeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func exchangeLimit(r *http.Request) (int, error) {
	value := strings.TrimSpace(r.URL.Query().Get("limit"))
	if value == "" {
		return 100, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("limit must be an integer between 1 and 1000")
	}
	return limit, nil
}

func parseExchangeTimestamp(value string) (int64, error) {
	if value == "" || (len(value) > 1 && value[0] == '0') {
		return 0, fmt.Errorf("timestamp must be a canonical positive integer string")
	}
	timestamp, err := strconv.ParseInt(value, 10, 64)
	if err != nil || timestamp < 1 {
		return 0, fmt.Errorf("timestamp must be a canonical positive integer string")
	}
	if strconv.FormatInt(timestamp, 10) != value {
		return 0, fmt.Errorf("timestamp must be a canonical positive integer string")
	}
	return timestamp, nil
}
