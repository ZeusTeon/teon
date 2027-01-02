package blockchain

import (
	"encoding/hex"
	"math/big"
	"testing"

	"teon.network/transaction"
	"teon.network/wallet"
)

func TestHybridCheckpointPreservesSupplyTokensAndNonce(t *testing.T) {
	t.Setenv("TEON_NETWORK_ID", transaction.HybridTestNetwork)
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 2
	bc.CheckpointKeepBlocks = 0
	alice, err := wallet.CreateHybridTestWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateHybridTestWallet("bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bc.AssignInitialSupply(testAddress(t, "legacy")); ok {
		t.Fatal("legacy treasury accepted")
	}
	assignInitialSupply(t, bc, alice.PublicKey)
	commit := func(tx *transaction.Transaction) {
		t.Helper()
		tx.Nonce = bc.GetNextNonce(alice.PublicKey)
		if err := alice.SignTransaction(tx); err != nil || !bc.AddTransaction(tx) {
			t.Fatalf("could not queue hybrid transfer: %v", err)
		}
		height := bc.GetLatestIndex() + 1
		if _, err := bc.FinalizeConsensusBlock(height, height); err != nil {
			t.Fatal(err)
		}
	}
	issue := transaction.NewTokenCreateTransaction(alice.PublicKey, "Hybrid Token", "HYB", "500", 0)
	setTokenCreationFee(bc, issue)
	commit(issue)
	send := transaction.NewTokenTransferTransaction(alice.PublicKey, bob.PublicKey, issue.TokenID, "15")
	commit(send)
	if bc.GetChainLength() != 1 || !bc.IsChainValid() {
		t.Fatal("invalid checkpoint")
	}
	bc.RebuildState()
	if bc.GetNextNonce(alice.PublicKey) != 3 || bc.AddTransaction(send) || bc.QueueInitialSupply(bob.PublicKey) {
		t.Fatal("checkpoint allowed replay or reissuance")
	}
	if bc.GetTokenBalanceUnits(issue.TokenID, alice.PublicKey) != "485" ||
		bc.GetTokenBalanceUnits(issue.TokenID, bob.PublicKey) != "15" ||
		totalPositiveBalances(bc.Balances).Cmp(transaction.InitialSupplyUnits()) != 0 {
		t.Fatal("checkpoint changed supply or balances")
	}
}

func TestCheckCommittedMatchesIsolatedQueue(t *testing.T) {
	bc := NewBlockchain()
	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	assignInitialSupply(t, bc, alice.PublicKey)
	bob := testAddress(t, "bob")
	compare := func(tx *transaction.Transaction, want bool) {
		t.Helper()
		if got := bc.CheckCommittedTransaction(tx); got != want || got != bc.CloneCommitted().AddTransaction(tx) {
			t.Fatalf("committed check disagrees with proposed transaction: got %t, want %t", got, want)
		}
	}
	transfer := transaction.NewTransactionFromUnits(alice.PublicKey, bob, "5")
	transfer.Nonce = 1
	if err := alice.SignTransaction(transfer); err != nil {
		t.Fatal(err)
	}
	compare(transfer, true)
	if !bc.AddTransaction(transfer) {
		t.Fatal("committed check changed state")
	}
	compare(transfer, true) // the ABCI mempool must not include local pending transactions
	if _, err := bc.FinalizeConsensusBlock(1, 100); err != nil {
		t.Fatal(err)
	}
	compare(transfer, false)
	for _, amount := range []string{"1", transaction.InitialSupplyUnitsString} {
		tx := transaction.NewTransactionFromUnits(alice.PublicKey, bob, amount)
		tx.Nonce = 2
		if err := alice.SignTransaction(tx); err != nil {
			t.Fatal(err)
		}
		compare(tx, amount == "1")
	}
	issue := transaction.NewTokenCreateTransaction(alice.PublicKey, "Token", "TKN", "500", 0)
	setTokenCreationFee(bc, issue)
	issue.Nonce = 2
	if err := alice.SignTransaction(issue); err != nil {
		t.Fatal(err)
	}
	compare(issue, true)
	if !bc.AddTransaction(issue) {
		t.Fatal("failed to queue token")
	}
	if _, err := bc.FinalizeConsensusBlock(2, 101); err != nil {
		t.Fatal(err)
	}
	for _, amount := range []string{"500", "501"} {
		tx := transaction.NewTokenTransferTransaction(alice.PublicKey, bob, issue.TokenID, amount)
		tx.Nonce = 3
		if err := alice.SignTransaction(tx); err != nil {
			t.Fatal(err)
		}
		compare(tx, amount == "500")
	}
}

