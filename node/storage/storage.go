package storage

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"teon.network/blockchain"
	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

// BlockchainStorage manages blockchain persistence
type BlockchainStorage struct {
	FilePath string
}

type persistedBlockchain struct {
	NetworkID               string                                `json:"network_id"`
	ValidatorPolicy         *validatorpolicy.State                `json:"validator_policy,omitempty"`
	Chain                   []*blockchain.Block                   `json:"chain"`
	Difficulty              int                                   `json:"difficulty"`
	PendingTransactions     []*transaction.Transaction            `json:"pending_transactions"`
	MiningReward            float64                               `json:"mining_reward"`
	MaxBlocksInMemory       int                                   `json:"max_blocks_in_memory"`
	MaxChainBytes           int64                                 `json:"max_chain_bytes"`
	CheckpointKeepBlocks    int                                   `json:"checkpoint_keep_blocks"`
	MaxPendingTx            int                                   `json:"max_pending_transactions"`
	MaxTransactionsPerBlock int                                   `json:"max_transactions_per_block"`
	AccountNonces           map[string]int64                      `json:"account_nonces"`
	TokenDefinitions        map[string]blockchain.TokenDefinition `json:"token_definitions,omitempty"`
	TokenBalances           map[string]map[string]string          `json:"token_balances,omitempty"`
}

// NewBlockchainStorage creates a new storage
func NewBlockchainStorage(filepath string) *BlockchainStorage {
	return &BlockchainStorage{
		FilePath: filepath,
	}
}

// SaveBlockchain saves blockchain to file
func (bs *BlockchainStorage) SaveBlockchain(bc *blockchain.Blockchain) error {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	data := persistedBlockchain{
		NetworkID:               bc.NetworkID,
		ValidatorPolicy:         bc.ValidatorPolicy.Clone(),
		Chain:                   bc.Chain,
		Difficulty:              bc.Difficulty,
		PendingTransactions:     bc.PendingTransactions,
		MiningReward:            bc.MiningReward,
		MaxBlocksInMemory:       bc.MaxBlocksInMemory,
		MaxChainBytes:           bc.MaxChainBytes,
		CheckpointKeepBlocks:    bc.CheckpointKeepBlocks,
		MaxPendingTx:            bc.MaxPendingTx,
		MaxTransactionsPerBlock: bc.MaxTransactionsPerBlock,
		AccountNonces:           bc.Nonces,
		TokenDefinitions:        bc.TokenDefinitions,
		TokenBalances:           blockchainTokenBalancesSnapshot(bc.TokenBalances),
	}

	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}

	return writeFileAtomic(bs.FilePath, jsonData, 0600)
}

// LoadBlockchain loads blockchain from file
func (bs *BlockchainStorage) LoadBlockchain() (*blockchain.Blockchain, error) {
	data, err := os.ReadFile(bs.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return blockchain.NewBlockchain(), nil
		}
		return nil, err
	}

	var persisted persistedBlockchain
	if err := json.Unmarshal(data, &persisted); err != nil {
		return nil, err
	}

	bc := blockchain.NewBlockchain()
	if persisted.NetworkID != "" {
		bc.NetworkID = persisted.NetworkID
	}
	if persisted.ValidatorPolicy != nil {
		if err := persisted.ValidatorPolicy.Validate(); err != nil {
			return nil, err
		}
		if persisted.ValidatorPolicy.NetworkID != bc.NetworkID || !transaction.IsAddressForNetwork(bc.NetworkID, persisted.ValidatorPolicy.TreasuryAddress) {
			return nil, fmt.Errorf("stored validator policy does not match network or treasury")
		}
		bc.ValidatorPolicy = persisted.ValidatorPolicy.Clone()
	}
	if len(persisted.Chain) > 0 {
		bc.Chain = persisted.Chain
	}
	bc.Difficulty = persisted.Difficulty
	bc.MiningReward = persisted.MiningReward
	bc.MaxBlocksInMemory = persisted.MaxBlocksInMemory
	bc.MaxChainBytes = persisted.MaxChainBytes
	bc.CheckpointKeepBlocks = persisted.CheckpointKeepBlocks
	bc.MaxPendingTx = persisted.MaxPendingTx
	bc.MaxTransactionsPerBlock = persisted.MaxTransactionsPerBlock
	bc.PendingTransactions = persisted.PendingTransactions
	if !bc.IsChainValid() {
		return nil, fmt.Errorf("stored blockchain failed integrity validation")
	}
	bc.RebuildState()
	return bc, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(tempPath)
	}
	if err := file.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := file.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	return nil
}

