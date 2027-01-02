package blockchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"teon.network/crypto"
	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

const BlockTypeCheckpoint = "checkpoint"
const ProtocolDifficulty = 2
const stateCommitmentVersion = 1

const (
	TokenCreationFeeVaultAddress = "TEON_TOKEN_CREATION_FEE_VAULT"
	TokenCreationFeeBaseTEON     = int64(100)
	TokenCreationFeeStepTEON     = int64(100)
	TokenCreationFeeMaxTEON      = int64(10000)
	MaxNativeBalanceAccounts     = 100000
	MaxNonceAccounts             = 100000
	MaxTokenDefinitions          = 10000
	MaxTokenBalanceEntries       = 250000
)

// TokenDefinition describes a fixed-supply user-created token.
type TokenDefinition struct {
	ID               string `json:"id"`
	NetworkID        string `json:"network_id"`
	Name             string `json:"name"`
	Symbol           string `json:"symbol"`
	Decimals         int    `json:"decimals"`
	Creator          string `json:"creator"`
	TotalSupplyUnits string `json:"total_supply_units"`
	CreatedAt        int64  `json:"created_at"`
}

// Block represents a block in the blockchain
type Block struct {
	Index              int64                        `json:"index"`
	Type               string                       `json:"type,omitempty"`
	NetworkID          string                       `json:"network_id"`
	Timestamp          int64                        `json:"timestamp"`
	Transactions       []*transaction.Transaction   `json:"transactions"`
	PreviousHash       string                       `json:"previous_hash"`
	Hash               string                       `json:"hash"`
	Nonce              int64                        `json:"nonce"`
	Difficulty         int                          `json:"difficulty"`
	CheckpointedHash   string                       `json:"checkpointed_hash,omitempty"`
	StateNonces        map[string]int64             `json:"state_nonces,omitempty"`
	StateTokens        map[string]TokenDefinition   `json:"state_tokens,omitempty"`
	StateTokenBalances map[string]map[string]string `json:"state_token_balances,omitempty"`
}

// NewBlock creates a new block
func NewBlock(index int64, transactions []*transaction.Transaction, previousHash string, difficulty int) *Block {
	block := &Block{
		Index:        index,
		NetworkID:    transaction.DefaultNetworkID(),
		Timestamp:    time.Now().Unix(),
		Transactions: transactions,
		PreviousHash: previousHash,
		Hash:         "",
		Nonce:        0,
		Difficulty:   difficulty,
	}
	return block
}

// CalculateHash calculates block hash
func (b *Block) CalculateHash() string {
	blockData := map[string]interface{}{
		"checkpointed_hash": b.CheckpointedHash,
		"index":             b.Index,
		"network_id":        b.NetworkID,
		"nonce":             b.Nonce,
		"previous_hash":     b.PreviousHash,
		"state_nonces":      b.StateNonces,
		"timestamp":         b.Timestamp,
		"transactions":      b.Transactions,
		"type":              b.Type,
	}
	if len(b.StateTokens) > 0 {
		blockData["state_tokens"] = b.StateTokens
	}
	if len(b.StateTokenBalances) > 0 {
		blockData["state_token_balances"] = b.StateTokenBalances
	}
	blockJSON, _ := json.Marshal(blockData)
	return crypto.Hash256(blockJSON)
}

// LinkHash returns the hash later blocks should reference.
func (b *Block) LinkHash() string {
	if b.Type == BlockTypeCheckpoint && b.CheckpointedHash != "" {
		return b.CheckpointedHash
	}
	return b.Hash
}

// MineBlock mines a block using Proof of Work
func (b *Block) MineBlock(leadingZeros int) {
	if leadingZeros < 1 || leadingZeros > 64 {
		panic("invalid proof-of-work difficulty")
	}
	target := ""
	for i := 0; i < leadingZeros; i++ {
		target += "0"
	}

	for b.Hash == "" || b.Hash[:leadingZeros] != target {
		b.Nonce++
		b.Hash = b.CalculateHash()
	}

	fmt.Printf("Block mined: %s\n", b.Hash)
}

// Blockchain represents the blockchain
type Blockchain struct {
	NetworkID               string
	ValidatorPolicy         *validatorpolicy.State
	Chain                   []*Block
	Difficulty              int
	PendingTransactions     []*transaction.Transaction
	MiningReward            float64
	MaxBlocksInMemory       int
	MaxChainBytes           int64
	CheckpointKeepBlocks    int
	MaxPendingTx            int
	MaxTransactionsPerBlock int
	Balances                map[string]*big.Int
	Nonces                  map[string]int64
	ProcessedTxIDs          map[string]bool
	PendingTxIDs            map[string]bool
	TokenDefinitions        map[string]TokenDefinition
	TokenBalances           map[string]map[string]*big.Int
	TokenBalanceEntries     int
	Mutex                   sync.RWMutex
}

type validationStats struct {
	TokenBalanceEntries int
}

// StateSnapshot is a portable blockchain state used for persistence and peer sync.
type StateSnapshot struct {
	NetworkID               string                       `json:"network_id"`
	Chain                   []*Block                     `json:"chain"`
	Difficulty              int                          `json:"difficulty"`
	PendingTransactions     []*transaction.Transaction   `json:"pending_transactions"`
	MiningReward            float64                      `json:"mining_reward"`
	MaxBlocksInMemory       int                          `json:"max_blocks_in_memory"`
	MaxChainBytes           int64                        `json:"max_chain_bytes"`
	CheckpointKeepBlocks    int                          `json:"checkpoint_keep_blocks"`
	MaxPendingTx            int                          `json:"max_pending_transactions"`
	MaxTransactionsPerBlock int                          `json:"max_transactions_per_block"`
	AccountNonces           map[string]int64             `json:"account_nonces"`
	TokenDefinitions        map[string]TokenDefinition   `json:"token_definitions,omitempty"`
	TokenBalances           map[string]map[string]string `json:"token_balances,omitempty"`
}

// TransactionStatus describes whether a transaction is pending or confirmed.
type TransactionStatus struct {
	ID                    string                   `json:"id"`
	Status                string                   `json:"status"`
	Found                 bool                     `json:"found"`
	Confirmed             bool                     `json:"confirmed"`
	Final                 bool                     `json:"final"`
	Confirmations         int64                    `json:"confirmations"`
	RequiredConfirmations int64                    `json:"required_confirmations"`
	BlockIndex            int64                    `json:"block_index,omitempty"`
	BlockHash             string                   `json:"block_hash,omitempty"`
	Transaction           *transaction.Transaction `json:"transaction,omitempty"`
}

// NewBlockchain creates a new blockchain
func NewBlockchain() *Blockchain {
	bc := &Blockchain{
		Chain:                   make([]*Block, 0),
		NetworkID:               transaction.DefaultNetworkID(),
		Difficulty:              ProtocolDifficulty,
		PendingTransactions:     make([]*transaction.Transaction, 0),
		MiningReward:            0,
		MaxBlocksInMemory:       60000,
		MaxChainBytes:           100 * 1024 * 1024,
		CheckpointKeepBlocks:    30000,
		MaxPendingTx:            10000,
		MaxTransactionsPerBlock: 1000,
		Balances:                make(map[string]*big.Int),
		Nonces:                  make(map[string]int64),
		ProcessedTxIDs:          make(map[string]bool),
		PendingTxIDs:            make(map[string]bool),
		TokenDefinitions:        make(map[string]TokenDefinition),
		TokenBalances:           make(map[string]map[string]*big.Int),
	}

	// Create genesis block
	genesisBlock := NewBlock(0, []*transaction.Transaction{}, "0", bc.Difficulty)
	genesisBlock.NetworkID = bc.NetworkID
	genesisBlock.Timestamp = 0
	genesisBlock.Hash = genesisBlock.CalculateHash()
	bc.Chain = append(bc.Chain, genesisBlock)
	bc.rebuildStateLocked()

	return bc
}

// GetLatestBlock returns the latest block
func (bc *Blockchain) GetLatestBlock() *Block {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if len(bc.Chain) == 0 {
		return nil
	}
	return cloneBlock(bc.Chain[len(bc.Chain)-1])
}

// AssignInitialSupply grants the fixed supply once to the first network wallet.
func (bc *Blockchain) AssignInitialSupply(address string) (*Block, bool) {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	if !transaction.IsAddressForNetwork(bc.NetworkID, address) || !bc.canAssignInitialSupplyLocked() ||
		(bc.ValidatorPolicy != nil && address != bc.ValidatorPolicy.TreasuryAddress) {
		return nil, false
	}

	tx := transaction.NewTransactionFromUnits("SYSTEM", address, transaction.InitialSupplyUnitsString)
	tx.NetworkID = bc.NetworkID
	tx.Timestamp = 0
	tx.FeeUnits = "0"
	tx.Fee = 0
	tx.ID = tx.CalculateHash()
	tx.Signature = "SYSTEM"

	genesisBlock := bc.Chain[0]
	genesisBlock.Transactions = []*transaction.Transaction{tx}
	genesisBlock.Hash = genesisBlock.CalculateHash()
	bc.rebuildStateLocked()
	return genesisBlock, true
}

