package storage

import (
	"encoding/json"
	"os"
	"testing"

	"teon.network/blockchain"
	"teon.network/transaction"
)

func TestTransactionArchiveStoresReceiptsOnce(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}

	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()

	block := blockchain.NewBlock(1, []*transaction.Transaction{tx}, "prev", 1)
	block.NetworkID = tx.NetworkID
	block.Hash = block.CalculateHash()

	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	receipt, found, err := archive.GetReceipt(tx.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected receipt to be found")
	}
	if receipt.BlockIndex != 1 || receipt.Transaction.ID != tx.ID {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	if receipt.TransactionIndex != 0 || receipt.Cursor == "" {
		t.Fatalf("receipt is missing its global position: %+v", receipt)
	}

	history, err := archive.GetAddressReceipts("alice", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 {
		t.Fatalf("expected one indexed receipt, got %d", len(history))
	}
}

func TestTransactionArchivePaginatesGlobalReceiptsWithoutDuplicates(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}

	first := transaction.NewTransaction("SYSTEM", "alice", 10)
	first.Signature = "SYSTEM"
	first.ID = first.CalculateHash()
	second := transaction.NewTransaction("SYSTEM", "bob", 20)
	second.Signature = "SYSTEM"
	second.ID = second.CalculateHash()

	block := blockchain.NewBlock(7, []*transaction.Transaction{first, second}, "prev", 1)
	block.NetworkID = first.NetworkID
	block.Hash = block.CalculateHash()
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	page, cursor, hasMore, err := archive.GetReceiptsAfter("", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != first.ID || cursor == "" || !hasMore {
		t.Fatalf("unexpected first page: receipts=%+v cursor=%q has_more=%t", page, cursor, hasMore)
	}
	page, nextCursor, hasMore, err := archive.GetReceiptsAfter(cursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != second.ID || nextCursor == cursor || hasMore {
		t.Fatalf("unexpected second page: receipts=%+v cursor=%q has_more=%t", page, nextCursor, hasMore)
	}
	page, finalCursor, hasMore, err := archive.GetReceiptsAfter(nextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 0 || finalCursor != nextCursor || hasMore {
		t.Fatalf("unexpected terminal page: receipts=%+v cursor=%q has_more=%t", page, finalCursor, hasMore)
	}
}

func TestTransactionArchiveRejectsConflictingBlockEventIndex(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}
	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()
	block := blockchain.NewBlock(3, []*transaction.Transaction{tx}, "prev", 1)
	block.NetworkID = tx.NetworkID
	block.Hash = block.CalculateHash()
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	block.Hash = "different"
	if err := archive.ArchiveBlock(block); err == nil {
		t.Fatal("expected conflicting block archive to fail")
	}
}

func TestTransactionArchiveDoesNotExposeEventsAboveHeightSnapshot(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}
	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()
	block := blockchain.NewBlock(8, []*transaction.Transaction{tx}, "prev", 1)
	block.NetworkID = tx.NetworkID
	block.Hash = block.CalculateHash()
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	page, cursor, hasMore, err := archive.GetReceiptsAfterHeight("", 100, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 0 || cursor != "" || hasMore {
		t.Fatalf("future receipt leaked into snapshot: %+v %q %t", page, cursor, hasMore)
	}
	page, _, _, err = archive.GetReceiptsAfterHeight("", 100, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != tx.ID {
		t.Fatalf("expected receipt at visible height, got %+v", page)
	}
}

func TestTransactionArchiveRejectsTamperedBlockIndex(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}
	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()
	block := blockchain.NewBlock(4, []*transaction.Transaction{tx}, "prev", 1)
	block.NetworkID = tx.NetworkID
	block.Hash = block.CalculateHash()
	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	eventPath := archive.blockEventPath(block.Index)
	data, err := os.ReadFile(eventPath)
	if err != nil {
		t.Fatal(err)
	}
	var batch archivedBlockReceipts
	if err := json.Unmarshal(data, &batch); err != nil {
		t.Fatal(err)
	}
	batch.Nonce++
	data, err = json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := archive.GetReceiptsAfter("", 10); err == nil {
		t.Fatal("expected tampered archived block to be rejected")
	}
}

func TestTransactionArchiveDeduplicatesCrashRetryAddressRows(t *testing.T) {
	root := t.TempDir()
	archive := NewTransactionArchive(root)
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}
	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()
	receipt := &TransactionReceipt{
		ID:               tx.ID,
		NetworkID:        tx.NetworkID,
		BlockIndex:       1,
		BlockHash:        tx.ID,
		TransactionIndex: 0,
		Transaction:      tx,
	}
	if err := archive.appendAddressIndexes(receipt); err != nil {
		t.Fatal(err)
	}
	if err := archive.appendAddressIndexes(receipt); err != nil {
		t.Fatal(err)
	}
	history, err := archive.GetAddressReceipts("alice", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 {
		t.Fatalf("expected duplicate rows to collapse, got %d", len(history))
	}
}

func TestTransactionArchiveSkipsCheckpointSnapshots(t *testing.T) {
	archive := NewTransactionArchive(t.TempDir())
	if err := archive.Ensure(); err != nil {
		t.Fatal(err)
	}

	tx := transaction.NewTransaction("SYSTEM", "alice", 10)
	tx.Signature = "SYSTEM"
	tx.ID = tx.CalculateHash()

	block := blockchain.NewBlock(10, []*transaction.Transaction{tx}, "CHECKPOINT", 1)
	block.Type = blockchain.BlockTypeCheckpoint
	block.NetworkID = tx.NetworkID
	block.Hash = block.CalculateHash()

	if err := archive.ArchiveBlock(block); err != nil {
		t.Fatal(err)
	}

	if _, found, err := archive.GetReceipt(tx.ID); err != nil {
		t.Fatal(err)
	} else if found {
		t.Fatal("expected checkpoint snapshot transaction to be skipped")
	}
}
