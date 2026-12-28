package wallet

import (
	"os"
	"path/filepath"
	"testing"
)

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