func BenchmarkCommittedCheck(b *testing.B) {
	bc := NewBlockchain()
	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		b.Fatal(err)
	}
	if _, ok := bc.AssignInitialSupply(alice.PublicKey); !ok {
		b.Fatal("allocation failed")
	}
	tx := transaction.NewTransactionFromUnits(alice.PublicKey, alice.PublicKey, "1")
	tx.Nonce = 1
	if err := alice.SignTransaction(tx); err != nil {
		b.Fatal(err)
	}
	// Synthetic empty history isolates the cost of copying old blocks, not consensus.
	for i := 1; i < 10000; i++ {
		bc.Chain = append(bc.Chain, &Block{Index: int64(i)})
	}
	b.Run("copy-history", func(b *testing.B) {
		for b.Loop() {
			if !bc.CloneCommitted().AddTransaction(tx) {
				b.Fatal("rejected")
			}
		}
	})
	b.Run("committed-index", func(b *testing.B) {
		for b.Loop() {
			if !bc.CheckCommittedTransaction(tx) {
				b.Fatal("rejected")
			}
		}
	})
}

func TestCheckpointCompactionPreservesBalances(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 2
	bc.CheckpointKeepBlocks = 0

	miner := testAddress(t, "miner")
	assignInitialSupply(t, bc, miner)
	bc.MinePendingTransactions(miner)
	bc.MinePendingTransactions(miner)

	if got := bc.GetChainLength(); got != 1 {
		t.Fatalf("expected compacted chain length 1, got %d", got)
	}

	if got := bc.GetBalanceUnits(miner); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("expected miner initial supply, got %s", got)
	}

	if !bc.IsChainValid() {
		t.Fatal("expected compacted chain to be valid")
	}
}

func TestCheckpointCompactionByChainBytes(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0
	bc.MaxChainBytes = 1

	miner := testAddress(t, "miner")
	assignInitialSupply(t, bc, miner)
	bc.MinePendingTransactions(miner)

	if got := bc.GetChainLength(); got != 1 {
		t.Fatalf("expected byte-triggered compacted chain length 1, got %d", got)
	}
	if got := bc.GetBalanceUnits(miner); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("expected miner initial supply, got %s", got)
	}
}

func TestTransactionsRequireNextNonceAndRejectDuplicates(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	tx := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 3)
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}

	if !bc.AddTransaction(tx) {
		t.Fatal("expected transaction to be accepted")
	}
	if bc.AddTransaction(tx) {
		t.Fatal("expected duplicate transaction to be rejected")
	}

	bc.MinePendingTransactions(alice.PublicKey)
	if got := bc.GetBalance(bob.PublicKey); got != 3 {
		t.Fatalf("expected bob balance 3, got %f", got)
	}
	if got := bc.GetNextNonce(alice.PublicKey); got != 2 {
		t.Fatalf("expected alice next nonce 2, got %d", got)
	}
}

func TestCheckpointPreservesNonceReplayProtection(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 2
	bc.CheckpointKeepBlocks = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)
	bc.MinePendingTransactions(alice.PublicKey)

	tx := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 1)
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx) {
		t.Fatal("expected transaction to be accepted")
	}

	bc.MinePendingTransactions(alice.PublicKey)
	if got := bc.GetChainLength(); got != 1 {
		t.Fatalf("expected compacted chain length 1, got %d", got)
	}
	if got := bc.GetNextNonce(alice.PublicKey); got != 2 {
		t.Fatalf("expected alice next nonce 2 after checkpoint, got %d", got)
	}
	if bc.AddTransaction(tx) {
		t.Fatal("expected replayed transaction to be rejected after checkpoint")
	}
}