func (bc *Blockchain) canAssignInitialSupplyLocked() bool {
	if len(bc.Chain) != 1 || len(bc.PendingTransactions) != 0 {
		return false
	}
	genesisBlock := bc.Chain[0]
	return genesisBlock != nil &&
		genesisBlock.Index == 0 &&
		genesisBlock.PreviousHash == "0" &&
		len(genesisBlock.Transactions) == 0
}

// CanAssignInitialSupply reports whether the one-time genesis allocation is still available.
func (bc *Blockchain) CanAssignInitialSupply() bool {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return bc.canAssignInitialSupplyLocked()
}

// InitialSupplyAvailable reports whether a consensus transaction may allocate
// the fixed supply. Unlike legacy genesis mutation, this remains valid after
// empty consensus blocks because no historical block needs to be rewritten.
func (bc *Blockchain) InitialSupplyAvailable() bool {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if totalPositiveBalances(bc.Balances).Sign() != 0 {
		return false
	}
	for _, tx := range bc.PendingTransactions {
		if tx != nil && tx.From == "SYSTEM" {
			return false
		}
	}
	return true
}

// QueueInitialSupply prepares the one-time fixed supply allocation for a
// consensus block. Ownership proof validation is performed by the ABCI layer.
func (bc *Blockchain) QueueInitialSupply(address string) bool {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	bc.ensureStateLocked()
	if !transaction.IsAddressForNetwork(bc.NetworkID, address) || totalPositiveBalances(bc.Balances).Sign() != 0 ||
		(bc.ValidatorPolicy != nil && address != bc.ValidatorPolicy.TreasuryAddress) {
		return false
	}
	for _, pending := range bc.PendingTransactions {
		if pending != nil && pending.From == "SYSTEM" {
			return false
		}
	}
	if bc.MaxPendingTx > 0 && len(bc.PendingTransactions) >= bc.MaxPendingTx {
		return false
	}

	tx := transaction.NewTransactionFromUnits("SYSTEM", address, transaction.InitialSupplyUnitsString)
	tx.NetworkID = bc.NetworkID
	tx.Timestamp = 0
	tx.FeeUnits = "0"
	tx.Fee = 0
	tx.ID = tx.CalculateHash()
	tx.Signature = "SYSTEM"
	bc.PendingTransactions = append(bc.PendingTransactions, tx)
	bc.PendingTxIDs[tx.ID] = true
	return true
}

func (bc *Blockchain) signedCandidate(tx *transaction.Transaction) *transaction.Transaction {
	if tx == nil || tx.From == "SYSTEM" || tx.NetworkID != bc.NetworkID {
		return nil
	}
	candidate := cloneTransaction(tx)
	if !candidate.IsValid() || !candidate.NormalizeAmounts() || !candidate.IsValid() {
		return nil
	}
	return candidate
}

// CheckCommittedTransaction is the CometBFT mempool check. Share only the
// read-only committed indexes under RLock, never a proposal's pending queue.
func (bc *Blockchain) CheckCommittedTransaction(tx *transaction.Transaction) bool {
	candidate := bc.signedCandidate(tx)
	if candidate == nil {
		return false
	}
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()
	if bc.ProcessedTxIDs[candidate.ID] {
		return false
	}
	view := Blockchain{
		Balances: bc.Balances, Nonces: bc.Nonces, TokenDefinitions: bc.TokenDefinitions,
		TokenBalances: bc.TokenBalances, TokenBalanceEntries: bc.TokenBalanceEntries,
	}
	return view.canQueueTransactionLocked(candidate)
}

// AddTransaction adds a transaction to the pending queue.
func (bc *Blockchain) AddTransaction(tx *transaction.Transaction) bool {
	candidate := bc.signedCandidate(tx)
	if candidate == nil {
		return false
	}
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()
	bc.ensureStateLocked()
	if (bc.MaxPendingTx > 0 && len(bc.PendingTransactions) >= bc.MaxPendingTx) ||
		bc.ProcessedTxIDs[candidate.ID] || bc.PendingTxIDs[candidate.ID] ||
		!bc.canQueueTransactionLocked(candidate) {
		return false
	}

	bc.PendingTransactions = append(bc.PendingTransactions, candidate)
	bc.PendingTxIDs[candidate.ID] = true
	return true
}

// MinePendingTransactions mines pending transactions
func (bc *Blockchain) MinePendingTransactions(minerAddress string) *Block {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	transactionsToMine := bc.PendingTransactions
	if bc.MaxTransactionsPerBlock > 0 && len(transactionsToMine) > bc.MaxTransactionsPerBlock {
		transactionsToMine = transactionsToMine[:bc.MaxTransactionsPerBlock]
	}

	transactions := append([]*transaction.Transaction{}, transactionsToMine...)
	if bc.MiningReward > 0 {
		rewardTx := transaction.NewTransaction("SYSTEM", minerAddress, bc.MiningReward)
		rewardTx.NetworkID = bc.NetworkID
		rewardTx.ID = rewardTx.CalculateHash()
		rewardTx.Signature = "SYSTEM"
		transactions = append(transactions, rewardTx)
	}

	latestBlock := bc.Chain[len(bc.Chain)-1]
	newBlock := NewBlock(
		latestBlock.Index+1,
		transactions,
		latestBlock.LinkHash(),
		bc.Difficulty,
	)
	newBlock.NetworkID = bc.NetworkID

	newBlock.MineBlock(bc.Difficulty)

	bc.Chain = append(bc.Chain, newBlock)
	for _, tx := range transactions {
		delete(bc.PendingTxIDs, tx.ID)
		bc.applyTransactionLocked(tx)
	}
	if len(transactionsToMine) == len(bc.PendingTransactions) {
		bc.PendingTransactions = make([]*transaction.Transaction, 0)
	} else {
		bc.PendingTransactions = append([]*transaction.Transaction{}, bc.PendingTransactions[len(transactionsToMine):]...)
	}
	bc.compactIfNeededLocked()
	return newBlock
}

// CloneCommitted returns an independent copy of the committed chain and state.
// Pending transactions are intentionally excluded because a consensus engine
// owns its mempool and proposal ordering.
func (bc *Blockchain) CloneCommitted() *Blockchain {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	cloned := &Blockchain{
		NetworkID:               bc.NetworkID,
		ValidatorPolicy:         bc.ValidatorPolicy.Clone(),
		Chain:                   cloneChain(bc.Chain),
		Difficulty:              bc.Difficulty,
		PendingTransactions:     make([]*transaction.Transaction, 0),
		MiningReward:            bc.MiningReward,
		MaxBlocksInMemory:       bc.MaxBlocksInMemory,
		MaxChainBytes:           bc.MaxChainBytes,
		CheckpointKeepBlocks:    bc.CheckpointKeepBlocks,
		MaxPendingTx:            bc.MaxPendingTx,
		MaxTransactionsPerBlock: bc.MaxTransactionsPerBlock,
	}
	cloned.rebuildStateLocked()
	cloned.rebuildPendingIndexLocked()
	return cloned
}

// FinalizeConsensusBlock deterministically commits the currently queued
// transactions at a height and timestamp selected by the consensus engine.
func (bc *Blockchain) FinalizeConsensusBlock(index int64, timestamp int64) (*Block, error) {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	if len(bc.Chain) == 0 {
		return nil, fmt.Errorf("cannot finalize consensus block without genesis")
	}
	latest := bc.Chain[len(bc.Chain)-1]
	if latest == nil || index != latest.Index+1 {
		return nil, fmt.Errorf("consensus height mismatch: expected %d, got %d", latest.Index+1, index)
	}
	if timestamp < 0 {
		return nil, fmt.Errorf("consensus timestamp must be non-negative")
	}
	if bc.MaxTransactionsPerBlock > 0 && len(bc.PendingTransactions) > bc.MaxTransactionsPerBlock {
		return nil, fmt.Errorf("consensus block exceeds transaction limit")
	}

	transactions := cloneTransactions(bc.PendingTransactions)
	block := NewBlock(index, transactions, latest.LinkHash(), bc.Difficulty)
	block.NetworkID = bc.NetworkID
	block.Timestamp = timestamp
	block.MineBlock(bc.Difficulty)

	if !bc.canApplyBlockLocked(block) {
		return nil, fmt.Errorf("consensus block failed state validation")
	}

	bc.Chain = append(bc.Chain, block)
	for _, tx := range transactions {
		bc.applyTransactionLocked(tx)
	}
	bc.PendingTransactions = make([]*transaction.Transaction, 0)
	bc.rebuildPendingIndexLocked()
	bc.compactIfNeededLocked()
	return cloneBlock(block), nil
}

