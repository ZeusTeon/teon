package wallet

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"teon.network/crypto"
	"teon.network/transaction"
)

func TestHybridWalletRoundTripAndIsolation(t *testing.T) {
	w, err := CreateHybridTestWallet("test")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.wallet.json")
	if err := w.ExportWallet(path); err != nil {
		t.Fatal(err)
	}
	signer, err := ImportWallet(path)
	if err != nil {
		t.Fatal(err)
	}
	tx := transaction.NewTransactionFromUnits(signer.PublicKey, signer.PublicKey, "1")
	tx.NetworkID = transaction.HybridTestNetwork
	tx.Nonce = 1
	if err := signer.SignTransaction(tx); err != nil || !tx.IsValid() {
		t.Fatalf("restored hybrid wallet cannot sign: %v", err)
	}
	original := *tx
	key, err := crypto.PrivateKeyFromString(signer.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.SignHybridTransaction(key, ""); err == nil || tx.Signature != "" {
		t.Fatal("retained a previous signature after losing the ML-DSA seed")
	}
	*tx = original
	if err := (&Wallet{}).SignTransaction(tx); err == nil || tx.Signature != "" {
		t.Fatal("retained a previous signature after a wallet mismatch")
	}
	*tx = original
	tx.Signature, err = crypto.SignMessage([]byte(tx.ID), key)
	if err != nil || tx.IsValid() {
		t.Fatal("classical-only proof must not authorize hybrid spending")
	}
	*tx = original
	tx.Memo = "other"
	tx.ID = tx.CalculateHash()
	if tx.IsValid() {
		t.Fatal("signature did not bind memo")
	}
	*tx = original
	tx.NetworkID = "teon-mainnet"
	tx.ID = tx.CalculateHash()
	if tx.IsValid() || signer.SignTransaction(tx) == nil || tx.Signature != "" {
		t.Fatal("test wallet authorized a mainnet transaction")
	}
	if transaction.IsAddressForNetwork("teon-mainnet", signer.PublicKey) {
		t.Fatal("mainnet accepted a hybrid address")
	}
	legacy, err := CreateWallet("legacy")
	if err != nil {
		t.Fatal(err)
	}
	transfer := transaction.NewTransactionFromUnits(legacy.PublicKey, legacy.PublicKey, "1")
	transfer.NetworkID = transaction.HybridTestNetwork
	transfer.Nonce = 1
	if legacy.SignTransaction(transfer) == nil {
		t.Fatal("classical signer accepted the hybrid network")
	}
	transfer.NetworkID = "teon-mainnet"
	transfer.To = signer.PublicKey
	if legacy.SignTransaction(transfer) == nil {
		t.Fatal("signed a mainnet transfer to an experimental address")
	}
	for _, seed := range []string{"", "bad", crypto.NewMLDSASeed()} {
		signer.MLDSASeed = seed
		if signer.Validate() == nil {
			t.Fatal("missing or mismatched seed accepted")
		}
	}
}

func TestConcurrentWalletExportsNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shared.wallet.json")
	type result struct {
		address string
		err     error
	}
	const writers = 8
	results := make(chan result, writers)
	for range writers {
		w, err := CreateWallet("shared")
		if err != nil {
			t.Fatal(err)
		}
		go func() { results <- result{w.PublicKey, w.ExportWallet(path)} }()
	}
	var winner string
	for range writers {
		r := <-results
		if r.err == nil && winner == "" {
			winner = r.address
		} else if !errors.Is(r.err, os.ErrExist) {
			t.Fatalf("expected exactly one successful export; got %v", r.err)
		}
	}
	saved, err := ImportWallet(path)
	if err != nil || saved.PublicKey != winner {
		t.Fatalf("wallet was replaced or lost: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("temporary key files left behind")
	}
}

func TestImportRejectsMismatchedKeyPair(t *testing.T) {
	first, err := CreateWallet("first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateWallet("second")
	if err != nil {
		t.Fatal(err)
	}
	first.PrivateKey = second.PrivateKey
	path := filepath.Join(t.TempDir(), "mismatch.wallet.json")
	if err := first.ExportWallet(path); err != nil {
		t.Fatal(err)
	}

	if _, err := ImportWallet(path); err == nil {
		t.Fatal("expected mismatched wallet keys to be rejected")
	}
}

func TestExportWalletUsesPrivatePermissions(t *testing.T) {
	testWallet, err := CreateWallet("secure")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "secure.wallet.json")
	if err := testWallet.ExportWallet(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}