func TestCheckpointKeepsRecentBlocks(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 3
	bc.CheckpointKeepBlocks = 2

	miner := testAddress(t, "miner")
	assignInitialSupply(t, bc, miner)
	bc.MinePendingTransactions(miner)
	bc.MinePendingTransactions(miner)
	bc.MinePendingTransactions(miner)

	if got := bc.GetChainLength(); got != 3 {
		t.Fatalf("expected checkpoint plus two recent blocks, got %d blocks", got)
	}
	if bc.Chain[0].Type != BlockTypeCheckpoint {
		t.Fatalf("expected first block to be checkpoint, got %q", bc.Chain[0].Type)
	}
	if !bc.IsChainValid() {
		t.Fatal("expected checkpointed chain with tail to be valid")
	}
	if got := bc.GetBalanceUnits(miner); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("expected miner initial supply, got %s", got)
	}
}

func TestTransactionStatusConfirmations(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	tx := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 2)
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx) {
		t.Fatal("expected transaction to be accepted")
	}

	pending := bc.GetTransactionStatus(tx.ID, 2)
	if pending.Status != "pending" || pending.Confirmed {
		t.Fatalf("expected pending status, got %+v", pending)
	}

	bc.MinePendingTransactions(alice.PublicKey)
	confirmed := bc.GetTransactionStatus(tx.ID, 2)
	if confirmed.Status != "confirmed" || confirmed.Confirmations != 1 || confirmed.Final {
		t.Fatalf("expected one non-final confirmation, got %+v", confirmed)
	}

	bc.MinePendingTransactions(alice.PublicKey)
	final := bc.GetTransactionStatus(tx.ID, 2)
	if !final.Final || final.Confirmations != 2 {
		t.Fatalf("expected final transaction with two confirmations, got %+v", final)
	}
}

func TestRejectsWrongNetworkID(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	tx := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 1)
	tx.NetworkID = "wrong-network"
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}

	if bc.AddTransaction(tx) {
		t.Fatal("expected wrong-network transaction to be rejected")
	}
}

func TestBalancesUseAtomicUnits(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	tx1 := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 0.1)
	tx1.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx1); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx1) {
		t.Fatal("expected first transaction to be accepted")
	}

	tx2 := transaction.NewTransaction(alice.PublicKey, bob.PublicKey, 0.2)
	tx2.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx2); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx2) {
		t.Fatal("expected second transaction to be accepted")
	}

	bc.MinePendingTransactions(alice.PublicKey)
	if got := bc.GetBalanceUnits(bob.PublicKey); got != "30000000" {
		t.Fatalf("expected bob balance to be 30000000 atomic units, got %s", got)
	}
}

func TestInitialSupplyCanOnlyBeAssignedOnce(t *testing.T) {
	bc := NewBlockchain()

	first, err := wallet.CreateWallet("first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := wallet.CreateWallet("second")
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := bc.AssignInitialSupply(first.PublicKey); !ok {
		t.Fatal("expected first initial supply assignment")
	}
	if _, ok := bc.AssignInitialSupply(second.PublicKey); ok {
		t.Fatal("expected second initial supply assignment to be rejected")
	}
	if got := bc.GetBalanceUnits(first.PublicKey); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("expected first wallet fixed supply, got %s", got)
	}
	if got := bc.GetBalanceUnits(second.PublicKey); got != "0" {
		t.Fatalf("expected second wallet zero balance, got %s", got)
	}
}

func TestStateHashIgnoresEmptyConsensusBlocks(t *testing.T) {
	bc := NewBlockchain()
	before := hex.EncodeToString(bc.StateHash())

	if _, err := bc.FinalizeConsensusBlock(1, 1_700_000_000); err != nil {
		t.Fatalf("finalize empty consensus block: %v", err)
	}
	after := hex.EncodeToString(bc.StateHash())
	if after != before {
		t.Fatalf("empty consensus block changed state hash: before=%s after=%s", before, after)
	}
}