// ReplaceCommitted atomically updates this object from a validated candidate so
// API readers keep the same Blockchain pointer while observing committed state.
func (bc *Blockchain) ReplaceCommitted(candidate *Blockchain) error {
	if candidate == nil || candidate == bc {
		return fmt.Errorf("invalid committed candidate")
	}
	committed := candidate.CloneCommitted()
	if !committed.IsChainValid() {
		return fmt.Errorf("candidate chain failed validation")
	}

	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	// Protocol settings are immutable after startup and read by concurrent API clients.
	if bc.NetworkID != committed.NetworkID || bc.Difficulty != committed.Difficulty ||
		bc.MiningReward != committed.MiningReward || bc.MaxBlocksInMemory != committed.MaxBlocksInMemory ||
		bc.MaxChainBytes != committed.MaxChainBytes || bc.CheckpointKeepBlocks != committed.CheckpointKeepBlocks ||
		bc.MaxPendingTx != committed.MaxPendingTx || bc.MaxTransactionsPerBlock != committed.MaxTransactionsPerBlock {
		return fmt.Errorf("candidate cannot replace network or protocol settings")
	}
	bc.ValidatorPolicy = committed.ValidatorPolicy.Clone()
	bc.Chain = committed.Chain
	bc.PendingTransactions = make([]*transaction.Transaction, 0)
	bc.Balances = committed.Balances
	bc.Nonces = committed.Nonces
	bc.ProcessedTxIDs = committed.ProcessedTxIDs
	bc.PendingTxIDs = committed.PendingTxIDs
	bc.TokenDefinitions = committed.TokenDefinitions
	bc.TokenBalances = committed.TokenBalances
	bc.TokenBalanceEntries = committed.TokenBalanceEntries
	return nil
}

// StateHash returns a deterministic commitment to the canonical application
// state used as the external consensus engine's app_hash.
func (bc *Blockchain) StateHash() []byte {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	type stateCommitment struct {
		Version          int                          `json:"version"`
		NetworkID        string                       `json:"network_id"`
		ValidatorPolicy  *validatorpolicy.State       `json:"validator_policy,omitempty"`
		Balances         map[string]string            `json:"balances"`
		AccountNonces    map[string]int64             `json:"account_nonces"`
		TokenDefinitions map[string]TokenDefinition   `json:"token_definitions"`
		TokenBalances    map[string]map[string]string `json:"token_balances"`
	}

	balances := make(map[string]string, len(bc.Balances))
	for address, balance := range bc.Balances {
		if balance != nil && balance.Sign() > 0 {
			balances[address] = balance.String()
		}
	}
	nonces := make(map[string]int64, len(bc.Nonces))
	for address, nonce := range bc.Nonces {
		if nonce > 0 {
			nonces[address] = nonce
		}
	}
	commitment := stateCommitment{
		Version:          stateCommitmentVersion,
		NetworkID:        bc.NetworkID,
		ValidatorPolicy:  bc.ValidatorPolicy.Clone(),
		Balances:         balances,
		AccountNonces:    nonces,
		TokenDefinitions: copyTokenDefinitions(bc.TokenDefinitions),
		TokenBalances:    tokenBalancesToSnapshot(bc.TokenBalances),
	}
	data, err := json.Marshal(commitment)
	if err != nil {
		return nil
	}
	sum := sha256.Sum256(data)
	return sum[:]
}

// AddBlock validates and appends a block received from another node.
func (bc *Blockchain) AddBlock(block *Block) bool {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	bc.ensureStateLocked()
	if block == nil || len(bc.Chain) == 0 {
		return false
	}
	candidate := cloneBlock(block)
	if candidate.Type != "" || candidate.NetworkID != bc.NetworkID {
		return false
	}
	if bc.MaxTransactionsPerBlock > 0 && len(candidate.Transactions) > bc.MaxTransactionsPerBlock {
		return false
	}

	latestBlock := bc.Chain[len(bc.Chain)-1]
	if latestBlock.Index == int64(^uint64(0)>>1) ||
		candidate.Index != latestBlock.Index+1 ||
		candidate.PreviousHash != latestBlock.LinkHash() {
		return false
	}
	if candidate.Difficulty != bc.Difficulty {
		return false
	}
	if candidate.Hash != candidate.CalculateHash() || !hasLeadingZeros(candidate.Hash, candidate.Difficulty) {
		return false
	}
	if !bc.canApplyBlockLocked(candidate) {
		return false
	}

	bc.Chain = append(bc.Chain, candidate)
	for _, tx := range candidate.Transactions {
		delete(bc.PendingTxIDs, tx.ID)
		bc.applyTransactionLocked(tx)
	}
	bc.removePendingTransactionsLocked(candidate.Transactions)
	bc.rebuildPendingIndexLocked()
	bc.compactIfNeededLocked()
	return true
}

// IsChainValid validates the entire chain
func (bc *Blockchain) IsChainValid() bool {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	_, _, _, _, _, ok := validateChainWithRules(
		bc.Chain,
		bc.NetworkID,
		bc.Difficulty,
		bc.MaxTransactionsPerBlock,
	)
	return ok
}

// IsOperational performs a bounded integrity check suitable for health endpoints.
// Full-chain validation still runs on startup and during peer replacement.
func (bc *Blockchain) IsOperational() bool {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if len(bc.Chain) == 0 ||
		bc.NetworkID == "" ||
		bc.Difficulty != ProtocolDifficulty ||
		!stateLimitsValid(bc.Balances, bc.Nonces, bc.TokenDefinitions, bc.TokenBalanceEntries) {
		return false
	}
	tip := bc.Chain[len(bc.Chain)-1]
	return tip != nil &&
		tip.NetworkID == bc.NetworkID &&
		tip.Difficulty == bc.Difficulty &&
		tip.Hash == tip.CalculateHash()
}

// GetBalance returns balance of an address
func (bc *Blockchain) GetBalance(address string) float64 {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if bc.Balances == nil {
		return transaction.AmountFromUnits(bc.balanceFromChainLocked(address).String())
	}
	return transaction.AmountFromUnits(balanceOf(bc.Balances, address).String())
}

// GetBalanceUnits returns the balance of an address in atomic TEON units.
func (bc *Blockchain) GetBalanceUnits(address string) string {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if bc.Balances == nil {
		return bc.balanceFromChainLocked(address).String()
	}
	return balanceOf(bc.Balances, address).String()
}

// GetAvailableBalance returns confirmed balance minus pending outgoing transactions.
func (bc *Blockchain) GetAvailableBalance(address string) float64 {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return transaction.AmountFromUnits(bc.availableBalanceUnitsLocked(address).String())
}

// GetAvailableBalanceUnits returns confirmed TEON units minus pending native
// transfers and reserved protocol fees.
func (bc *Blockchain) GetAvailableBalanceUnits(address string) string {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return bc.availableBalanceUnitsLocked(address).String()
}

func (bc *Blockchain) availableBalanceUnitsLocked(address string) *big.Int {
	if bc.Balances == nil {
		return new(big.Int).Sub(bc.balanceFromChainLocked(address), bc.pendingDebitLocked(address))
	}
	return new(big.Int).Sub(balanceOf(bc.Balances, address), bc.pendingDebitLocked(address))
}

// TokenCreationFeeUnitsForCount returns the TEON fee for creating the next token
// after existingTokenCount confirmed or reserved token definitions.
func TokenCreationFeeUnitsForCount(existingTokenCount int) *big.Int {
	teon := TokenCreationFeeBaseTEON + int64(existingTokenCount)*TokenCreationFeeStepTEON
	if teon > TokenCreationFeeMaxTEON {
		teon = TokenCreationFeeMaxTEON
	}
	return big.NewInt(teon * transaction.UnitsPerTEON)
}

// GetNextTokenCreationFeeUnits returns the currently reserved fee for the next token.
func (bc *Blockchain) GetNextTokenCreationFeeUnits() string {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return bc.nextTokenCreationFeeUnitsLocked().String()
}

// GetNextTokenCreationFee returns the current token creation fee in TEON.
func (bc *Blockchain) GetNextTokenCreationFee() float64 {
	return transaction.AmountFromUnits(bc.GetNextTokenCreationFeeUnits())
}

// GetToken returns token metadata by id.
func (bc *Blockchain) GetToken(tokenID string) (TokenDefinition, bool) {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	token, ok := bc.TokenDefinitions[tokenID]
	return token, ok
}

