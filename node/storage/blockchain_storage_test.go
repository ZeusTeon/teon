package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"teon.network/blockchain"
)

func TestLoadBlockchainRejectsTamperedConsensusData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blockchain.json")
	store := NewBlockchainStorage(path)
	if err := store.SaveBlockchain(blockchain.NewBlockchain()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"difficulty": 2`), []byte(`"difficulty": 0`), 1)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadBlockchain(); err == nil {
		t.Fatal("expected tampered blockchain storage to be rejected")
	}
}