func TestStateHashChangesAfterConsensusInitialSupply(t *testing.T) {
	bc := NewBlockchain()
	recipient := testAddress(t, "consensus-genesis")
	before := hex.EncodeToString(bc.StateHash())

	if !bc.QueueInitialSupply(recipient) {
		t.Fatal("queue initial supply")
	}
	if _, err := bc.FinalizeConsensusBlock(1, 1_700_000_000); err != nil {
		t.Fatalf("finalize initial supply block: %v", err)
	}
	after := hex.EncodeToString(bc.StateHash())
	if after == before {
		t.Fatal("initial supply did not change state hash")
	}
	if got := bc.GetBalanceUnits(recipient); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("initial supply balance = %s", got)
	}
}

func TestRejectsInflatedSystemTransaction(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	minter := testAddress(t, "minter")
	assignInitialSupply(t, bc, minter)

	inflated := transaction.NewTransactionFromUnits("SYSTEM", minter, "1")
	inflated.NetworkID = bc.NetworkID
	inflated.Signature = "SYSTEM"
	inflated.ID = inflated.CalculateHash()

	latest := bc.GetLatestBlock()
	block := NewBlock(latest.Index+1, []*transaction.Transaction{inflated}, latest.LinkHash(), bc.Difficulty)
	block.NetworkID = bc.NetworkID
	block.MineBlock(bc.Difficulty)

	if bc.AddBlock(block) {
		t.Fatal("expected non-genesis system mint to be rejected")
	}
}

func TestCustomTokenCreateAndTransfer(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "Alice Dollar", "ALD", "1000000", 2)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	setTokenCreationFee(bc, createTx)
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(createTx) {
		t.Fatal("expected token creation to be accepted")
	}
	bc.MinePendingTransactions(alice.PublicKey)

	token, ok := bc.GetToken(createTx.TokenID)
	if !ok {
		t.Fatal("expected token metadata")
	}
	if token.Symbol != "ALD" || token.TotalSupplyUnits != "1000000" {
		t.Fatalf("unexpected token metadata: %+v", token)
	}
	if got := bc.GetTokenBalanceUnits(createTx.TokenID, alice.PublicKey); got != "1000000" {
		t.Fatalf("expected alice token supply, got %s", got)
	}

	transferTx := transaction.NewTokenTransferTransaction(alice.PublicKey, bob.PublicKey, createTx.TokenID, "2500")
	transferTx.NetworkID = bc.NetworkID
	transferTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(transferTx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(transferTx) {
		t.Fatal("expected token transfer to be accepted")
	}
	bc.MinePendingTransactions(alice.PublicKey)

	if got := bc.GetTokenBalanceUnits(createTx.TokenID, alice.PublicKey); got != "997500" {
		t.Fatalf("expected alice token balance 997500, got %s", got)
	}
	if got := bc.GetTokenBalanceUnits(createTx.TokenID, bob.PublicKey); got != "2500" {
		t.Fatalf("expected bob token balance 2500, got %s", got)
	}
}

func TestRejectsOverspentCustomTokenTransfer(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "Tiny Token", "TINY", "10", 0)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	setTokenCreationFee(bc, createTx)
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(createTx) {
		t.Fatal("expected token creation to be accepted")
	}
	bc.MinePendingTransactions(alice.PublicKey)

	transferTx := transaction.NewTokenTransferTransaction(alice.PublicKey, bob.PublicKey, createTx.TokenID, "11")
	transferTx.NetworkID = bc.NetworkID
	transferTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(transferTx); err != nil {
		t.Fatal(err)
	}
	if bc.AddTransaction(transferTx) {
		t.Fatal("expected overspent token transfer to be rejected")
	}
}