// ListTokens returns all token definitions in deterministic order.
func (bc *Blockchain) ListTokens() []TokenDefinition {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	ids := make([]string, 0, len(bc.TokenDefinitions))
	for id := range bc.TokenDefinitions {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	tokens := make([]TokenDefinition, 0, len(ids))
	for _, id := range ids {
		tokens = append(tokens, bc.TokenDefinitions[id])
	}
	return tokens
}

// GetTokenBalanceUnits returns the token balance for an address in base units.
func (bc *Blockchain) GetTokenBalanceUnits(tokenID string, address string) string {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return tokenBalanceOf(bc.TokenBalances, tokenID, address).String()
}

// GetAvailableTokenBalanceUnits returns a confirmed token balance minus pending outgoing transfers.
func (bc *Blockchain) GetAvailableTokenBalanceUnits(tokenID string, address string) string {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return new(big.Int).Sub(
		tokenBalanceOf(bc.TokenBalances, tokenID, address),
		bc.pendingTokenDebitLocked(address, tokenID),
	).String()
}

func (bc *Blockchain) balanceFromChainLocked(address string) *big.Int {
	balance := big.NewInt(0)

	for _, block := range bc.Chain {
		for _, tx := range block.Transactions {
			amount, ok := tx.AmountInUnits()
			if !ok {
				continue
			}
			if tx.From == address {
				balance.Sub(balance, amount)
			}
			if tx.To == address {
				balance.Add(balance, amount)
			}
		}
	}

	return balance
}

func (bc *Blockchain) pendingDebitLocked(address string) *big.Int {
	debit := big.NewInt(0)
	tokenCreateCount := len(bc.TokenDefinitions)

	for _, tx := range bc.PendingTransactions {
		if tx.IsTokenCreate() {
			if tx.From == address {
				if fee, ok := tx.TokenCreationFeeInUnits(); ok {
					debit.Add(debit, fee)
				} else {
					debit.Add(debit, TokenCreationFeeUnitsForCount(tokenCreateCount))
				}
			}
			tokenCreateCount++
			continue
		}
		if tx.From == address && tx.IsTEONTransfer() {
			amount, ok := tx.AmountInUnits()
			if ok {
				debit.Add(debit, amount)
			}
		}
	}

	return debit
}

func (bc *Blockchain) pendingTokenCreateCountLocked() int {
	count := 0
	for _, tx := range bc.PendingTransactions {
		if tx.IsTokenCreate() {
			count++
		}
	}
	return count
}

func (bc *Blockchain) nextTokenCreationFeeUnitsLocked() *big.Int {
	return TokenCreationFeeUnitsForCount(len(bc.TokenDefinitions) + bc.pendingTokenCreateCountLocked())
}

func (bc *Blockchain) pendingTokenDebitLocked(address string, tokenID string) *big.Int {
	debit := big.NewInt(0)

	for _, tx := range bc.PendingTransactions {
		if tx.From == address && tx.IsTokenTransfer() && tx.TokenID == tokenID {
			amount, ok := tx.AmountInUnits()
			if ok {
				debit.Add(debit, amount)
			}
		}
	}

	return debit
}

func (bc *Blockchain) pendingTokenCreateLocked(tokenID string) bool {
	for _, tx := range bc.PendingTransactions {
		if tx.IsTokenCreate() && tx.TokenID == tokenID {
			return true
		}
	}
	return false
}

func (bc *Blockchain) canQueueTransactionLocked(tx *transaction.Transaction) bool {
	if tx.From != "SYSTEM" && tx.Nonce != bc.nextNonceLocked(tx.From) {
		fmt.Println("Invalid transaction nonce")
		return false
	}
	if _, confirmedSender := bc.Nonces[tx.From]; !confirmedSender && bc.pendingOutgoingCountLocked(tx.From) == 0 {
		if len(bc.Nonces)+bc.pendingNewNonceAccountCountLocked() >= MaxNonceAccounts {
			fmt.Println("Nonce account state limit reached")
			return false
		}
	}

	amount, _ := tx.AmountInUnits()
	switch {
	case tx.IsTEONTransfer():
		if balanceOf(bc.Balances, tx.To).Sign() == 0 && !bc.pendingNativeCreditLocked(tx.To) {
			if len(bc.Balances)+bc.pendingNewNativeAccountCountLocked() >= MaxNativeBalanceAccounts {
				fmt.Println("Native account state limit reached")
				return false
			}
		}
		available := new(big.Int).Sub(balanceOf(bc.Balances, tx.From), bc.pendingDebitLocked(tx.From))
		if available.Cmp(amount) < 0 {
			fmt.Println("Insufficient available balance")
			return false
		}
		return true
	case tx.IsTokenCreate():
		if len(bc.TokenDefinitions)+bc.pendingTokenCreateCountLocked() >= MaxTokenDefinitions {
			fmt.Println("Token definition limit reached")
			return false
		}
		if bc.TokenBalanceEntries+bc.pendingNewTokenBalanceEntryCountLocked() >= MaxTokenBalanceEntries {
			fmt.Println("Token balance state limit reached")
			return false
		}
		if _, exists := bc.TokenDefinitions[tx.TokenID]; exists || bc.pendingTokenCreateLocked(tx.TokenID) {
			fmt.Println("Token already exists")
			return false
		}
		available := new(big.Int).Sub(balanceOf(bc.Balances, tx.From), bc.pendingDebitLocked(tx.From))
		fee := bc.nextTokenCreationFeeUnitsLocked()
		txFee, ok := tx.TokenCreationFeeInUnits()
		if !ok || txFee.Cmp(fee) != 0 {
			fmt.Printf("Invalid token creation fee: expected %s units\n", fee.String())
			return false
		}
		if available.Cmp(fee) < 0 {
			fmt.Printf("Insufficient available balance for token creation fee (%s units)\n", fee.String())
			return false
		}
		return true
	case tx.IsTokenTransfer():
		if _, exists := bc.TokenDefinitions[tx.TokenID]; !exists {
			fmt.Println("Unknown token")
			return false
		}
		if tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.To).Sign() == 0 &&
			!bc.pendingTokenCreditLocked(tx.TokenID, tx.To) &&
			bc.TokenBalanceEntries+bc.pendingNewTokenBalanceEntryCountLocked() >= MaxTokenBalanceEntries {
			fmt.Println("Token balance state limit reached")
			return false
		}
		available := new(big.Int).Sub(tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.From), bc.pendingTokenDebitLocked(tx.From, tx.TokenID))
		if available.Cmp(amount) < 0 {
			fmt.Println("Insufficient available token balance")
			return false
		}
		return true
	default:
		return false
	}
}

func (bc *Blockchain) pendingNewNonceAccountCountLocked() int {
	addresses := make(map[string]bool)
	for _, tx := range bc.PendingTransactions {
		if _, confirmed := bc.Nonces[tx.From]; !confirmed {
			addresses[tx.From] = true
		}
	}
	return len(addresses)
}

func (bc *Blockchain) pendingNativeCreditLocked(address string) bool {
	for _, tx := range bc.PendingTransactions {
		if tx.IsTEONTransfer() && tx.To == address {
			return true
		}
	}
	return false
}

func (bc *Blockchain) pendingNewNativeAccountCountLocked() int {
	addresses := make(map[string]bool)
	for _, tx := range bc.PendingTransactions {
		if tx.IsTEONTransfer() && balanceOf(bc.Balances, tx.To).Sign() == 0 {
			addresses[tx.To] = true
		}
	}
	return len(addresses)
}

func (bc *Blockchain) pendingTokenCreditLocked(tokenID string, address string) bool {
	for _, tx := range bc.PendingTransactions {
		if tx.TokenID == tokenID && tx.To == address && (tx.IsTokenCreate() || tx.IsTokenTransfer()) {
			return true
		}
	}
	return false
}

func (bc *Blockchain) pendingNewTokenBalanceEntryCountLocked() int {
	entries := make(map[string]bool)
	for _, tx := range bc.PendingTransactions {
		if !tx.IsTokenCreate() && !tx.IsTokenTransfer() {
			continue
		}
		if tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.To).Sign() == 0 {
			entries[tx.TokenID+"\x00"+tx.To] = true
		}
	}
	return len(entries)
}

func (bc *Blockchain) pendingOutgoingCountLocked(address string) int64 {
	count := int64(0)

	for _, tx := range bc.PendingTransactions {
		if tx.From == address {
			count++
		}
	}

	return count
}

func (bc *Blockchain) nextNonceLocked(address string) int64 {
	return bc.Nonces[address] + bc.pendingOutgoingCountLocked(address) + 1
}

// GetNextNonce returns the nonce that should be used for the next transaction.
func (bc *Blockchain) GetNextNonce(address string) int64 {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if bc.Nonces == nil {
		return 1
	}
	return bc.nextNonceLocked(address)
}

// GetTransactionHistory returns transaction history for an address
func (bc *Blockchain) GetTransactionHistory(address string) []*transaction.Transaction {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	var history []*transaction.Transaction

	for _, block := range bc.Chain {
		for _, tx := range block.Transactions {
			if tx.From == address || tx.To == address {
				history = append(history, tx)
			}
		}
	}

	return history
}

