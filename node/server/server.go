package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"teon.network/blockchain"
	"teon.network/buildinfo"
	"teon.network/config"
	"teon.network/network"
	"teon.network/storage"
	"teon.network/transaction"
	"teon.network/wallet"
)

// Server структура HTTP сервера
type Server struct {
	Port                  string
	Blockchain            *blockchain.Blockchain
	Network               *network.Network
	Node                  *network.Node
	WalletMgr             *wallet.WalletManager
	Storage               *storage.BlockchainStorage
	TxArchive             *storage.TransactionArchive
	PeerStore             *storage.PeerStore
	NodeSecret            string
	AdminToken            string
	RequiredConfirmations int64
	MaxRequestBytes       int64
	RateLimitPerMinute    int
	CORSOrigins           []string
	BindAddress           string
	WebDir                string
	TrustProxy            bool
	BlockProducer         bool
	BlockInterval         time.Duration
	ConsensusMode         string
	ConsensusClient       ConsensusClient
	ServeWeb              bool
	rateLimiter           *RateLimiter
}

// ConsensusClient submits signed transactions to an external consensus engine.
type ConsensusClient interface {
	SubmitTransaction(context.Context, *transaction.Transaction) (string, error)
	SubmitGenesisClaim(context.Context, *transaction.Transaction) (string, error)
	CommittedHeight(context.Context, string) (int64, error)
}

// NewServer создает новый сервер
func NewServer(port string, bc *blockchain.Blockchain, net *network.Network) *Server {
	return &Server{
		Port:                  port,
		Blockchain:            bc,
		Network:               net,
		WalletMgr:             wallet.NewWalletManager(),
		RequiredConfirmations: 6,
		MaxRequestBytes:       1 << 20,
		RateLimitPerMinute:    600,
		CORSOrigins:           config.CORSOrigins(),
		BindAddress:           config.BindAddress(),
		WebDir:                config.WebDir(),
		TrustProxy:            config.TrustProxy(),
		BlockProducer:         config.BlockProducer(),
		BlockInterval:         time.Duration(config.BlockInterval()) * time.Second,
		ConsensusMode:         config.ConsensusMode(),
		ServeWeb:              config.ServeWeb(),
	}
}