func TestCheckpointPreservesCustomTokens(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 2
	bc.CheckpointKeepBlocks = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}

	assignInitialSupply(t, bc, alice.PublicKey)

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "Checkpoint Token", "CHK", "500", 0)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	setTokenCreationFee(bc, createTx)
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(createTx) {
		t.Fatal("expected token creation to be accepted")
	}
	bc.MinePendingTransactions(alice.PublicKey)
	bc.MinePendingTransactions(alice.PublicKey)

	if got := bc.GetChainLength(); got != 1 {
		t.Fatalf("expected compacted chain length 1, got %d", got)
	}
	if _, ok := bc.GetToken(createTx.TokenID); !ok {
		t.Fatal("expected token metadata after checkpoint")
	}
	if got := bc.GetTokenBalanceUnits(createTx.TokenID, alice.PublicKey); got != "500" {
		t.Fatalf("expected token balance after checkpoint, got %s", got)
	}
	if !bc.IsChainValid() {
		t.Fatal("expected checkpointed token chain to be valid")
	}
}

func TestTokenCreationFeeMovesTEONToVault(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	assignInitialSupply(t, bc, alice.PublicKey)

	if got := bc.GetNextTokenCreationFeeUnits(); got != "10000000000" {
		t.Fatalf("expected first token creation fee 10000000000 units, got %s", got)
	}

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "Fee Token", "FEE", "1000", 0)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	setTokenCreationFee(bc, createTx)
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(createTx) {
		t.Fatal("expected token creation to be accepted")
	}

	if got := bc.GetAvailableBalanceUnits(alice.PublicKey); got != subUnits(transaction.InitialSupplyUnitsString, "10000000000") {
		t.Fatalf("expected pending fee to reduce available balance, got %s", got)
	}

	bc.MinePendingTransactions(alice.PublicKey)

	if got := bc.GetBalanceUnits(blockchainFeeVaultAddressForTest()); got != "10000000000" {
		t.Fatalf("expected fee vault balance 10000000000 units, got %s", got)
	}
	if got := bc.GetBalanceUnits(alice.PublicKey); got != subUnits(transaction.InitialSupplyUnitsString, "10000000000") {
		t.Fatalf("expected alice balance minus fee, got %s", got)
	}
	if got := bc.GetNextTokenCreationFeeUnits(); got != "20000000000" {
		t.Fatalf("expected second token creation fee 20000000000 units, got %s", got)
	}
	if !bc.IsChainValid() {
		t.Fatal("expected chain with token creation fee to be valid")
	}
}

func TestRejectsTokenCreationWithWrongTEONFee(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	assignInitialSupply(t, bc, alice.PublicKey)

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "Wrong Fee Token", "BADFEE", "1000", 0)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	createTx.TokenCreationFeeUnits = "1"
	createTx.TokenCreationFee = transaction.AmountFromUnits("1")
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if bc.AddTransaction(createTx) {
		t.Fatal("expected token creation with wrong TEON fee to be rejected")
	}
}

func TestRejectsTokenCreationWithoutTEONBalance(t *testing.T) {
	bc := NewBlockchain()
	bc.MaxBlocksInMemory = 0

	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}

	createTx := transaction.NewTokenCreateTransaction(alice.PublicKey, "No Balance Token", "NOBAL", "1000", 0)
	createTx.NetworkID = bc.NetworkID
	createTx.Nonce = bc.GetNextNonce(alice.PublicKey)
	setTokenCreationFee(bc, createTx)
	if err := alice.SignTransaction(createTx); err != nil {
		t.Fatal(err)
	}
	if bc.AddTransaction(createTx) {
		t.Fatal("expected token creation without TEON balance to be rejected")
	}
}

func TestRejectsIncomingCheckpointBlock(t *testing.T) {
	bc := NewBlockchain()
	latest := bc.GetLatestBlock()
	block := NewBlock(latest.Index+1, []*transaction.Transaction{}, latest.LinkHash(), bc.Difficulty)
	block.NetworkID = bc.NetworkID
	block.Type = BlockTypeCheckpoint
	block.CheckpointedHash = latest.Hash
	block.Hash = block.CalculateHash()

	if bc.AddBlock(block) {
		t.Fatal("expected an appended checkpoint block to be rejected")
	}
}