// GetTransactionStatus returns pending/confirmed/final status for a transaction id.
func (bc *Blockchain) GetTransactionStatus(txID string, requiredConfirmations int64) TransactionStatus {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	status := TransactionStatus{
		ID:                    txID,
		Status:                "not_found",
		RequiredConfirmations: requiredConfirmations,
		BlockIndex:            -1,
	}

	for _, tx := range bc.PendingTransactions {
		if tx.ID == txID {
			status.Status = "pending"
			status.Found = true
			status.Transaction = tx
			return status
		}
	}

	latest := latestIndex(bc.Chain)
	for _, block := range bc.Chain {
		for _, tx := range block.Transactions {
			if tx.ID == txID {
				confirmations := latest - block.Index + 1
				status.Status = "confirmed"
				status.Found = true
				status.Confirmed = true
				status.Confirmations = confirmations
				status.Final = requiredConfirmations <= 0 || confirmations >= requiredConfirmations
				status.BlockIndex = block.Index
				status.BlockHash = block.Hash
				status.Transaction = tx
				return status
			}
		}
	}

	return status
}

// GetBlockByIndex returns a block by logical index.
func (bc *Blockchain) GetBlockByIndex(index int64) *Block {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	for _, block := range bc.Chain {
		if block.Index == index {
			return cloneBlock(block)
		}
	}
	return nil
}

// GetChainLength returns the length of the chain
func (bc *Blockchain) GetChainLength() int {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return len(bc.Chain)
}

// GetChain returns the entire chain
func (bc *Blockchain) GetChain() []*Block {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return cloneChain(bc.Chain)
}

// GetLatestIndex returns the logical chain height.
func (bc *Blockchain) GetLatestIndex() int64 {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	if len(bc.Chain) == 0 {
		return -1
	}
	return bc.Chain[len(bc.Chain)-1].Index
}

// GetPendingTransactionCount returns the number of queued transactions.
func (bc *Blockchain) GetPendingTransactionCount() int {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return len(bc.PendingTransactions)
}

// GetStateAccountCount returns the number of accounts in the in-memory state index.
func (bc *Blockchain) GetStateAccountCount() int {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return len(bc.Balances)
}

// GetTokenBalanceEntryCount returns the number of positive custom-token balances.
func (bc *Blockchain) GetTokenBalanceEntryCount() int {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	return bc.TokenBalanceEntries
}

// RebuildState rebuilds the fast balance and transaction indexes from the chain.
func (bc *Blockchain) RebuildState() {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	bc.rebuildStateLocked()
}

// ExportState returns a portable snapshot for persistence and peer sync.
func (bc *Blockchain) ExportState() StateSnapshot {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()

	chain := cloneChain(bc.Chain)

	return StateSnapshot{
		Chain:                   chain,
		NetworkID:               bc.NetworkID,
		Difficulty:              bc.Difficulty,
		PendingTransactions:     []*transaction.Transaction{},
		MiningReward:            bc.MiningReward,
		MaxBlocksInMemory:       bc.MaxBlocksInMemory,
		MaxChainBytes:           bc.MaxChainBytes,
		CheckpointKeepBlocks:    bc.CheckpointKeepBlocks,
		MaxPendingTx:            bc.MaxPendingTx,
		MaxTransactionsPerBlock: bc.MaxTransactionsPerBlock,
		AccountNonces:           map[string]int64{},
	}
}

// ReplaceStateIfNewer replaces local state with a newer valid peer snapshot.
func (bc *Blockchain) ReplaceStateIfNewer(snapshot StateSnapshot) bool {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()
	if bc.ValidatorPolicy != nil {
		return false
	}

	if snapshot.NetworkID != bc.NetworkID || snapshot.Difficulty != bc.Difficulty {
		return false
	}
	if snapshot.MaxBlocksInMemory != bc.MaxBlocksInMemory ||
		snapshot.MaxChainBytes != bc.MaxChainBytes ||
		snapshot.CheckpointKeepBlocks != bc.CheckpointKeepBlocks ||
		snapshot.MaxTransactionsPerBlock != bc.MaxTransactionsPerBlock {
		return false
	}
	if snapshot.MiningReward != 0 {
		return false
	}

	balances, chainNonces, processedTxIDs, tokenDefinitions, tokenBalances, ok := validateChainWithRules(
		snapshot.Chain,
		bc.NetworkID,
		bc.Difficulty,
		bc.MaxTransactionsPerBlock,
	)
	if !ok {
		return false
	}
	snapshotHeight := latestIndex(snapshot.Chain)
	localHeight := latestIndex(bc.Chain)
	if snapshotHeight < localHeight {
		return false
	}
	if snapshotHeight == localHeight {
		isGenesisAllocation := bc.canAssignInitialSupplyLocked() &&
			totalPositiveBalances(balances).Cmp(transaction.InitialSupplyUnits()) == 0
		if !isGenesisAllocation {
			localTip := bc.Chain[len(bc.Chain)-1]
			snapshotTip := snapshot.Chain[len(snapshot.Chain)-1]
			if snapshotTip.Hash >= localTip.Hash {
				return false
			}
		}
	}

	localPending := cloneTransactions(bc.PendingTransactions)
	localMaxBlocks := bc.MaxBlocksInMemory
	localMaxChainBytes := bc.MaxChainBytes
	localCheckpointKeep := bc.CheckpointKeepBlocks
	localMaxPending := bc.MaxPendingTx
	localMaxTxPerBlock := bc.MaxTransactionsPerBlock

	bc.Chain = cloneChain(snapshot.Chain)
	bc.MaxBlocksInMemory = localMaxBlocks
	bc.MaxChainBytes = localMaxChainBytes
	bc.CheckpointKeepBlocks = localCheckpointKeep
	bc.MaxPendingTx = localMaxPending
	bc.MaxTransactionsPerBlock = localMaxTxPerBlock
	bc.Balances = balances
	bc.Nonces = chainNonces
	bc.ProcessedTxIDs = processedTxIDs
	bc.TokenDefinitions = tokenDefinitions
	bc.TokenBalances = tokenBalances
	bc.TokenBalanceEntries = countTokenBalanceEntries(tokenBalances)
	bc.PendingTransactions = localPending
	bc.rebuildPendingIndexLocked()
	bc.compactIfNeededLocked()
	return true
}

// SetConfirmedNonces restores persisted account nonces after loading a checkpointed chain.
func (bc *Blockchain) SetConfirmedNonces(nonces map[string]int64) {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()

	if bc.Nonces == nil {
		bc.rebuildStateLocked()
	}
	bc.Nonces = make(map[string]int64, len(nonces))
	for address, nonce := range nonces {
		bc.Nonces[address] = nonce
	}
	bc.rebuildPendingIndexLocked()
}

func (bc *Blockchain) rebuildStateLocked() {
	bc.Balances = make(map[string]*big.Int)
	bc.Nonces = make(map[string]int64)
	bc.ProcessedTxIDs = make(map[string]bool)
	bc.PendingTxIDs = make(map[string]bool)
	bc.TokenDefinitions = make(map[string]TokenDefinition)
	bc.TokenBalances = make(map[string]map[string]*big.Int)
	bc.TokenBalanceEntries = 0

	for _, block := range bc.Chain {
		for _, tx := range block.Transactions {
			bc.applyTransactionLocked(tx)
		}
		if block.Type == BlockTypeCheckpoint {
			for address, nonce := range block.StateNonces {
				if nonce > bc.Nonces[address] {
					bc.Nonces[address] = nonce
				}
			}
			if len(block.StateTokens) > 0 || len(block.StateTokenBalances) > 0 {
				bc.TokenDefinitions = copyTokenDefinitions(block.StateTokens)
				bc.TokenBalances, _ = parseTokenBalancesSnapshot(block.NetworkID, block.StateTokenBalances)
				bc.TokenBalanceEntries = countTokenBalanceEntries(bc.TokenBalances)
			}
		}
	}

	bc.rebuildPendingIndexLocked()
}

func (bc *Blockchain) rebuildPendingIndexLocked() {
	bc.PendingTxIDs = make(map[string]bool)
	originalPending := bc.PendingTransactions
	bc.PendingTransactions = make([]*transaction.Transaction, 0, len(originalPending))
	filteredPending := make([]*transaction.Transaction, 0, len(originalPending))
	for _, tx := range originalPending {
		if bc.MaxPendingTx > 0 && len(filteredPending) >= bc.MaxPendingTx {
			break
		}
		candidate := bc.signedCandidate(tx)
		if candidate == nil || bc.ProcessedTxIDs[candidate.ID] || bc.PendingTxIDs[candidate.ID] {
			continue
		}
		if !bc.canQueueTransactionLocked(candidate) {
			continue
		}
		filteredPending = append(filteredPending, candidate)
		bc.PendingTransactions = filteredPending
		bc.PendingTxIDs[candidate.ID] = true
	}
	bc.PendingTransactions = filteredPending
}