// Response структура для API отправок
type Response struct {
	Success bool        `json:"success"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

type peerRequest struct {
	Address string `json:"address"`
}

type rateLimitBucket struct {
	WindowStart time.Time
	Count       int
}

// RateLimiter is a small per-client fixed-window limiter for the HTTP API.
type RateLimiter struct {
	Limit       int
	Window      time.Duration
	MaxBuckets  int
	Buckets     map[string]rateLimitBucket
	LastCleanup time.Time
	Mutex       sync.Mutex
}

func NewRateLimiter(limit int) *RateLimiter {
	return &RateLimiter{
		Limit:      limit,
		Window:     time.Minute,
		MaxBuckets: 10000,
		Buckets:    make(map[string]rateLimitBucket),
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	if rl == nil || rl.Limit <= 0 {
		return true
	}
	now := time.Now()

	rl.Mutex.Lock()
	defer rl.Mutex.Unlock()

	if rl.LastCleanup.IsZero() || now.Sub(rl.LastCleanup) >= rl.Window {
		for bucketKey, bucket := range rl.Buckets {
			if now.Sub(bucket.WindowStart) >= rl.Window {
				delete(rl.Buckets, bucketKey)
			}
		}
		rl.LastCleanup = now
	}
	if _, exists := rl.Buckets[key]; !exists && rl.MaxBuckets > 0 && len(rl.Buckets) >= rl.MaxBuckets {
		return false
	}

	bucket := rl.Buckets[key]
	if bucket.WindowStart.IsZero() || now.Sub(bucket.WindowStart) >= rl.Window {
		rl.Buckets[key] = rateLimitBucket{WindowStart: now, Count: 1}
		return true
	}
	if bucket.Count >= rl.Limit {
		return false
	}
	bucket.Count++
	rl.Buckets[key] = bucket
	return true
}

// HandleLive returns a lightweight liveness response.
func (s *Server) HandleLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Message: "alive"})
}

// Check the local consensus engine, not the age of the tip: an idle network
// may legitimately produce no blocks. This is not a quorum liveness proof.
func (s *Server) consensusReadiness(ctx context.Context) string {
	if s.ConsensusClient == nil {
		if s.ConsensusMode == config.ConsensusModeCometBFT {
			return "consensus client unavailable"
		}
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// ABCI commit and the RPC height update may straddle a sample.
	for attempt := 0; attempt < 2; attempt++ {
		before := s.Blockchain.GetLatestIndex()
		height, err := s.ConsensusClient.CommittedHeight(ctx, s.Blockchain.NetworkID)
		if err != nil {
			return "consensus unavailable, syncing or on a different network"
		}
		if height >= before && height <= s.Blockchain.GetLatestIndex() {
			return ""
		}
		if attempt == 0 {
			select {
			case <-ctx.Done():
				return "consensus check timed out"
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	return "consensus and application heights differ"
}

// HandleReady returns readiness details for load balancers and monitoring.
func (s *Server) HandleReady(w http.ResponseWriter, r *http.Request) {
	isValid := s.Blockchain.IsOperational()
	consensusError := "invalid application state"
	if isValid {
		consensusError = s.consensusReadiness(r.Context())
	}
	consensusReady := consensusError == ""
	isReady := isValid && consensusReady
	status := http.StatusOK
	message := "ready"
	if !isReady {
		status = http.StatusServiceUnavailable
		message = "not ready"
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(Response{
		Success: isReady,
		Message: message,
		Data: map[string]interface{}{
			"network_id":      s.Blockchain.NetworkID,
			"height":          s.Blockchain.GetLatestIndex(),
			"is_valid":        isValid,
			"consensus_ready": consensusReady,
			"consensus_error": consensusError,
		},
	})
}

// HandleGetBalance возвращает баланс адреса
func (s *Server) HandleGetBalance(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, address) {
		writeError(w, "valid address parameter required", http.StatusBadRequest)
		return
	}

	balance := s.Blockchain.GetBalance(address)
	balanceUnits := s.Blockchain.GetBalanceUnits(address)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"address":                 address,
			"balance":                 balance,
			"balance_units":           balanceUnits,
			"available_balance":       s.Blockchain.GetAvailableBalance(address),
			"available_balance_units": s.Blockchain.GetAvailableBalanceUnits(address),
		},
	})
}

// HandleGetNonce returns the next nonce for an address.
func (s *Server) HandleGetNonce(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, address) {
		writeError(w, "valid address parameter required", http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"address":    address,
			"next_nonce": s.Blockchain.GetNextNonce(address),
		},
	})
}

// HandleSendTransaction отправляет транзакцию
func (s *Server) HandleSendTransaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	var txRequest transaction.Transaction

	if err := s.decodeJSON(w, r, &txRequest); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	tx := &txRequest

	if s.ConsensusClient != nil {
		consensusHash, err := s.ConsensusClient.SubmitTransaction(r.Context(), tx)
		if err != nil {
			writeError(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Transaction accepted by consensus",
			Data: map[string]interface{}{
				"transaction_id": tx.ID,
				"consensus_hash": consensusHash,
				"from":           tx.From,
				"to":             tx.To,
				"amount":         tx.Amount,
				"amount_units":   tx.AmountUnits,
				"fee":            tx.Fee,
				"fee_units":      tx.FeeUnits,
			},
		})
		return
	}

	if s.Blockchain.AddTransaction(tx) {
		if s.Node != nil {
			s.Node.BroadcastTransaction(tx)
		}
		s.saveBlockchain()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Transaction sent",
			Data: map[string]interface{}{
				"transaction_id": tx.ID,
				"from":           tx.From,
				"to":             tx.To,
				"amount":         tx.Amount,
				"amount_units":   tx.AmountUnits,
				"fee":            tx.Fee,
				"fee_units":      tx.FeeUnits,
			},
		})
	} else {
		http.Error(w, "Failed to add transaction", http.StatusBadRequest)
	}
}

// HandleCreateToken queues a signed fixed-supply token creation transaction.
func (s *Server) HandleCreateToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	var tx transaction.Transaction
	if err := s.decodeJSON(w, r, &tx); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !tx.IsTokenCreate() {
		http.Error(w, "token_create transaction required", http.StatusBadRequest)
		return
	}

	if s.ConsensusClient != nil {
		consensusHash, err := s.ConsensusClient.SubmitTransaction(r.Context(), &tx)
		if err != nil {
			writeError(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Token creation accepted by consensus",
			Data: map[string]interface{}{
				"transaction_id":     tx.ID,
				"consensus_hash":     consensusHash,
				"token_id":           tx.TokenID,
				"name":               tx.TokenName,
				"symbol":             tx.TokenSymbol,
				"decimals":           tx.TokenDecimals,
				"total_supply_units": tx.AmountUnits,
				"creator":            tx.From,
				"creation_fee":       tx.TokenCreationFee,
				"creation_fee_units": tx.TokenCreationFeeUnits,
				"fee_vault":          blockchain.TokenCreationFeeVaultAddress,
			},
		})
		return
	}

	if !s.Blockchain.AddTransaction(&tx) {
		http.Error(w, "Failed to add token creation transaction", http.StatusBadRequest)
		return
	}
	if s.Node != nil {
		s.Node.BroadcastTransaction(&tx)
	}
	s.saveBlockchain()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Token creation transaction accepted",
		Data: map[string]interface{}{
			"transaction_id":     tx.ID,
			"token_id":           tx.TokenID,
			"name":               tx.TokenName,
			"symbol":             tx.TokenSymbol,
			"decimals":           tx.TokenDecimals,
			"total_supply_units": tx.AmountUnits,
			"creator":            tx.From,
			"creation_fee":       tx.TokenCreationFee,
			"creation_fee_units": tx.TokenCreationFeeUnits,
			"fee_vault":          blockchain.TokenCreationFeeVaultAddress,
		},
	})
}

// HandleTransferToken queues a signed custom token transfer.
func (s *Server) HandleTransferToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	var tx transaction.Transaction
	if err := s.decodeJSON(w, r, &tx); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !tx.IsTokenTransfer() {
		http.Error(w, "token_transfer transaction required", http.StatusBadRequest)
		return
	}

	if s.ConsensusClient != nil {
		consensusHash, err := s.ConsensusClient.SubmitTransaction(r.Context(), &tx)
		if err != nil {
			writeError(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Token transfer accepted by consensus",
			Data: map[string]interface{}{
				"transaction_id": tx.ID,
				"consensus_hash": consensusHash,
				"token_id":       tx.TokenID,
				"from":           tx.From,
				"to":             tx.To,
				"amount_units":   tx.AmountUnits,
			},
		})
		return
	}

	if !s.Blockchain.AddTransaction(&tx) {
		http.Error(w, "Failed to add token transfer transaction", http.StatusBadRequest)
		return
	}
	if s.Node != nil {
		s.Node.BroadcastTransaction(&tx)
	}
	s.saveBlockchain()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Token transfer transaction accepted",
		Data: map[string]interface{}{
			"transaction_id": tx.ID,
			"token_id":       tx.TokenID,
			"from":           tx.From,
			"to":             tx.To,
			"amount_units":   tx.AmountUnits,
		},
	})
}

// HandleListTokens returns custom tokens known by this node.
func (s *Server) HandleListTokens(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"tokens": s.Blockchain.ListTokens(),
		},
	})
}

// HandleGetToken returns token metadata by id.
func (s *Server) HandleGetToken(w http.ResponseWriter, r *http.Request) {
	tokenID := r.URL.Query().Get("token_id")
	if !transaction.IsTokenID(tokenID) {
		writeError(w, "valid token_id parameter required", http.StatusBadRequest)
		return
	}
	token, ok := s.Blockchain.GetToken(tokenID)
	if !ok {
		http.Error(w, "token not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Data: token})
}

// HandleGetTokenBalance returns token balance for an address.
func (s *Server) HandleGetTokenBalance(w http.ResponseWriter, r *http.Request) {
	tokenID := r.URL.Query().Get("token_id")
	address := r.URL.Query().Get("address")
	if !transaction.IsTokenID(tokenID) || !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, address) {
		writeError(w, "valid token_id and address parameters required", http.StatusBadRequest)
		return
	}
	if _, ok := s.Blockchain.GetToken(tokenID); !ok {
		http.Error(w, "token not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"token_id":      tokenID,
			"address":       address,
			"balance_units": s.Blockchain.GetTokenBalanceUnits(tokenID, address),
		},
	})
}

// HandleMineBlock майнит новый блок
func (s *Server) HandleMineBlock(w http.ResponseWriter, r *http.Request) {
	if s.ConsensusClient != nil {
		writeError(w, "manual block creation is disabled under quorum consensus", http.StatusConflict)
		return
	}
	if !s.requireAdminAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	minerAddress := r.URL.Query().Get("minerAddress")
	if !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, minerAddress) {
		writeError(w, "valid minerAddress parameter required", http.StatusBadRequest)
		return
	}

	minedBlock := s.Blockchain.MinePendingTransactions(minerAddress)
	s.archiveBlock(minedBlock)
	s.saveBlockchain()

	if s.Node != nil {
		s.Node.BroadcastBlock(minedBlock)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Block mined successfully",
		Data:    minedBlock,
	})
}

// HandleGetPeers returns known peer nodes.
func (s *Server) HandleGetPeers(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}

	peers := []string{}
	nodeID := ""
	nodeAddress := ""
	if s.Node != nil {
		peers = s.Node.GetPeers()
		nodeID = s.Node.ID
		nodeAddress = s.Node.Address
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"node_id":    nodeID,
			"address":    nodeAddress,
			"peers":      peers,
			"peer_count": len(peers),
		},
	})
}

// HandleAddPeer registers a remote peer.
func (s *Server) HandleAddPeer(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	var req peerRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	normalizedPeer, err := network.NormalizePeerURL(req.Address)
	if err != nil {
		writeError(w, "valid peer root URL required", http.StatusBadRequest)
		return
	}

	if s.Node != nil {
		if s.Node.AddPeer(normalizedPeer) {
			s.savePeers()
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Message: "Peer added"})
}

// HandleReceivePeerTransaction receives a signed transaction from another node.
func (s *Server) HandleReceivePeerTransaction(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	s.addPeerFromHeaders(r)

	var tx transaction.Transaction
	if err := s.decodeJSON(w, r, &tx); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if !s.Blockchain.AddTransaction(&tx) {
		http.Error(w, "Transaction rejected", http.StatusBadRequest)
		return
	}

	s.saveBlockchain()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Message: "Transaction accepted"})
}

// HandleReceivePeerBlock receives a mined block from another node.
func (s *Server) HandleReceivePeerBlock(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	s.addPeerFromHeaders(r)

	var block blockchain.Block
	if err := s.decodeJSON(w, r, &block); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if !s.Blockchain.AddBlock(&block) {
		if peer := r.Header.Get("X-TEON-Node-Address"); peer != "" {
			s.SyncFromPeer(peer)
		}
		http.Error(w, "Block rejected", http.StatusBadRequest)
		return
	}

	s.archiveBlock(&block)
	s.saveBlockchain()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{Success: true, Message: "Block accepted"})
}

// HandleExportState exposes node state to authenticated peers for sync.
func (s *Server) HandleExportState(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.Blockchain.ExportState())
}

// HandleSyncFromPeer syncs this node from a selected peer.
func (s *Server) HandleSyncFromPeer(w http.ResponseWriter, r *http.Request) {
	if !s.requireNodeAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	peer := r.URL.Query().Get("peer")
	if peer == "" {
		var req peerRequest
		if err := s.decodeJSON(w, r, &req); err != nil {
			writeError(w, "peer required", http.StatusBadRequest)
			return
		}
		peer = req.Address
	}
	normalizedPeer, err := network.NormalizePeerURL(peer)
	if err != nil {
		writeError(w, "valid peer root URL required", http.StatusBadRequest)
		return
	}

	updated := s.SyncFromPeer(normalizedPeer)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Sync completed",
		Data: map[string]interface{}{
			"peer":    normalizedPeer,
			"updated": updated,
		},
	})
}

// HandleGetTransactionStatus returns exchange-friendly status and confirmations for a transaction.
func (s *Server) HandleGetTransactionStatus(w http.ResponseWriter, r *http.Request) {
	txID := r.URL.Query().Get("id")
	if !transaction.IsTokenID(txID) {
		writeError(w, "valid id parameter required", http.StatusBadRequest)
		return
	}

	status := s.Blockchain.GetTransactionStatus(txID, s.RequiredConfirmations)
	if !status.Found {
		if archivedStatus, ok := s.transactionStatusFromArchive(txID); ok {
			status = archivedStatus
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data:    status,
	})
}

// HandleGetBlock returns a block by logical index.
func (s *Server) HandleGetBlock(w http.ResponseWriter, r *http.Request) {
	indexStr := r.URL.Query().Get("index")
	if indexStr == "" {
		http.Error(w, "index parameter required", http.StatusBadRequest)
		return
	}

	index, err := strconv.ParseInt(indexStr, 10, 64)
	if err != nil {
		http.Error(w, "invalid index", http.StatusBadRequest)
		return
	}

	block := s.Blockchain.GetBlockByIndex(index)
	if block == nil {
		http.Error(w, "block not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data:    block,
	})
}

// HandleGetBlockchain возвращает информацию о блокчейне
func (s *Server) HandleGetBlockchain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"length":                     s.Blockchain.GetChainLength(),
			"height":                     s.Blockchain.GetLatestIndex(),
			"network_id":                 s.Blockchain.NetworkID,
			"consensus_mode":             s.consensusModeLabel(),
			"exchange_ready":             false,
			"difficulty":                 s.Blockchain.Difficulty,
			"transaction_fee":            0,
			"token_creation_fee":         s.Blockchain.GetNextTokenCreationFee(),
			"token_creation_fee_units":   s.Blockchain.GetNextTokenCreationFeeUnits(),
			"token_creation_fee_vault":   blockchain.TokenCreationFeeVaultAddress,
			"token_creation_fee_base":    blockchain.TokenCreationFeeBaseTEON,
			"token_creation_fee_step":    blockchain.TokenCreationFeeStepTEON,
			"token_creation_fee_max":     blockchain.TokenCreationFeeMaxTEON,
			"mining_reward":              s.Blockchain.MiningReward,
			"initial_supply":             transaction.InitialSupplyTEON,
			"initial_supply_units":       transaction.InitialSupplyUnitsString,
			"initial_supply_available":   s.Blockchain.InitialSupplyAvailable(),
			"required_confirmations":     s.RequiredConfirmations,
			"rate_limit_per_minute":      s.RateLimitPerMinute,
			"max_blocks_in_memory":       s.Blockchain.MaxBlocksInMemory,
			"max_chain_bytes":            s.Blockchain.MaxChainBytes,
			"checkpoint_keep_blocks":     s.Blockchain.CheckpointKeepBlocks,
			"max_pending_transactions":   s.Blockchain.MaxPendingTx,
			"max_transactions_per_block": s.Blockchain.MaxTransactionsPerBlock,
			"pending_transactions":       s.Blockchain.GetPendingTransactionCount(),
			"state_accounts":             s.Blockchain.GetStateAccountCount(),
			"token_balance_entries":      s.Blockchain.GetTokenBalanceEntryCount(),
			"tokens":                     len(s.Blockchain.ListTokens()),
			"max_native_accounts":        blockchain.MaxNativeBalanceAccounts,
			"max_nonce_accounts":         blockchain.MaxNonceAccounts,
			"max_token_definitions":      blockchain.MaxTokenDefinitions,
			"max_token_balance_entries":  blockchain.MaxTokenBalanceEntries,
			"is_valid":                   s.Blockchain.IsOperational(),
		},
	})
}

// HandleGetTransactionHistory возвращает историю транзакций
func (s *Server) HandleGetTransactionHistory(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, address) {
		writeError(w, "valid address parameter required", http.StatusBadRequest)
		return
	}

	limit := limitFromRequest(r, 100, 1000)
	history := s.Blockchain.GetTransactionHistory(address)
	if s.TxArchive != nil {
		if receipts, err := s.TxArchive.GetAddressReceipts(address, limit); err == nil {
			history = make([]*transaction.Transaction, 0, len(receipts))
			for _, receipt := range receipts {
				if receipt.Transaction != nil {
					history = append(history, receipt.Transaction)
				}
			}
		} else {
			fmt.Printf("Warning: could not read transaction archive: %v\n", err)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data:    history,
	})
}

// HandleGetTransactionReceipts returns exchange-friendly history with block metadata.
func (s *Server) HandleGetTransactionReceipts(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if !transaction.IsAddressForNetwork(s.Blockchain.NetworkID, address) {
		writeError(w, "valid address parameter required", http.StatusBadRequest)
		return
	}

	limit := limitFromRequest(r, 100, 1000)
	receipts := []*storage.TransactionReceipt{}
	if s.TxArchive != nil {
		var err error
		receipts, err = s.TxArchive.GetAddressReceipts(address, limit)
		if err != nil {
			http.Error(w, "failed to read transaction archive", http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"address":  address,
			"limit":    limit,
			"receipts": receipts,
		},
	})
}

// HandleCreateWallet создает новый кошелек
func (s *Server) HandleCreateWallet(w http.ResponseWriter, r *http.Request) {
	if s.Blockchain.NetworkID == transaction.HybridTestNetwork {
		writeError(w, "use teonctl create-wallet --hybrid-test offline", http.StatusForbidden)
		return
	}
	if !s.requireAdminAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST method allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Name == "" {
		req.Name = "Default Wallet"
	}

	newWallet, err := wallet.CreateWallet(req.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	walletPath, err := newWallet.ExportToProjectWalletDir()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	initialSupplyAssigned := false
	if s.ConsensusClient == nil {
		if genesisBlock, assigned := s.Blockchain.AssignInitialSupply(newWallet.PublicKey); assigned {
			initialSupplyAssigned = true
			s.archiveBlock(genesisBlock)
			s.saveBlockchain()
		}
	}

	response := map[string]interface{}{
		"address":                 newWallet.PublicKey[:32] + "...",
		"full_address":            newWallet.PublicKey,
		"balance":                 s.Blockchain.GetBalance(newWallet.PublicKey),
		"balance_units":           s.Blockchain.GetBalanceUnits(newWallet.PublicKey),
		"initial_supply_assigned": initialSupplyAssigned,
		"name":                    newWallet.Name,
		"wallet_file":             walletPath,
		"warning":                 "SAVE YOUR PRIVATE KEY! It's the only way to recover your wallet",
	}

	http.SetCookie(w, &http.Cookie{
		Name:  "wallet_public_key",
		Value: newWallet.PublicKey,
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Wallet created successfully",
		Data:    response,
	})
}

// HandleClaimInitialSupply assigns the fixed genesis supply to a key owner once.
func (s *Server) HandleClaimInitialSupply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, "only POST method allowed", http.StatusMethodNotAllowed)
		return
	}
	if config.ProductionMode() && !s.requireAdminAuth(w, r) {
		return
	}

	var proof transaction.Transaction
	if err := s.decodeJSON(w, r, &proof); err != nil {
		writeError(w, "invalid signed ownership proof", http.StatusBadRequest)
		return
	}
	amount, amountOK := proof.AmountInUnits()
	if !proof.IsValid() ||
		!proof.IsTEONTransfer() ||
		proof.NetworkID != s.Blockchain.NetworkID ||
		proof.From != proof.To ||
		proof.Nonce != 1 ||
		!amountOK ||
		amount.String() != "1" {
		writeError(w, "invalid signed ownership proof", http.StatusBadRequest)
		return
	}

	if s.ConsensusClient != nil {
		consensusHash, err := s.ConsensusClient.SubmitGenesisClaim(r.Context(), &proof)
		if err != nil {
			writeError(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Success: true,
			Message: "Initial supply claim accepted by consensus",
			Data: map[string]interface{}{
				"address":        proof.From,
				"transaction_id": proof.ID,
				"consensus_hash": consensusHash,
				"balance_units":  transaction.InitialSupplyUnitsString,
			},
		})
		return
	}

	genesisBlock, assigned := s.Blockchain.AssignInitialSupply(proof.From)
	if !assigned {
		writeError(w, "initial supply has already been assigned", http.StatusConflict)
		return
	}
	s.archiveBlock(genesisBlock)
	s.saveBlockchain()
	if s.Node != nil {
		s.Node.BroadcastBlock(genesisBlock)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Response{
		Success: true,
		Message: "Initial supply assigned",
		Data: map[string]interface{}{
			"address":       proof.From,
			"balance_units": transaction.InitialSupplyUnitsString,
		},
	})
}

// HandleGetStatus возвращает статус сервера
func (s *Server) HandleGetStatus(w http.ResponseWriter, r *http.Request) {
	var validatorCount *int
	if counter, ok := s.ConsensusClient.(interface {
		ValidatorCount(context.Context) (int, error)
	}); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if count, err := counter.ValidatorCount(ctx); err == nil {
			validatorCount = &count
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Response{
		Success: true,
		Data: map[string]interface{}{
			"server":                     "TEON Network Node",
			"version":                    buildinfo.Version,
			"status":                     "running",
			"production_mode":            config.ProductionMode(),
			"network_id":                 s.Blockchain.NetworkID,
			"hybrid_test_signatures":     s.Blockchain.NetworkID == transaction.HybridTestNetwork,
			"post_quantum_consensus":     false,
			"consensus_mode":             s.consensusModeLabel(),
			"validator_count":            validatorCount,
			"exchange_ready":             false,
			"height":                     s.Blockchain.GetLatestIndex(),
			"transaction_fee":            0,
			"token_creation_fee":         s.Blockchain.GetNextTokenCreationFee(),
			"token_creation_fee_units":   s.Blockchain.GetNextTokenCreationFeeUnits(),
			"token_creation_fee_vault":   blockchain.TokenCreationFeeVaultAddress,
			"token_creation_fee_base":    blockchain.TokenCreationFeeBaseTEON,
			"token_creation_fee_step":    blockchain.TokenCreationFeeStepTEON,
			"token_creation_fee_max":     blockchain.TokenCreationFeeMaxTEON,
			"mining_reward":              s.Blockchain.MiningReward,
			"initial_supply":             transaction.InitialSupplyTEON,
			"initial_supply_units":       transaction.InitialSupplyUnitsString,
			"initial_supply_available":   s.Blockchain.InitialSupplyAvailable(),
			"required_confirmations":     s.RequiredConfirmations,
			"max_blocks_in_memory":       s.Blockchain.MaxBlocksInMemory,
			"max_chain_bytes":            s.Blockchain.MaxChainBytes,
			"checkpoint_keep_blocks":     s.Blockchain.CheckpointKeepBlocks,
			"max_pending_transactions":   s.Blockchain.MaxPendingTx,
			"max_transactions_per_block": s.Blockchain.MaxTransactionsPerBlock,
			"pending_transactions":       s.Blockchain.GetPendingTransactionCount(),
			"state_accounts":             s.Blockchain.GetStateAccountCount(),
			"token_balance_entries":      s.Blockchain.GetTokenBalanceEntryCount(),
			"tokens":                     len(s.Blockchain.ListTokens()),
			"max_native_accounts":        blockchain.MaxNativeBalanceAccounts,
			"max_nonce_accounts":         blockchain.MaxNonceAccounts,
			"max_token_definitions":      blockchain.MaxTokenDefinitions,
			"max_token_balance_entries":  blockchain.MaxTokenBalanceEntries,
			"automatic_blocks":           s.BlockProducer,
			"block_interval_seconds":     int64(s.BlockInterval / time.Second),
		},
	})
}

func (s *Server) consensusModeLabel() string {
	if s.ConsensusClient != nil || s.ConsensusMode == config.ConsensusModeCometBFT {
		return "cometbft-abci"
	}
	return "experimental-shared-secret-pow"
}

func (s *Server) saveBlockchain() {
	if s.Storage == nil {
		return
	}
	if err := s.Storage.SaveBlockchain(s.Blockchain); err != nil {
		fmt.Printf("Warning: could not save blockchain: %v\n", err)
	}
}

func (s *Server) savePeers() {
	if s.PeerStore == nil || s.Node == nil {
		return
	}
	if err := s.PeerStore.SavePeers(s.Node.GetPeers()); err != nil {
		fmt.Printf("Warning: could not save peers: %v\n", err)
	}
}

func (s *Server) archiveBlock(block *blockchain.Block) {
	if s.TxArchive == nil || block == nil {
		return
	}
	if err := s.TxArchive.ArchiveBlock(block); err != nil {
		fmt.Printf("Warning: could not archive block %d transactions: %v\n", block.Index, err)
	}
}

func (s *Server) transactionStatusFromArchive(txID string) (blockchain.TransactionStatus, bool) {
	if s.TxArchive == nil {
		return blockchain.TransactionStatus{}, false
	}
	receipt, found, err := s.TxArchive.GetReceipt(txID)
	if err != nil {
		fmt.Printf("Warning: could not read transaction receipt %s: %v\n", txID, err)
		return blockchain.TransactionStatus{}, false
	}
	if !found {
		return blockchain.TransactionStatus{}, false
	}

	confirmations := s.Blockchain.GetLatestIndex() - receipt.BlockIndex + 1
	if confirmations < 0 {
		confirmations = 0
	}
	return blockchain.TransactionStatus{
		ID:                    txID,
		Status:                "confirmed",
		Found:                 true,
		Confirmed:             true,
		Final:                 s.RequiredConfirmations <= 0 || confirmations >= s.RequiredConfirmations,
		Confirmations:         confirmations,
		RequiredConfirmations: s.RequiredConfirmations,
		BlockIndex:            receipt.BlockIndex,
		BlockHash:             receipt.BlockHash,
		Transaction:           receipt.Transaction,
	}, true
}

func limitFromRequest(r *http.Request, fallback int, max int) int {
	limit := fallback
	if value := r.URL.Query().Get("limit"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if max > 0 && limit > max {
		return max
	}
	return limit
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, destination interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("request body must contain one JSON value")
	}
	return nil
}

func writeError(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Response{Success: false, Message: message})
}

func (s *Server) withRateLimit(next http.Handler) http.Handler {
	if s.RateLimitPerMinute <= 0 {
		return next
	}
	if s.rateLimiter == nil || s.rateLimiter.Limit != s.RateLimitPerMinute {
		s.rateLimiter = NewRateLimiter(s.RateLimitPerMinute)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/health/") {
			next.ServeHTTP(w, r)
			return
		}
		if !s.rateLimiter.Allow(s.clientKey(r)) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			json.NewEncoder(w).Encode(Response{
				Success: false,
				Message: "rate limit exceeded",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := s.allowedCORSOrigin(r.Header.Get("Origin")); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			if origin != "*" {
				w.Header().Add("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-TEON-Admin-Token, X-TEON-Node-Secret")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowedCORSOrigin(origin string) string {
	origins := s.CORSOrigins
	if len(origins) == 0 {
		return ""
	}
	for _, allowed := range origins {
		allowed = strings.TrimSpace(allowed)
		switch {
		case allowed == "*":
			return "*"
		case origin != "" && allowed == origin:
			return origin
		case origin == "null" && allowed == "null":
			return "null"
		}
	}
	return ""
}

func (s *Server) clientKey(r *http.Request) string {
	if s.TrustProxy {
		forwardedFor := r.Header.Get("X-Forwarded-For")
		parts := strings.Split(forwardedFor, ",")
		if key := strings.TrimSpace(parts[0]); key != "" {
			return key
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		next.ServeHTTP(w, r)
	})
}

// SyncFromPeer imports a newer valid chain from a peer.
func (s *Server) SyncFromPeer(peer string) bool {
	if s.Node == nil {
		return false
	}
	normalizedPeer, err := network.NormalizePeerURL(peer)
	if err != nil {
		fmt.Printf("Could not sync from invalid peer URL: %v\n", err)
		return false
	}
	peer = normalizedPeer

	req, err := http.NewRequest(http.MethodGet, peer+"/api/network/state", nil)
	if err != nil {
		fmt.Printf("Could not create sync request: %v\n", err)
		return false
	}
	s.addNodeHeaders(req)

	resp, err := s.Node.HTTPClient.Do(req)
	if err != nil {
		fmt.Printf("Could not sync from %s: %v\n", peer, err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		fmt.Printf("Peer sync from %s returned %s\n", peer, resp.Status)
		return false
	}

	maxSnapshotBytes := s.Blockchain.MaxChainBytes + 16*1024*1024
	if maxSnapshotBytes <= 0 || maxSnapshotBytes > 256*1024*1024 {
		maxSnapshotBytes = 256 * 1024 * 1024
	}
	limited := &io.LimitedReader{R: resp.Body, N: maxSnapshotBytes + 1}
	data, err := io.ReadAll(limited)
	if err != nil || int64(len(data)) > maxSnapshotBytes {
		fmt.Printf("Peer state from %s exceeded the allowed size\n", peer)
		return false
	}
	var snapshot blockchain.StateSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		fmt.Printf("Could not decode peer state from %s: %v\n", peer, err)
		return false
	}

	if s.Blockchain.ReplaceStateIfNewer(snapshot) {
		if s.TxArchive != nil {
			if err := s.TxArchive.BackfillChain(s.Blockchain.GetChain()); err != nil {
				fmt.Printf("Warning: could not backfill transaction archive after sync: %v\n", err)
			}
		}
		s.saveBlockchain()
		fmt.Printf("Synced blockchain from peer %s\n", peer)
		return true
	}
	return false
}

// RegisterWithPeer adds this node to a peer's peer list.
func (s *Server) RegisterWithPeer(peer string) {
	if s.Node == nil {
		return
	}
	normalizedPeer, err := network.NormalizePeerURL(peer)
	if err != nil {
		fmt.Printf("Could not register with invalid peer URL: %v\n", err)
		return
	}
	peer = normalizedPeer

	payload, _ := json.Marshal(peerRequest{Address: s.Node.Address})
	req, err := http.NewRequest(http.MethodPost, peer+"/api/network/peers", bytes.NewBuffer(payload))
	if err != nil {
		fmt.Printf("Could not create peer registration request: %v\n", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	s.addNodeHeaders(req)

	resp, err := s.Node.HTTPClient.Do(req)
	if err != nil {
		fmt.Printf("Could not register with peer %s: %v\n", peer, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		fmt.Printf("Peer registration with %s returned %s\n", peer, resp.Status)
	}
}

func (s *Server) requireNodeAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.NodeSecret == "" {
		writeError(w, "node authentication is not configured", http.StatusServiceUnavailable)
		return false
	}
	if !constantTimeEqual(r.Header.Get("X-TEON-Node-Secret"), s.NodeSecret) {
		writeError(w, "unauthorized node request", http.StatusUnauthorized)
		return false
	}
	return s.requirePeerConsensus(w, r)
}

func (s *Server) requirePeerConsensus(w http.ResponseWriter, r *http.Request) bool {
	if networkID := r.Header.Get("X-TEON-Network-ID"); networkID != s.Blockchain.NetworkID {
		http.Error(w, "Peer network id mismatch", http.StatusConflict)
		return false
	}
	if maxBlocks := r.Header.Get("X-TEON-Max-Blocks"); maxBlocks != fmt.Sprintf("%d", s.Blockchain.MaxBlocksInMemory) {
		http.Error(w, "Peer max blocks mismatch", http.StatusConflict)
		return false
	}
	if maxBytes := r.Header.Get("X-TEON-Max-Chain-Bytes"); maxBytes != fmt.Sprintf("%d", s.Blockchain.MaxChainBytes) {
		http.Error(w, "Peer max chain bytes mismatch", http.StatusConflict)
		return false
	}
	if keepBlocks := r.Header.Get("X-TEON-Checkpoint-Keep-Blocks"); keepBlocks != fmt.Sprintf("%d", s.Blockchain.CheckpointKeepBlocks) {
		http.Error(w, "Peer checkpoint keep blocks mismatch", http.StatusConflict)
		return false
	}
	if maxTxPerBlock := r.Header.Get("X-TEON-Max-Tx-Per-Block"); maxTxPerBlock != fmt.Sprintf("%d", s.Blockchain.MaxTransactionsPerBlock) {
		http.Error(w, "Peer max tx per block mismatch", http.StatusConflict)
		return false
	}
	nodeID := strings.TrimSpace(r.Header.Get("X-TEON-Node-ID"))
	if nodeID == "" || len(nodeID) > 128 {
		writeError(w, "invalid peer node id", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) requireAdminAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.AdminToken == "" {
		writeError(w, "admin authentication is not configured", http.StatusServiceUnavailable)
		return false
	}
	if !constantTimeEqual(r.Header.Get("X-TEON-Admin-Token"), s.AdminToken) {
		writeError(w, "unauthorized admin request", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) addPeerFromHeaders(r *http.Request) {
	if s.Node == nil {
		return
	}
	if peer := r.Header.Get("X-TEON-Node-Address"); peer != "" {
		if s.Node.AddPeer(peer) {
			s.savePeers()
		}
	}
}

func constantTimeEqual(provided string, expected string) bool {
	if len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (s *Server) addNodeHeaders(req *http.Request) {
	if s.Node == nil {
		return
	}
	req.Header.Set("X-TEON-Node-ID", s.Node.ID)
	req.Header.Set("X-TEON-Node-Address", s.Node.Address)
	req.Header.Set("X-TEON-Network-ID", s.Blockchain.NetworkID)
	req.Header.Set("X-TEON-Max-Blocks", fmt.Sprintf("%d", s.Blockchain.MaxBlocksInMemory))
	req.Header.Set("X-TEON-Max-Chain-Bytes", fmt.Sprintf("%d", s.Blockchain.MaxChainBytes))
	req.Header.Set("X-TEON-Checkpoint-Keep-Blocks", fmt.Sprintf("%d", s.Blockchain.CheckpointKeepBlocks))
	req.Header.Set("X-TEON-Max-Tx-Per-Block", fmt.Sprintf("%d", s.Blockchain.MaxTransactionsPerBlock))
	if s.NodeSecret != "" {
		req.Header.Set("X-TEON-Node-Secret", s.NodeSecret)
	}
}

func (s *Server) HandleWeb(w http.ResponseWriter, r *http.Request) {
	if !s.ServeWeb {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	switch name {
	case "index.html", "app.js", "i18n.js", "styles.css":
	default:
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.WebDir, name)
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	connectSources := "'self' http: https:"
	if config.ProductionMode() {
		connectSources = "'self'"
	}
	w.Header().Set(
		"Content-Security-Policy",
		"default-src 'self'; script-src 'self'; style-src 'self'; connect-src "+connectSources+"; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'",
	)
	http.ServeFile(w, r, path)
}

func (s *Server) startBlockProducer(ctx context.Context) {
	if !s.BlockProducer || s.ConsensusClient != nil {
		return
	}
	interval := s.BlockInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.Blockchain.GetPendingTransactionCount() == 0 {
					continue
				}
				block := s.Blockchain.MinePendingTransactions("AUTO_BLOCK_PRODUCER")
				s.archiveBlock(block)
				s.saveBlockchain()
				if s.Node != nil {
					s.Node.BroadcastBlock(block)
				}
			}
		}
	}()
}

// Start запускает HTTP сервер
func (s *Server) Start() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.HandleGetStatus)
	mux.HandleFunc("/api/validators", s.HandleValidators)
	mux.HandleFunc("/api/validators/admissions", s.HandleValidatorAdmission)
	mux.HandleFunc("/health/live", s.HandleLive)
	mux.HandleFunc("/health/ready", s.HandleReady)
	mux.HandleFunc("/api/wallet/create", s.HandleCreateWallet)
	mux.HandleFunc("/api/genesis/claim", s.HandleClaimInitialSupply)
	mux.HandleFunc("/api/wallet/balance", s.HandleGetBalance)
	mux.HandleFunc("/api/wallet/nonce", s.HandleGetNonce)
	mux.HandleFunc("/api/transaction/send", s.HandleSendTransaction)
	mux.HandleFunc("/api/token/create", s.HandleCreateToken)
	mux.HandleFunc("/api/token/transfer", s.HandleTransferToken)
	mux.HandleFunc("/api/token/list", s.HandleListTokens)
	mux.HandleFunc("/api/token/info", s.HandleGetToken)
	mux.HandleFunc("/api/token/balance", s.HandleGetTokenBalance)
	mux.HandleFunc("/api/transaction/status", s.HandleGetTransactionStatus)
	mux.HandleFunc("/api/transaction/history", s.HandleGetTransactionHistory)
	mux.HandleFunc("/api/transaction/receipts", s.HandleGetTransactionReceipts)
	mux.HandleFunc("/api/blockchain/info", s.HandleGetBlockchain)
	mux.HandleFunc("/api/blockchain/block", s.HandleGetBlock)
	mux.HandleFunc("/exchange/v1/network", s.HandleExchangeNetwork)
	mux.HandleFunc("/exchange/v1/assets", s.HandleExchangeAssets)
	mux.HandleFunc("/exchange/v1/addresses/validate", s.HandleExchangeValidateAddress)
	mux.HandleFunc("/exchange/v1/accounts/", s.HandleExchangeAccount)
	mux.HandleFunc("/exchange/v1/events", s.HandleExchangeEvents)
	mux.HandleFunc("/exchange/v1/transactions/broadcast", s.HandleExchangeBroadcast)
	mux.HandleFunc("/exchange/v1/transactions/", s.HandleExchangeTransaction)
	mux.HandleFunc("/exchange/v1/openapi.yaml", s.HandleExchangeOpenAPI)
	if s.ConsensusClient == nil {
		mux.HandleFunc("/api/blockchain/mine", s.HandleMineBlock)
		mux.HandleFunc("/api/network/peers", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				s.HandleAddPeer(w, r)
				return
			}
			s.HandleGetPeers(w, r)
		})
		mux.HandleFunc("/api/network/transaction", s.HandleReceivePeerTransaction)
		mux.HandleFunc("/api/network/block", s.HandleReceivePeerBlock)
		mux.HandleFunc("/api/network/state", s.HandleExportState)
		mux.HandleFunc("/api/network/sync", s.HandleSyncFromPeer)
	}
	mux.HandleFunc("/", s.HandleWeb)

	bindAddress := strings.TrimSpace(s.BindAddress)
	if bindAddress == "" {
		bindAddress = "127.0.0.1"
	}

	httpServer := &http.Server{
		Addr:              net.JoinHostPort(bindAddress, s.Port),
		Handler:           s.withSecurityHeaders(s.withCORS(s.withRateLimit(mux))),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 * 1024,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s.startBlockProducer(ctx)

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			fmt.Printf("Warning: server shutdown failed: %v\n", err)
		}
		// In CometBFT mode ABCI Commit is the sole writer of the chain file.
		if s.ConsensusClient == nil {
			s.saveBlockchain()
			s.savePeers()
		}
	}()

	fmt.Printf("Server starting on http://%s\n", httpServer.Addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-stopped
	fmt.Println("Server stopped")
}