func TestRejectsPeerSnapshotWithArtificialHeight(t *testing.T) {
	bc := NewBlockchain()
	snapshot := bc.ExportState()
	latest := snapshot.Chain[len(snapshot.Chain)-1]
	block := NewBlock(1000, []*transaction.Transaction{}, latest.LinkHash(), bc.Difficulty)
	block.NetworkID = bc.NetworkID
	block.MineBlock(bc.Difficulty)
	snapshot.Chain = append(snapshot.Chain, block)

	if bc.ReplaceStateIfNewer(snapshot) {
		t.Fatal("expected snapshot with a discontinuous block index to be rejected")
	}
}

func TestRejectsPeerSnapshotWithChangedDifficulty(t *testing.T) {
	bc := NewBlockchain()
	snapshot := bc.ExportState()
	snapshot.Difficulty = 0

	if bc.ReplaceStateIfNewer(snapshot) {
		t.Fatal("expected snapshot with changed difficulty to be rejected")
	}
}

func TestPeerSnapshotCannotRaiseAccountNonce(t *testing.T) {
	owner := testAddress(t, "owner")
	local := NewBlockchain()
	remote := NewBlockchain()
	assignInitialSupply(t, local, owner)
	assignInitialSupply(t, remote, owner)
	remote.MinePendingTransactions(owner)

	snapshot := remote.ExportState()
	snapshot.AccountNonces = map[string]int64{owner: 999999}
	if !local.ReplaceStateIfNewer(snapshot) {
		t.Fatal("expected a valid newer snapshot to be accepted")
	}
	if got := local.GetNextNonce(owner); got != 1 {
		t.Fatalf("expected nonce to be derived from the chain, got %d", got)
	}
}

func TestQueuedTransactionIsCopiedBeforeStorage(t *testing.T) {
	bc := NewBlockchain()
	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}
	charlie, err := wallet.CreateWallet("charlie")
	if err != nil {
		t.Fatal(err)
	}
	assignInitialSupply(t, bc, alice.PublicKey)

	tx := transaction.NewTransactionFromUnits(alice.PublicKey, bob.PublicKey, "100000000")
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx) {
		t.Fatal("expected transaction to be queued")
	}
	tx.To = charlie.PublicKey
	tx.AmountUnits = "900000000"

	bc.MinePendingTransactions(alice.PublicKey)
	if got := bc.GetBalanceUnits(bob.PublicKey); got != "100000000" {
		t.Fatalf("expected stored transaction copy to credit bob, got %s", got)
	}
	if got := bc.GetBalanceUnits(charlie.PublicKey); got != "0" {
		t.Fatalf("expected caller mutation not to affect queued transaction, got %s", got)
	}
}

func assignInitialSupply(t *testing.T, bc *Blockchain, address string) {
	t.Helper()
	if _, ok := bc.AssignInitialSupply(address); !ok {
		t.Fatal("expected initial supply assignment")
	}
}

func testAddress(t *testing.T, name string) string {
	t.Helper()
	testWallet, err := wallet.CreateWallet(name)
	if err != nil {
		t.Fatal(err)
	}
	return testWallet.PublicKey
}

func setTokenCreationFee(bc *Blockchain, tx *transaction.Transaction) {
	feeUnits := bc.GetNextTokenCreationFeeUnits()
	tx.TokenCreationFeeUnits = feeUnits
	tx.TokenCreationFee = transaction.AmountFromUnits(feeUnits)
}

func subUnits(left string, right string) string {
	leftUnits, _ := new(big.Int).SetString(left, 10)
	rightUnits, _ := new(big.Int).SetString(right, 10)
	return new(big.Int).Sub(leftUnits, rightUnits).String()
}

func blockchainFeeVaultAddressForTest() string {
	return TokenCreationFeeVaultAddress
}