func (bc *Blockchain) ensureStateLocked() {
	if bc.Balances == nil || bc.Nonces == nil || bc.ProcessedTxIDs == nil || bc.PendingTxIDs == nil || bc.TokenDefinitions == nil || bc.TokenBalances == nil {
		bc.rebuildStateLocked()
	}
}

func (bc *Blockchain) applyTransactionLocked(tx *transaction.Transaction) {
	if tx == nil {
		return
	}
	if tx.IsTokenCreate() {
		amount, ok := tx.AmountInUnits()
		if !ok {
			return
		}
		fee, ok := tx.TokenCreationFeeInUnits()
		if !ok {
			return
		}
		subBalance(bc.Balances, tx.From, fee)
		addBalance(bc.Balances, TokenCreationFeeVaultAddress, fee)
		bc.TokenDefinitions[tx.TokenID] = tokenDefinitionFromTransaction(tx)
		if tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.To).Sign() == 0 {
			bc.TokenBalanceEntries++
		}
		addTokenBalance(bc.TokenBalances, tx.TokenID, tx.To, amount)
		if tx.Nonce > bc.Nonces[tx.From] {
			bc.Nonces[tx.From] = tx.Nonce
		}
		bc.ProcessedTxIDs[tx.ID] = true
		return
	}
	if tx.IsTokenTransfer() {
		amount, ok := tx.AmountInUnits()
		if !ok {
			return
		}
		fromBalance := tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.From)
		toBalance := tokenBalanceOf(bc.TokenBalances, tx.TokenID, tx.To)
		subTokenBalance(bc.TokenBalances, tx.TokenID, tx.From, amount)
		addTokenBalance(bc.TokenBalances, tx.TokenID, tx.To, amount)
		if tx.From != tx.To {
			if toBalance.Sign() == 0 {
				bc.TokenBalanceEntries++
			}
			if fromBalance.Cmp(amount) == 0 {
				bc.TokenBalanceEntries--
			}
		}
		if tx.Nonce > bc.Nonces[tx.From] {
			bc.Nonces[tx.From] = tx.Nonce
		}
		bc.ProcessedTxIDs[tx.ID] = true
		return
	}
	if tx.From != "SYSTEM" {
		amount, ok := tx.AmountInUnits()
		if !ok {
			return
		}
		subBalance(bc.Balances, tx.From, amount)
		if tx.Nonce > bc.Nonces[tx.From] {
			bc.Nonces[tx.From] = tx.Nonce
		}
	}
	amount, ok := tx.AmountInUnits()
	if !ok {
		return
	}
	addBalance(bc.Balances, tx.To, amount)
	bc.ProcessedTxIDs[tx.ID] = true
}

func (bc *Blockchain) canApplyBlockLocked(block *Block) bool {
	balances := make(map[string]*big.Int, len(bc.Balances))
	for address, balance := range bc.Balances {
		balances[address] = cloneUnits(balance)
	}

	nonces := make(map[string]int64, len(bc.Nonces))
	for address, nonce := range bc.Nonces {
		nonces[address] = nonce
	}

	seenTxIDs := make(map[string]bool)
	for txID := range bc.ProcessedTxIDs {
		seenTxIDs[txID] = true
	}

	tokenDefinitions := copyTokenDefinitions(bc.TokenDefinitions)
	tokenBalances := copyTokenBalances(bc.TokenBalances)
	stats := &validationStats{TokenBalanceEntries: bc.TokenBalanceEntries}
	return validateBlockTransactions(block, balances, nonces, seenTxIDs, tokenDefinitions, tokenBalances, stats)
}

func (bc *Blockchain) removePendingTransactionsLocked(transactions []*transaction.Transaction) {
	minedTxIDs := make(map[string]bool, len(transactions))
	for _, tx := range transactions {
		minedTxIDs[tx.ID] = true
	}

	pending := make([]*transaction.Transaction, 0, len(bc.PendingTransactions))
	for _, tx := range bc.PendingTransactions {
		if !minedTxIDs[tx.ID] {
			pending = append(pending, tx)
		}
	}
	bc.PendingTransactions = pending
}

func (bc *Blockchain) compactIfNeededLocked() {
	overBlockLimit := bc.MaxBlocksInMemory > 0 && len(bc.Chain) > bc.MaxBlocksInMemory
	overByteLimit := bc.MaxChainBytes > 0 && bc.chainBytesLocked() > bc.MaxChainBytes
	if !overBlockLimit && !overByteLimit {
		return
	}

	keepBlocks := bc.CheckpointKeepBlocks
	if keepBlocks < 0 {
		keepBlocks = 0
	}
	if keepBlocks >= len(bc.Chain) {
		keepBlocks = len(bc.Chain) - 1
	}

	for {
		candidate := bc.buildCheckpointChainLocked(keepBlocks)
		if bc.MaxChainBytes <= 0 || chainBytes(candidate) <= bc.MaxChainBytes || keepBlocks == 0 {
			bc.Chain = candidate
			bc.rebuildStateLocked()
			fmt.Printf("Blockchain compacted into checkpoint block %d; kept %d recent blocks\n", bc.Chain[0].Index, len(bc.Chain)-1)
			return
		}
		keepBlocks = keepBlocks / 2
	}
}

func (bc *Blockchain) buildCheckpointChainLocked(keepBlocks int) []*Block {
	cut := len(bc.Chain) - keepBlocks
	if cut < 1 {
		cut = 1
	}

	prefix := bc.Chain[:cut]
	tail := append([]*Block{}, bc.Chain[cut:]...)
	prefixBalances, prefixNonces, _, prefixTokens, prefixTokenBalances := stateFromBlocks(prefix)
	cutBlock := prefix[len(prefix)-1]

	addresses := make([]string, 0, len(prefixBalances))
	for address, balance := range prefixBalances {
		if balance.Sign() > 0 {
			addresses = append(addresses, address)
		}
	}
	sort.Strings(addresses)

	snapshotTransactions := make([]*transaction.Transaction, 0, len(addresses))
	for _, address := range addresses {
		tx := transaction.NewTransactionFromUnits("SYSTEM", address, prefixBalances[address].String())
		tx.NetworkID = bc.NetworkID
		tx.ID = tx.CalculateHash()
		tx.Signature = "SYSTEM"
		snapshotTransactions = append(snapshotTransactions, tx)
	}

	checkpointBlock := NewBlock(cutBlock.Index, snapshotTransactions, "CHECKPOINT", bc.Difficulty)
	checkpointBlock.Type = BlockTypeCheckpoint
	checkpointBlock.NetworkID = bc.NetworkID
	checkpointBlock.CheckpointedHash = cutBlock.LinkHash()
	checkpointBlock.StateNonces = copyNonces(prefixNonces)
	checkpointBlock.StateTokens = copyTokenDefinitions(prefixTokens)
	checkpointBlock.StateTokenBalances = tokenBalancesToSnapshot(prefixTokenBalances)
	checkpointBlock.Hash = checkpointBlock.CalculateHash()
	return append([]*Block{checkpointBlock}, tail...)
}

func (bc *Blockchain) chainBytesLocked() int64 {
	return chainBytes(bc.Chain)
}

func chainBytes(chain []*Block) int64 {
	data, err := json.Marshal(chain)
	if err != nil {
		return 0
	}
	return int64(len(data))
}

func stateFromBlocks(blocks []*Block) (map[string]*big.Int, map[string]int64, map[string]bool, map[string]TokenDefinition, map[string]map[string]*big.Int) {
	balances := make(map[string]*big.Int)
	nonces := make(map[string]int64)
	seenTxIDs := make(map[string]bool)
	tokenDefinitions := make(map[string]TokenDefinition)
	tokenBalances := make(map[string]map[string]*big.Int)
	stats := &validationStats{}
	for _, block := range blocks {
		validateBlockTransactions(block, balances, nonces, seenTxIDs, tokenDefinitions, tokenBalances, stats)
	}
	return balances, nonces, seenTxIDs, tokenDefinitions, tokenBalances
}

func copyNonces(nonces map[string]int64) map[string]int64 {
	if nonces == nil {
		return nil
	}
	copied := make(map[string]int64, len(nonces))
	for address, nonce := range nonces {
		copied[address] = nonce
	}
	return copied
}

