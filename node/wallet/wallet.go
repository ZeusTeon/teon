package wallet

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"teon.network/config"
	"teon.network/crypto"
	"teon.network/transaction"
)

// Wallet represents a wallet
type Wallet struct {
	PublicKey  string  `json:"public_key"`
	PrivateKey string  `json:"private_key"`
	MLDSASeed  string  `json:"mldsa65_seed,omitempty"`
	Balance    float64 `json:"balance"`
	Name       string  `json:"name"`
}

// CreateWallet creates a new wallet
func CreateWallet(name string) (*Wallet, error) {
	privateKey, err := crypto.GenerateKeyPair()
	if err != nil {
		return nil, err
	}

	publicKeyStr := crypto.GetPublicKeyString(&privateKey.PublicKey)
	privateKeyStr := crypto.GetPrivateKeyString(privateKey)

	wallet := &Wallet{
		PublicKey:  publicKeyStr,
		PrivateKey: privateKeyStr,
		Balance:    0,
		Name:       name,
	}

	return wallet, nil
}

func CreateHybridTestWallet(name string) (*Wallet, error) {
	w, err := CreateWallet(name)
	if err != nil {
		return nil, err
	}
	key, err := crypto.PrivateKeyFromString(w.PrivateKey)
	if err != nil {
		return nil, err
	}
	w.MLDSASeed = crypto.NewMLDSASeed()
	w.PublicKey, err = crypto.HybridAddress(key, w.MLDSASeed)
	if err != nil {
		return nil, err
	}
	return w, nil
}

// ExportWallet publishes a complete private file without replacing an existing wallet.
func (w *Wallet) ExportWallet(filepath string) error {
	if err := os.MkdirAll(pathDir(filepath), 0700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}

	dir := pathDir(filepath)
	tempFile, err := os.CreateTemp(dir, "wallet.tmp-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if err := tempFile.Chmod(0600); err != nil {
		tempFile.Close()
		return err
	}
	if _, err := tempFile.Write(data); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Sync(); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	// Link is atomic and exclusive even if a concurrent export wins the race.
	if err := os.Link(tempPath, filepath); err != nil {
		return fmt.Errorf("cannot create new wallet file: %w", err)
	}

	return nil
}

// ExportToProjectWalletDir exports a wallet into the project-local data/wallets directory.
func (w *Wallet) ExportToProjectWalletDir() (string, error) {
	if err := config.EnsureRuntimeDirs(); err != nil {
		return "", err
	}

	filename := SafeWalletFilename(w.Name)
	path := filepath.Join(config.WalletDir(), filename)
	return path, w.ExportWallet(path)
}

// ImportWallet imports a wallet from JSON file
func ImportWallet(filepath string) (*Wallet, error) {
	data, err := os.ReadFile(filepath)
	if err != nil {
		return nil, err
	}

	var wallet Wallet
	if err := json.Unmarshal(data, &wallet); err != nil {
		return nil, err
	}
	if err := wallet.Validate(); err != nil {
		return nil, err
	}

	return &wallet, nil
}

// Validate checks key formats and ensures the public key belongs to the private key.
func (w *Wallet) Validate() error {
	if w == nil {
		return fmt.Errorf("wallet is nil")
	}
	privateKey, err := crypto.PrivateKeyFromString(strings.TrimSpace(w.PrivateKey))
	if err != nil {
		return fmt.Errorf("invalid wallet private key: %w", err)
	}
	derivedPublicKey := crypto.GetPublicKeyString(&privateKey.PublicKey)
	if w.MLDSASeed != "" {
		derivedPublicKey, err = crypto.HybridAddress(privateKey, w.MLDSASeed)
		if err != nil {
			return err
		}
	}
	if strings.ToLower(strings.TrimSpace(w.PublicKey)) != derivedPublicKey {
		return fmt.Errorf("wallet public key does not match private key")
	}
	w.PublicKey = derivedPublicKey
	w.PrivateKey = crypto.GetPrivateKeyString(privateKey)
	w.Name = strings.TrimSpace(w.Name)
	if w.Name == "" {
		w.Name = "Wallet"
	}
	return nil
}

// SignTransaction signs a transaction with this wallet private key.
func (w *Wallet) SignTransaction(tx *transaction.Transaction) error {
	if tx == nil {
		return fmt.Errorf("missing transaction")
	}
	tx.Signature = ""
	if w == nil || tx.From != w.PublicKey {
		return fmt.Errorf("transaction sender does not match wallet")
	}
	privateKey, err := crypto.PrivateKeyFromString(w.PrivateKey)
	if err != nil {
		return err
	}
	if w.MLDSASeed != "" {
		return tx.SignHybridTransaction(privateKey, w.MLDSASeed)
	}
	return tx.SignTransaction(privateKey)
}

// AddBalance adds balance to wallet
func (w *Wallet) AddBalance(amount float64) {
	w.Balance += amount
}

// SubtractBalance subtracts balance from wallet
func (w *Wallet) SubtractBalance(amount float64) bool {
	if w.Balance >= amount {
		w.Balance -= amount
		return true
	}
	return false
}

// GetBalance returns current balance
func (w *Wallet) GetBalance() float64 {
	return w.Balance
}

// GetAddress returns wallet address
func (w *Wallet) GetAddress() string {
	return w.PublicKey
}

// String returns string representation of wallet
func (w *Wallet) String() string {
	return fmt.Sprintf("Wallet: %s\nAddress: %s\nBalance: %.2f TEON", w.Name, w.PublicKey[:16]+"...", w.Balance)
}

// WalletManager manages a single wallet
type WalletManager struct {
	Wallet *Wallet
}

// NewWalletManager creates a new wallet manager
func NewWalletManager() *WalletManager {
	return &WalletManager{}
}

// LoadWallet loads a wallet
func (wm *WalletManager) LoadWallet(filepath string) error {
	wallet, err := ImportWallet(filepath)
	if err != nil {
		return err
	}
	wm.Wallet = wallet
	return nil
}

// CreateAndLoad creates and loads a new wallet
func (wm *WalletManager) CreateAndLoad(name string) (*Wallet, error) {
	wallet, err := CreateWallet(name)
	if err != nil {
		return nil, err
	}
	wm.Wallet = wallet
	return wallet, nil
}

// HasWallet checks if wallet is loaded
func (wm *WalletManager) HasWallet() bool {
	return wm.Wallet != nil
}

// GetWallet returns the loaded wallet
func (wm *WalletManager) GetWallet() *Wallet {
	return wm.Wallet
}

// SafeWalletFilename returns a filesystem-safe wallet filename.
func SafeWalletFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "wallet"
	}

	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('_')
		}
	}

	safe := b.String()
	if safe == "" {
		safe = "wallet"
	}
	return safe + ".wallet.json"
}

func pathDir(path string) string {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return "."
	}
	return dir
}