func blockchainTokenBalancesSnapshot(balances map[string]map[string]*big.Int) map[string]map[string]string {
	snapshot := make(map[string]map[string]string, len(balances))
	for tokenID, tokenBalances := range balances {
		for address, balance := range tokenBalances {
			if balance == nil || balance.Sign() <= 0 {
				continue
			}
			if snapshot[tokenID] == nil {
				snapshot[tokenID] = make(map[string]string)
			}
			snapshot[tokenID][address] = balance.String()
		}
	}
	return snapshot
}

// PeerStore persists known peer addresses between node restarts.
type PeerStore struct {
	FilePath string
}

// NewPeerStore creates a peer store.
func NewPeerStore(filepath string) *PeerStore {
	return &PeerStore{FilePath: filepath}
}

// LoadPeers loads persisted peers.
func (ps *PeerStore) LoadPeers() ([]string, error) {
	data, err := os.ReadFile(ps.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}

	var payload struct {
		Peers []string `json:"peers"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}

	return normalizePeers(payload.Peers), nil
}

// SavePeers stores the current peer set.
func (ps *PeerStore) SavePeers(peers []string) error {
	if err := os.MkdirAll(filepath.Dir(ps.FilePath), 0700); err != nil {
		return err
	}

	payload := struct {
		Peers []string `json:"peers"`
	}{
		Peers: normalizePeers(peers),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(ps.FilePath, data, 0600)
}

func normalizePeers(peers []string) []string {
	seen := make(map[string]bool, len(peers))
	normalized := make([]string, 0, len(peers))
	for _, peer := range peers {
		peer = strings.TrimRight(strings.TrimSpace(peer), "/")
		if peer == "" || seen[peer] {
			continue
		}
		seen[peer] = true
		normalized = append(normalized, peer)
	}
	return normalized
}

// TransactionLog logs all transactions
type TransactionLog struct {
	FilePath string
}

// NewTransactionLog creates a new transaction log
func NewTransactionLog(filepath string) *TransactionLog {
	return &TransactionLog{
		FilePath: filepath,
	}
}

// LogTransaction logs a transaction
func (tl *TransactionLog) LogTransaction(tx *transaction.Transaction) error {
	var logs []*transaction.Transaction
	if data, err := os.ReadFile(tl.FilePath); err == nil {
		json.Unmarshal(data, &logs)
	}

	logs = append(logs, tx)

	data, err := json.MarshalIndent(logs, "", "  ")
	if err != nil {
		return err
	}

	return writeFileAtomic(tl.FilePath, data, 0600)
}

// GetAllTransactions gets all logged transactions
func (tl *TransactionLog) GetAllTransactions() ([]*transaction.Transaction, error) {
	data, err := os.ReadFile(tl.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return make([]*transaction.Transaction, 0), nil
		}
		return nil, err
	}

	var logs []*transaction.Transaction
	err = json.Unmarshal(data, &logs)
	if err != nil {
		return nil, err
	}

	return logs, nil
}

// TransactionReceipt stores immutable confirmation metadata for exchange APIs.
type TransactionReceipt struct {
	ID               string                   `json:"id"`
	NetworkID        string                   `json:"network_id"`
	BlockIndex       int64                    `json:"block_index"`
	BlockHash        string                   `json:"block_hash"`
	BlockTimestamp   int64                    `json:"block_timestamp"`
	TransactionIndex int                      `json:"transaction_index"`
	Cursor           string                   `json:"cursor"`
	ConfirmedAt      int64                    `json:"confirmed_at"`
	Transaction      *transaction.Transaction `json:"transaction"`
}

type archivedBlockReceipts struct {
	NetworkID      string                `json:"network_id"`
	BlockIndex     int64                 `json:"block_index"`
	BlockHash      string                `json:"block_hash"`
	BlockTimestamp int64                 `json:"block_timestamp"`
	BlockType      string                `json:"block_type,omitempty"`
	PreviousHash   string                `json:"previous_hash"`
	Nonce          int64                 `json:"nonce"`
	CheckpointHash string                `json:"checkpointed_hash,omitempty"`
	Receipts       []*TransactionReceipt `json:"receipts"`
}

// TransactionArchive stores receipts outside the hot blockchain chain.
type TransactionArchive struct {
	RootDir string
	Mutex   sync.Mutex
}

// NewTransactionArchive creates a transaction archive under rootDir.
func NewTransactionArchive(rootDir string) *TransactionArchive {
	return &TransactionArchive{RootDir: rootDir}
}

// Ensure creates archive directories.
func (ta *TransactionArchive) Ensure() error {
	if ta == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(ta.RootDir, "transactions"), 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(ta.RootDir, "addresses"), 0700); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(ta.RootDir, "events"), 0700)
}

// BackfillChain archives all real transactions still present in the active chain.
func (ta *TransactionArchive) BackfillChain(chain []*blockchain.Block) error {
	if ta == nil {
		return nil
	}
	for _, block := range chain {
		if err := ta.ArchiveBlock(block); err != nil {
			return err
		}
	}
	return nil
}

// ArchiveBlock stores receipts for a confirmed block. Checkpoint snapshot rows are not real user transactions.
func (ta *TransactionArchive) ArchiveBlock(block *blockchain.Block) error {
	if ta == nil || block == nil || block.Type == blockchain.BlockTypeCheckpoint {
		return nil
	}
	if block.Index < 0 {
		return fmt.Errorf("invalid archive block index")
	}

	ta.Mutex.Lock()
	defer ta.Mutex.Unlock()

	eventPath := ta.blockEventPath(block.Index)
	if existing, err := os.ReadFile(eventPath); err == nil {
		var archived archivedBlockReceipts
		if json.Unmarshal(existing, &archived) != nil ||
			validateArchivedBlockReceipts(&archived, block.Index) != nil ||
			archived.BlockHash != block.Hash {
			return fmt.Errorf("archive block %d conflicts with existing event index", block.Index)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	receipts := make([]*TransactionReceipt, 0, len(block.Transactions))
	for txIndex, tx := range block.Transactions {
		if tx == nil {
			continue
		}
		receipt := &TransactionReceipt{
			ID:               tx.ID,
			NetworkID:        tx.NetworkID,
			BlockIndex:       block.Index,
			BlockHash:        block.Hash,
			BlockTimestamp:   block.Timestamp,
			TransactionIndex: txIndex,
			Cursor:           EncodeReceiptCursor(block.Index, txIndex),
			ConfirmedAt:      time.Now().Unix(),
			Transaction:      tx,
		}
		if err := ta.saveReceiptLocked(receipt); err != nil {
			return err
		}
		receipts = append(receipts, receipt)
	}

	if len(receipts) == 0 {
		return nil
	}
	batch := archivedBlockReceipts{
		NetworkID:      block.NetworkID,
		BlockIndex:     block.Index,
		BlockHash:      block.Hash,
		BlockTimestamp: block.Timestamp,
		BlockType:      block.Type,
		PreviousHash:   block.PreviousHash,
		Nonce:          block.Nonce,
		CheckpointHash: block.CheckpointedHash,
		Receipts:       receipts,
	}
	data, err := json.MarshalIndent(batch, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(eventPath), 0700); err != nil {
		return err
	}
	return writeFileAtomic(eventPath, data, 0600)
}

// SaveReceipt stores a receipt once and appends it to address indexes.
func (ta *TransactionArchive) SaveReceipt(receipt *TransactionReceipt) error {
	if ta == nil || receipt == nil || receipt.Transaction == nil {
		return nil
	}
	ta.Mutex.Lock()
	defer ta.Mutex.Unlock()

	return ta.saveReceiptLocked(receipt)
}

func (ta *TransactionArchive) saveReceiptLocked(receipt *TransactionReceipt) error {
	if receipt.ID == "" || receipt.ID != receipt.Transaction.ID || receipt.BlockIndex < 0 || receipt.TransactionIndex < 0 {
		return fmt.Errorf("invalid transaction receipt")
	}
	if receipt.Cursor == "" {
		receipt.Cursor = EncodeReceiptCursor(receipt.BlockIndex, receipt.TransactionIndex)
	}

	path, err := ta.receiptPath(receipt.ID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	// Address indexes are written before the receipt idempotency marker. A retry
	// can create duplicate index rows after a crash, but cannot leave a receipt
	// permanently absent from its address index.
	if err := ta.appendAddressIndexes(receipt); err != nil {
		return err
	}

	data, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	tmpPath := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}

	return nil
}

// GetReceipt returns a stored receipt by transaction id.
func (ta *TransactionArchive) GetReceipt(txID string) (*TransactionReceipt, bool, error) {
	if ta == nil {
		return nil, false, nil
	}
	path, err := ta.receiptPath(txID)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var receipt TransactionReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return nil, false, err
	}
	if err := validateTransactionReceipt(&receipt); err != nil {
		return nil, false, err
	}
	if receipt.Cursor == "" {
		receipt.Cursor = EncodeReceiptCursor(receipt.BlockIndex, receipt.TransactionIndex)
	}
	return &receipt, true, nil
}

// GetAddressReceipts returns the newest receipts for an address in chronological order.
func (ta *TransactionArchive) GetAddressReceipts(address string, limit int) ([]*TransactionReceipt, error) {
	if ta == nil {
		return []*TransactionReceipt{}, nil
	}
	path, err := ta.addressPath(address)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []*TransactionReceipt{}, nil
		}
		return nil, err
	}
	defer file.Close()

	receipts := make([]*TransactionReceipt, 0)
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var receipt TransactionReceipt
		if err := json.Unmarshal(scanner.Bytes(), &receipt); err != nil {
			continue
		}
		if receipt.ID == "" || seen[receipt.ID] {
			continue
		}
		seen[receipt.ID] = true
		if receipt.Cursor == "" {
			receipt.Cursor = EncodeReceiptCursor(receipt.BlockIndex, receipt.TransactionIndex)
		}
		receiptCopy := receipt
		if limit > 0 && len(receipts) == limit {
			copy(receipts, receipts[1:])
			receipts[len(receipts)-1] = &receiptCopy
			continue
		}
		receipts = append(receipts, &receiptCopy)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return receipts, nil
}

// GetReceiptsAfter returns globally ordered committed events after an opaque cursor.
func (ta *TransactionArchive) GetReceiptsAfter(cursor string, limit int) ([]*TransactionReceipt, string, bool, error) {
	return ta.GetReceiptsAfterHeight(cursor, limit, int64(^uint64(0)>>1))
}

// GetReceiptsAfterHeight returns events visible at or below a committed chain-height snapshot.
func (ta *TransactionArchive) GetReceiptsAfterHeight(
	cursor string,
	limit int,
	maxBlockIndex int64,
) ([]*TransactionReceipt, string, bool, error) {
	if ta == nil {
		return []*TransactionReceipt{}, cursor, false, nil
	}
	if limit <= 0 || limit > 1000 {
		return nil, "", false, fmt.Errorf("receipt page limit must be between 1 and 1000")
	}

	startHeight, startIndex, err := DecodeReceiptCursor(cursor)
	if err != nil {
		return nil, "", false, err
	}

	root := filepath.Join(ta.RootDir, "events")
	epochs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []*TransactionReceipt{}, cursor, false, nil
		}
		return nil, "", false, err
	}

	receipts := make([]*TransactionReceipt, 0, limit)
	nextCursor := cursor
	for _, epoch := range epochs {
		if !epoch.IsDir() {
			continue
		}
		blocks, err := os.ReadDir(filepath.Join(root, epoch.Name()))
		if err != nil {
			return nil, "", false, err
		}
		for _, entry := range blocks {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			height, err := strconv.ParseInt(strings.TrimSuffix(entry.Name(), ".json"), 10, 64)
			if err != nil || height < startHeight {
				continue
			}
			if height > maxBlockIndex {
				return receipts, nextCursor, false, nil
			}
			data, err := os.ReadFile(filepath.Join(root, epoch.Name(), entry.Name()))
			if err != nil {
				return nil, "", false, err
			}
			var batch archivedBlockReceipts
			if err := json.Unmarshal(data, &batch); err != nil {
				return nil, "", false, fmt.Errorf("decode archived block %d: %w", height, err)
			}
			if err := validateArchivedBlockReceipts(&batch, height); err != nil {
				return nil, "", false, err
			}
			for _, receipt := range batch.Receipts {
				if receipt == nil || receipt.Transaction == nil {
					return nil, "", false, fmt.Errorf("archived block %d contains an invalid receipt", height)
				}
				if height == startHeight && receipt.TransactionIndex <= startIndex {
					continue
				}
				if len(receipts) == limit {
					return receipts, nextCursor, true, nil
				}
				if receipt.Cursor == "" {
					receipt.Cursor = EncodeReceiptCursor(receipt.BlockIndex, receipt.TransactionIndex)
				}
				receipts = append(receipts, receipt)
				nextCursor = receipt.Cursor
			}
		}
	}
	return receipts, nextCursor, false, nil
}

func validateArchivedBlockReceipts(batch *archivedBlockReceipts, expectedHeight int64) error {
	if batch == nil ||
		batch.BlockIndex != expectedHeight ||
		!transaction.IsNetworkID(batch.NetworkID) ||
		!transaction.IsTokenID(batch.BlockHash) ||
		batch.BlockTimestamp < 0 ||
		len(batch.Receipts) == 0 {
		return fmt.Errorf("archived block index is invalid at %d", expectedHeight)
	}
	transactions := make([]*transaction.Transaction, 0, len(batch.Receipts))
	for expectedIndex, receipt := range batch.Receipts {
		if err := validateTransactionReceipt(receipt); err != nil ||
			receipt.NetworkID != batch.NetworkID ||
			receipt.BlockIndex != batch.BlockIndex ||
			receipt.BlockHash != batch.BlockHash ||
			receipt.BlockTimestamp != batch.BlockTimestamp ||
			receipt.TransactionIndex != expectedIndex ||
			receipt.Cursor != EncodeReceiptCursor(receipt.BlockIndex, receipt.TransactionIndex) {
			return fmt.Errorf("archived block %d contains an invalid receipt", expectedHeight)
		}
		transactions = append(transactions, receipt.Transaction)
	}
	archivedBlock := &blockchain.Block{
		Index:            batch.BlockIndex,
		Type:             batch.BlockType,
		NetworkID:        batch.NetworkID,
		Timestamp:        batch.BlockTimestamp,
		Transactions:     transactions,
		PreviousHash:     batch.PreviousHash,
		Hash:             batch.BlockHash,
		Nonce:            batch.Nonce,
		CheckpointedHash: batch.CheckpointHash,
	}
	if batch.BlockType == blockchain.BlockTypeCheckpoint ||
		archivedBlock.CalculateHash() != batch.BlockHash {
		return fmt.Errorf("archived block %d hash is invalid", expectedHeight)
	}
	return nil
}

func validateTransactionReceipt(receipt *TransactionReceipt) error {
	if receipt == nil ||
		receipt.Transaction == nil ||
		!transaction.IsTokenID(receipt.ID) ||
		receipt.ID != receipt.Transaction.ID ||
		receipt.NetworkID != receipt.Transaction.NetworkID ||
		!transaction.IsNetworkID(receipt.NetworkID) ||
		receipt.BlockIndex < 0 ||
		!transaction.IsTokenID(receipt.BlockHash) ||
		receipt.BlockTimestamp < 0 ||
		receipt.TransactionIndex < 0 ||
		!receipt.Transaction.IsValid() {
		return fmt.Errorf("invalid transaction receipt")
	}
	return nil
}

// EncodeReceiptCursor returns an opaque, versioned position in the global receipt stream.
func EncodeReceiptCursor(blockIndex int64, transactionIndex int) string {
	raw := fmt.Sprintf("v1:%d:%d", blockIndex, transactionIndex)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeReceiptCursor parses a cursor. An empty cursor starts before the first event.
func DecodeReceiptCursor(cursor string) (int64, int, error) {
	if cursor == "" {
		return -1, -1, nil
	}
	if len(cursor) > 128 {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 3 || parts[0] != "v1" {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	height, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || height < 0 {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	index, err := strconv.Atoi(parts[2])
	if err != nil || index < 0 {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	if EncodeReceiptCursor(height, index) != cursor {
		return 0, 0, fmt.Errorf("invalid receipt cursor")
	}
	return height, index, nil
}

func (ta *TransactionArchive) appendAddressIndexes(receipt *TransactionReceipt) error {
	addresses := map[string]bool{}
	tx := receipt.Transaction
	if tx.From != "" && tx.From != "SYSTEM" {
		addresses[tx.From] = true
	}
	if tx.To != "" {
		addresses[tx.To] = true
	}

	line, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	for address := range addresses {
		path, err := ta.addressPath(address)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		if _, err := file.Write(line); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (ta *TransactionArchive) receiptPath(txID string) (string, error) {
	if err := validateArchiveKey(txID); err != nil {
		return "", err
	}
	return filepath.Join(ta.RootDir, "transactions", keyPrefix(txID), txID+".json"), nil
}

func (ta *TransactionArchive) addressPath(address string) (string, error) {
	if err := validateArchiveKey(address); err != nil {
		return "", err
	}
	return filepath.Join(ta.RootDir, "addresses", keyPrefix(address), address+".jsonl"), nil
}

func (ta *TransactionArchive) blockEventPath(blockIndex int64) string {
	epoch := blockIndex / 10000
	return filepath.Join(
		ta.RootDir,
		"events",
		fmt.Sprintf("%012d", epoch),
		fmt.Sprintf("%020d.json", blockIndex),
	)
}

func keyPrefix(value string) string {
	if len(value) < 2 {
		return "_"
	}
	return value[:2]
}

func validateArchiveKey(value string) error {
	if value == "" || strings.Contains(value, "..") {
		return fmt.Errorf("invalid archive key")
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return fmt.Errorf("invalid archive key")
	}
	return nil
}