func validateBlockTransactions(block *Block, balances map[string]*big.Int, nonces map[string]int64, seenTxIDs map[string]bool, tokenDefinitions map[string]TokenDefinition, tokenBalances map[string]map[string]*big.Int, stats *validationStats) bool {
	if block == nil {
		return false
	}
	if block.Type == BlockTypeCheckpoint && !validateCheckpointEnvelope(block) {
		return false
	}

	systemTxCount := 0
	if stats == nil {
		stats = &validationStats{TokenBalanceEntries: countTokenBalanceEntries(tokenBalances)}
	}
	for _, tx := range block.Transactions {
		if tx == nil || tx.NetworkID != block.NetworkID || !tx.IsValid() || seenTxIDs[tx.ID] {
			return false
		}
		amount, ok := tx.AmountInUnits()
		if !ok || amount.Sign() <= 0 {
			return false
		}
		if tx.From == "SYSTEM" {
			systemTxCount++
			if !isAllowedSystemTransaction(block, tx, amount, systemTxCount, balances) {
				return false
			}
		}

		switch {
		case tx.IsTokenCreate():
			if tx.From == "SYSTEM" || tx.To != tx.From {
				return false
			}
			if _, exists := tokenDefinitions[tx.TokenID]; exists {
				return false
			}
			if tx.Nonce != nonces[tx.From]+1 {
				return false
			}
			expectedFee := TokenCreationFeeUnitsForCount(len(tokenDefinitions))
			fee, ok := tx.TokenCreationFeeInUnits()
			if !ok || fee.Cmp(expectedFee) != 0 {
				return false
			}
			if balanceOf(balances, tx.From).Cmp(expectedFee) < 0 {
				return false
			}
			subBalance(balances, tx.From, expectedFee)
			addBalance(balances, TokenCreationFeeVaultAddress, expectedFee)
			tokenDefinitions[tx.TokenID] = tokenDefinitionFromTransaction(tx)
			if tokenBalanceOf(tokenBalances, tx.TokenID, tx.To).Sign() == 0 {
				stats.TokenBalanceEntries++
			}
			addTokenBalance(tokenBalances, tx.TokenID, tx.To, amount)
			nonces[tx.From] = tx.Nonce
		case tx.IsTokenTransfer():
			if tx.From == "SYSTEM" {
				return false
			}
			if _, exists := tokenDefinitions[tx.TokenID]; !exists {
				return false
			}
			if tokenBalanceOf(tokenBalances, tx.TokenID, tx.From).Cmp(amount) < 0 {
				return false
			}
			if tx.Nonce != nonces[tx.From]+1 {
				return false
			}
			fromBalance := tokenBalanceOf(tokenBalances, tx.TokenID, tx.From)
			toBalance := tokenBalanceOf(tokenBalances, tx.TokenID, tx.To)
			subTokenBalance(tokenBalances, tx.TokenID, tx.From, amount)
			addTokenBalance(tokenBalances, tx.TokenID, tx.To, amount)
			if tx.From != tx.To {
				if toBalance.Sign() == 0 {
					stats.TokenBalanceEntries++
				}
				if fromBalance.Cmp(amount) == 0 {
					stats.TokenBalanceEntries--
				}
			}
			nonces[tx.From] = tx.Nonce
		default:
			if tx.From != "SYSTEM" && balanceOf(balances, tx.From).Cmp(amount) < 0 {
				return false
			}
			if tx.From != "SYSTEM" && tx.Nonce != nonces[tx.From]+1 {
				return false
			}
			if tx.From != "SYSTEM" {
				subBalance(balances, tx.From, amount)
				nonces[tx.From] = tx.Nonce
			}
			addBalance(balances, tx.To, amount)
		}
		seenTxIDs[tx.ID] = true
		if !stateLimitsValid(balances, nonces, tokenDefinitions, stats.TokenBalanceEntries) {
			return false
		}
	}
	if block.Type == BlockTypeCheckpoint {
		for address, nonce := range block.StateNonces {
			nonces[address] = nonce
		}
		if len(block.StateTokens) > 0 || len(block.StateTokenBalances) > 0 {
			checkpointTokenBalances, ok := parseTokenBalancesSnapshot(block.NetworkID, block.StateTokenBalances)
			if !ok || !validateTokenStateForNetwork(block.NetworkID, block.StateTokens, checkpointTokenBalances) {
				return false
			}
			replaceTokenDefinitions(tokenDefinitions, block.StateTokens)
			replaceTokenBalances(tokenBalances, checkpointTokenBalances)
			stats.TokenBalanceEntries = countTokenBalanceEntries(tokenBalances)
		}
	}
	if totalPositiveBalances(balances).Cmp(transaction.InitialSupplyUnits()) > 0 {
		return false
	}
	return stateLimitsValid(balances, nonces, tokenDefinitions, stats.TokenBalanceEntries) &&
		validateTokenStateForNetwork(block.NetworkID, tokenDefinitions, tokenBalances)
}

func validateChainWithRules(chain []*Block, expectedNetworkID string, expectedDifficulty int, maxTransactionsPerBlock int) (map[string]*big.Int, map[string]int64, map[string]bool, map[string]TokenDefinition, map[string]map[string]*big.Int, bool) {
	balances := make(map[string]*big.Int)
	nonces := make(map[string]int64)
	seenTxIDs := make(map[string]bool)
	tokenDefinitions := make(map[string]TokenDefinition)
	tokenBalances := make(map[string]map[string]*big.Int)
	stats := &validationStats{}

	if len(chain) == 0 {
		return nil, nil, nil, nil, nil, false
	}
	if expectedNetworkID == "" || expectedDifficulty < 1 || expectedDifficulty > 64 {
		return nil, nil, nil, nil, nil, false
	}

	for i, block := range chain {
		if block == nil ||
			block.NetworkID != expectedNetworkID ||
			block.Difficulty != expectedDifficulty ||
			block.Nonce < 0 ||
			block.Timestamp < 0 ||
			!isCanonicalHash(block.Hash) ||
			block.Hash != block.CalculateHash() {
			return nil, nil, nil, nil, nil, false
		}
		if block.Type != BlockTypeCheckpoint &&
			maxTransactionsPerBlock > 0 &&
			len(block.Transactions) > maxTransactionsPerBlock {
			return nil, nil, nil, nil, nil, false
		}
		for _, tx := range block.Transactions {
			if tx == nil || tx.NetworkID != expectedNetworkID {
				return nil, nil, nil, nil, nil, false
			}
		}
		if i == 0 {
			switch block.Type {
			case "":
				if block.Index != 0 ||
					block.PreviousHash != "0" ||
					block.CheckpointedHash != "" ||
					len(block.StateNonces) != 0 ||
					len(block.StateTokens) != 0 ||
					len(block.StateTokenBalances) != 0 {
					return nil, nil, nil, nil, nil, false
				}
			case BlockTypeCheckpoint:
				if !validateCheckpointEnvelope(block) {
					return nil, nil, nil, nil, nil, false
				}
			default:
				return nil, nil, nil, nil, nil, false
			}
		} else {
			previousBlock := chain[i-1]
			if previousBlock.Index == int64(^uint64(0)>>1) ||
				block.Type != "" ||
				block.Index != previousBlock.Index+1 ||
				block.PreviousHash != previousBlock.LinkHash() ||
				block.CheckpointedHash != "" ||
				len(block.StateNonces) != 0 ||
				len(block.StateTokens) != 0 ||
				len(block.StateTokenBalances) != 0 ||
				!hasLeadingZeros(block.Hash, expectedDifficulty) {
				return nil, nil, nil, nil, nil, false
			}
		}
		if !validateBlockTransactions(block, balances, nonces, seenTxIDs, tokenDefinitions, tokenBalances, stats) {
			return nil, nil, nil, nil, nil, false
		}
	}

	return balances, nonces, seenTxIDs, tokenDefinitions, tokenBalances, true
}

func validateCheckpointEnvelope(block *Block) bool {
	if block == nil ||
		block.Type != BlockTypeCheckpoint ||
		block.Index < 0 ||
		block.PreviousHash != "CHECKPOINT" ||
		!isCanonicalHash(block.CheckpointedHash) {
		return false
	}
	if len(block.Transactions) > MaxNativeBalanceAccounts ||
		len(block.StateNonces) > MaxNonceAccounts ||
		len(block.StateTokens) > MaxTokenDefinitions {
		return false
	}

	seenAddresses := make(map[string]bool, len(block.Transactions))
	for _, tx := range block.Transactions {
		if tx == nil ||
			tx.From != "SYSTEM" ||
			!tx.IsTEONTransfer() ||
			tx.Nonce != 0 ||
			(tx.To != TokenCreationFeeVaultAddress && !transaction.IsAddressForNetwork(block.NetworkID, tx.To)) ||
			seenAddresses[tx.To] {
			return false
		}
		seenAddresses[tx.To] = true
	}
	for address, nonce := range block.StateNonces {
		if !transaction.IsAddressForNetwork(block.NetworkID, address) || nonce < 0 {
			return false
		}
	}
	return true
}

func stateLimitsValid(balances map[string]*big.Int, nonces map[string]int64, tokens map[string]TokenDefinition, tokenBalanceEntries int) bool {
	return len(balances) <= MaxNativeBalanceAccounts &&
		len(nonces) <= MaxNonceAccounts &&
		len(tokens) <= MaxTokenDefinitions &&
		tokenBalanceEntries >= 0 &&
		tokenBalanceEntries <= MaxTokenBalanceEntries
}

func isAllowedSystemTransaction(
	block *Block,
	tx *transaction.Transaction,
	amount *big.Int,
	systemTxCount int,
	balances map[string]*big.Int,
) bool {
	if block.Type == BlockTypeCheckpoint {
		return true
	}
	return systemTxCount == 1 &&
		transaction.IsAddressForNetwork(block.NetworkID, tx.To) &&
		amount.Cmp(transaction.InitialSupplyUnits()) == 0 &&
		totalPositiveBalances(balances).Sign() == 0
}

func balanceOf(balances map[string]*big.Int, address string) *big.Int {
	if balance, ok := balances[address]; ok && balance != nil {
		return cloneUnits(balance)
	}
	return big.NewInt(0)
}

func addBalance(balances map[string]*big.Int, address string, amount *big.Int) {
	current := balanceOf(balances, address)
	current.Add(current, amount)
	balances[address] = current
}

func subBalance(balances map[string]*big.Int, address string, amount *big.Int) {
	current := balanceOf(balances, address)
	current.Sub(current, amount)
	if current.Sign() == 0 {
		delete(balances, address)
		return
	}
	balances[address] = current
}

func tokenDefinitionFromTransaction(tx *transaction.Transaction) TokenDefinition {
	return TokenDefinition{
		ID:               tx.TokenID,
		NetworkID:        tx.NetworkID,
		Name:             tx.TokenName,
		Symbol:           tx.TokenSymbol,
		Decimals:         tx.TokenDecimals,
		Creator:          tx.From,
		TotalSupplyUnits: tx.AmountUnits,
		CreatedAt:        tx.Timestamp,
	}
}

func tokenBalanceOf(balances map[string]map[string]*big.Int, tokenID string, address string) *big.Int {
	if tokenBalances, ok := balances[tokenID]; ok && tokenBalances != nil {
		if balance, ok := tokenBalances[address]; ok && balance != nil {
			return cloneUnits(balance)
		}
	}
	return big.NewInt(0)
}

func addTokenBalance(balances map[string]map[string]*big.Int, tokenID string, address string, amount *big.Int) {
	if balances[tokenID] == nil {
		balances[tokenID] = make(map[string]*big.Int)
	}
	current := tokenBalanceOf(balances, tokenID, address)
	current.Add(current, amount)
	balances[tokenID][address] = current
}

func subTokenBalance(balances map[string]map[string]*big.Int, tokenID string, address string, amount *big.Int) {
	if balances[tokenID] == nil {
		balances[tokenID] = make(map[string]*big.Int)
	}
	current := tokenBalanceOf(balances, tokenID, address)
	current.Sub(current, amount)
	if current.Sign() == 0 {
		delete(balances[tokenID], address)
		return
	}
	balances[tokenID][address] = current
}

func countTokenBalanceEntries(balances map[string]map[string]*big.Int) int {
	count := 0
	for _, tokenBalances := range balances {
		count += len(tokenBalances)
	}
	return count
}

func copyTokenDefinitions(tokens map[string]TokenDefinition) map[string]TokenDefinition {
	copied := make(map[string]TokenDefinition, len(tokens))
	for tokenID, token := range tokens {
		copied[tokenID] = token
	}
	return copied
}

func copyTokenBalances(balances map[string]map[string]*big.Int) map[string]map[string]*big.Int {
	copied := make(map[string]map[string]*big.Int, len(balances))
	for tokenID, tokenBalances := range balances {
		copied[tokenID] = make(map[string]*big.Int, len(tokenBalances))
		for address, balance := range tokenBalances {
			copied[tokenID][address] = cloneUnits(balance)
		}
	}
	return copied
}

func tokenBalancesToSnapshot(balances map[string]map[string]*big.Int) map[string]map[string]string {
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

func parseTokenBalancesSnapshot(networkID string, snapshot map[string]map[string]string) (map[string]map[string]*big.Int, bool) {
	balances := make(map[string]map[string]*big.Int, len(snapshot))
	for tokenID, tokenBalances := range snapshot {
		if !transaction.IsTokenID(tokenID) {
			return nil, false
		}
		for address, rawBalance := range tokenBalances {
			balance, ok := transaction.ParseUnits(rawBalance)
			if !ok || balance.Sign() <= 0 || !transaction.IsAddressForNetwork(networkID, address) {
				return nil, false
			}
			if balances[tokenID] == nil {
				balances[tokenID] = make(map[string]*big.Int)
			}
			balances[tokenID][address] = balance
		}
	}
	return balances, true
}

func replaceTokenDefinitions(target map[string]TokenDefinition, source map[string]TokenDefinition) {
	for tokenID := range target {
		delete(target, tokenID)
	}
	for tokenID, token := range source {
		target[tokenID] = token
	}
}

func replaceTokenBalances(target map[string]map[string]*big.Int, source map[string]map[string]*big.Int) {
	for tokenID := range target {
		delete(target, tokenID)
	}
	for tokenID, tokenBalances := range source {
		target[tokenID] = make(map[string]*big.Int, len(tokenBalances))
		for address, balance := range tokenBalances {
			target[tokenID][address] = cloneUnits(balance)
		}
	}
}

func cloneUnits(value *big.Int) *big.Int {
	if value == nil {
		return big.NewInt(0)
	}
	return new(big.Int).Set(value)
}

func totalPositiveBalances(balances map[string]*big.Int) *big.Int {
	total := big.NewInt(0)
	for _, balance := range balances {
		if balance != nil && balance.Sign() > 0 {
			total.Add(total, balance)
		}
	}
	return total
}

func validateTokenStateForNetwork(networkID string, tokens map[string]TokenDefinition, balances map[string]map[string]*big.Int) bool {
	for tokenID, token := range tokens {
		if token.ID != tokenID ||
			token.NetworkID == "" ||
			(networkID != "" && token.NetworkID != networkID) ||
			!transaction.IsAddressForNetwork(token.NetworkID, token.Creator) ||
			!transaction.IsTokenMetadata(token.Name, token.Symbol, token.Decimals) {
			return false
		}
		supply, ok := transaction.ParseUnits(token.TotalSupplyUnits)
		if !ok || supply.Sign() <= 0 {
			return false
		}
		definitionTx := &transaction.Transaction{
			Type:          transaction.TransactionTypeTokenCreate,
			NetworkID:     token.NetworkID,
			From:          token.Creator,
			To:            token.Creator,
			AmountUnits:   supply.String(),
			TokenID:       token.ID,
			TokenName:     token.Name,
			TokenSymbol:   token.Symbol,
			TokenDecimals: token.Decimals,
			Timestamp:     token.CreatedAt,
		}
		if definitionTx.CalculateTokenID() != token.ID {
			return false
		}
		total := big.NewInt(0)
		for address, balance := range balances[tokenID] {
			if !transaction.IsAddressForNetwork(token.NetworkID, address) || balance == nil || balance.Sign() <= 0 {
				return false
			}
			total.Add(total, balance)
		}
		if total.Cmp(supply) != 0 {
			return false
		}
	}
	for tokenID := range balances {
		if _, exists := tokens[tokenID]; !exists {
			return false
		}
	}
	return true
}

func latestIndex(chain []*Block) int64 {
	if len(chain) == 0 {
		return -1
	}
	return chain[len(chain)-1].Index
}

func hasLeadingZeros(hash string, count int) bool {
	if count <= 0 {
		return true
	}
	if len(hash) < count {
		return false
	}
	return strings.HasPrefix(hash, strings.Repeat("0", count))
}

func isCanonicalHash(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func cloneTransaction(tx *transaction.Transaction) *transaction.Transaction {
	if tx == nil {
		return nil
	}
	copyTx := *tx
	return &copyTx
}

func cloneTransactions(transactions []*transaction.Transaction) []*transaction.Transaction {
	cloned := make([]*transaction.Transaction, len(transactions))
	for i, tx := range transactions {
		cloned[i] = cloneTransaction(tx)
	}
	return cloned
}

func cloneBlock(block *Block) *Block {
	if block == nil {
		return nil
	}
	copyBlock := *block
	copyBlock.Transactions = cloneTransactions(block.Transactions)
	copyBlock.StateNonces = copyNonces(block.StateNonces)
	copyBlock.StateTokens = copyTokenDefinitions(block.StateTokens)
	if block.StateTokenBalances != nil {
		copyBlock.StateTokenBalances = make(map[string]map[string]string, len(block.StateTokenBalances))
		for tokenID, balances := range block.StateTokenBalances {
			copyBlock.StateTokenBalances[tokenID] = make(map[string]string, len(balances))
			for address, balance := range balances {
				copyBlock.StateTokenBalances[tokenID][address] = balance
			}
		}
	}
	return &copyBlock
}

func cloneChain(chain []*Block) []*Block {
	cloned := make([]*Block, len(chain))
	for i, block := range chain {
		cloned[i] = cloneBlock(block)
	}
	return cloned
}
