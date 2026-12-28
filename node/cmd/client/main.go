package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"teon.network/config"
	"teon.network/transaction"
	"teon.network/wallet"
)

const defaultServerURL = "http://localhost:8080"

// ClientApp represents the CLI client
type ClientApp struct {
	wallet    *wallet.Wallet
	client    *http.Client
	reader    *bufio.Reader
	serverURL string
}

// NewClientApp creates a new client
func NewClientApp() *ClientApp {
	serverURL := os.Getenv("TEON_SERVER_URL")
	if serverURL == "" {
		serverURL = defaultServerURL
	}

	return &ClientApp{
		client:    &http.Client{Timeout: 15 * time.Second},
		reader:    bufio.NewReader(os.Stdin),
		serverURL: serverURL,
	}
}

// PrintMenu prints the main menu
func (ca *ClientApp) PrintMenu() {
	fmt.Println("\n=== TEON Wallet Client ===")
	fmt.Println("1. Create new wallet")
	fmt.Println("2. Import existing wallet")
	fmt.Println("3. View balance")
	fmt.Println("4. Send coins")
	fmt.Println("5. View wallet info")
	fmt.Println("6. Export wallet")
	fmt.Println("7. Get transaction history")
	fmt.Println("8. List custom tokens")
	fmt.Println("9. Create custom token")
	fmt.Println("10. Send custom token")
	fmt.Println("11. View custom token balance")
	fmt.Println("12. Exit")
	fmt.Print("Choose option: ")
}

// CreateWallet creates a new wallet
func (ca *ClientApp) CreateWallet() {
	fmt.Print("Enter wallet name: ")
	name, _ := ca.reader.ReadString('\n')
	name = strings.TrimSpace(name)

	if name == "" {
		name = "My Wallet"
	}

	var err error
	ca.wallet, err = wallet.CreateWallet(name)
	if err != nil {
		fmt.Printf("Error creating wallet: %v\n", err)
		return
	}

	fmt.Printf("✓ Wallet created successfully!\n")
	fmt.Printf("Address: %s\n", ca.wallet.PublicKey[:32]+"...")
	path, err := ca.wallet.ExportToProjectWalletDir()
	if err != nil {
		fmt.Printf("Error saving wallet: %v\n", err)
		return
	}
	fmt.Printf("✓ Wallet saved to %s\n", path)
	fmt.Printf("WARNING: Keep this file private. It contains your private key.\n")
	ca.claimInitialSupplyIfAvailable()
}

// ImportWallet imports an existing wallet
func (ca *ClientApp) ImportWallet() {
	fmt.Printf("Enter wallet file path (leave empty to use %s): ", config.WalletDir())
	walletPath, _ := ca.reader.ReadString('\n')
	walletPath = strings.TrimSpace(walletPath)
	if walletPath == "" {
		fmt.Print("Enter wallet filename: ")
		walletFile, _ := ca.reader.ReadString('\n')
		walletFile = strings.TrimSpace(walletFile)
		walletPath = filepath.Join(config.WalletDir(), walletFile)
	}

	var err error
	ca.wallet, err = wallet.ImportWallet(walletPath)
	if err != nil {
		fmt.Printf("Error importing wallet: %v\n", err)
		return
	}

	fmt.Printf("✓ Wallet imported successfully!\n")
	fmt.Printf("Address: %s\n", ca.wallet.PublicKey[:32]+"...")
}

// ViewBalance checks wallet balance
func (ca *ClientApp) ViewBalance() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded. Create or import a wallet first.")
		return
	}

	balanceUnits, availableUnits, err := ca.fetchBalanceUnits()
	if err != nil {
		fmt.Printf("Error fetching balance: %v\n", err)
		return
	}
	fmt.Printf("Balance: %s TEON\n", formatUnits(balanceUnits, 8))
	fmt.Printf("Available: %s TEON\n", formatUnits(availableUnits, 8))
}

// SendCoins sends coins to another address
func (ca *ClientApp) SendCoins() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Print("Enter recipient address: ")
	recipientAddress, _ := ca.reader.ReadString('\n')
	recipientAddress = strings.TrimSpace(recipientAddress)
	if !transaction.IsAddress(recipientAddress) {
		fmt.Println("Error: Recipient must be a valid TEON address")
		return
	}

	fmt.Print("Enter amount (TEON): ")
	amountStr, _ := ca.reader.ReadString('\n')
	amountStr = strings.TrimSpace(amountStr)

	amountUnits, ok := transaction.UnitsFromDecimalString(amountStr)
	if !ok {
		fmt.Println("Error: Amount supports up to 8 decimal places")
		return
	}

	_, availableUnits, err := ca.fetchBalanceUnits()
	if err != nil {
		fmt.Printf("Error fetching balance: %v\n", err)
		return
	}
	available, _ := transaction.ParseUnits(availableUnits)
	if available.Cmp(amountUnits) < 0 {
		fmt.Println("Error: Insufficient balance")
		return
	}

	tx := transaction.NewTransactionFromUnits(ca.wallet.PublicKey, recipientAddress, amountUnits.String())
	networkID, err := ca.fetchNetworkID()
	if err != nil {
		fmt.Printf("Error fetching network id: %v\n", err)
		return
	}
	tx.NetworkID = networkID
	nonce, err := ca.fetchNextNonce()
	if err != nil {
		fmt.Printf("Error fetching nonce: %v\n", err)
		return
	}
	tx.Nonce = nonce
	if err := ca.wallet.SignTransaction(tx); err != nil {
		fmt.Printf("Error signing transaction: %v\n", err)
		return
	}

	jsonData, _ := json.Marshal(tx)

	url := fmt.Sprintf("%s/api/transaction/send", ca.serverURL)
	resp, err := ca.client.Post(url, "application/json", bytes.NewBuffer(jsonData))

	if err != nil {
		fmt.Printf("Error sending transaction: %v\n", err)
		return
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	if success, ok := result["success"].(bool); ok && success {
		fmt.Printf("✓ Transaction sent with 0 TEON fee!\n")
		if data, ok := result["data"].(map[string]interface{}); ok {
			if id, ok := data["transaction_id"].(string); ok && id != "" {
				fmt.Printf("Transaction ID: %s\n", id)
			}
		}
	} else {
		fmt.Printf("✗ Transaction failed: %v\n", result["message"])
	}
}

// ViewWalletInfo shows wallet information
func (ca *ClientApp) ViewWalletInfo() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Printf("\n=== Wallet Information ===\n")
	fmt.Printf("Name: %s\n", ca.wallet.Name)
	fmt.Printf("Address: %s\n", ca.wallet.PublicKey[:32]+"...")
	fmt.Printf("Full Address: %s\n", ca.wallet.PublicKey)
	if balance, available, err := ca.fetchBalanceUnits(); err == nil {
		fmt.Printf("Balance: %s TEON\n", formatUnits(balance, 8))
		fmt.Printf("Available: %s TEON\n", formatUnits(available, 8))
	}
}

// ExportWallet exports wallet to file
func (ca *ClientApp) ExportWallet() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Print("Enter filename (leave empty for default): ")
	filename, _ := ca.reader.ReadString('\n')
	filename = strings.TrimSpace(filename)

	if filename == "" {
		filename = filepath.Join(config.WalletDir(), wallet.SafeWalletFilename(ca.wallet.Name))
	} else if !filepath.IsAbs(filename) {
		filename = filepath.Join(config.WalletDir(), filename)
	}

	err := ca.wallet.ExportWallet(filename)
	if err != nil {
		fmt.Printf("Error exporting wallet: %v\n", err)
		return
	}

	fmt.Printf("✓ Wallet exported to %s\n", filename)
	fmt.Println("⚠️  Keep this file safe and private!")
}

// GetTransactionHistory gets transaction history
func (ca *ClientApp) GetTransactionHistory() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	url := fmt.Sprintf("%s/api/transaction/history?address=%s", ca.serverURL, ca.wallet.PublicKey)
	resp, err := ca.client.Get(url)
	if err != nil {
		fmt.Printf("Error fetching history: %v\n", err)
		return
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	if data, ok := result["data"].([]interface{}); ok {
		if len(data) == 0 {
			fmt.Println("No transactions found")
			return
		}

		fmt.Printf("\n=== Transaction History ===\n")
		for i, tx := range data {
			txMap := tx.(map[string]interface{})
			fmt.Printf("%d. From: %s\n", i+1, shortenAddress(txMap["from"].(string)))
			fmt.Printf("   To: %s\n", shortenAddress(txMap["to"].(string)))
			fmt.Printf("   Amount: %.2f TEON\n", txMap["amount"].(float64))
			fmt.Println()
		}
	}
}

// ListTokens prints custom tokens known by the node.
func (ca *ClientApp) ListTokens() {
	url := fmt.Sprintf("%s/api/token/list", ca.serverURL)
	resp, err := ca.client.Get(url)
	if err != nil {
		fmt.Printf("Error fetching tokens: %v\n", err)
		return
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	data, _ := result["data"].(map[string]interface{})
	tokens, _ := data["tokens"].([]interface{})
	if len(tokens) == 0 {
		fmt.Println("No custom tokens found")
		return
	}

	fmt.Println("\n=== Custom Tokens ===")
	for i, raw := range tokens {
		token, _ := raw.(map[string]interface{})
		fmt.Printf("%d. %s (%s)\n", i+1, token["name"], token["symbol"])
		fmt.Printf("   ID: %s\n", token["id"])
		fmt.Printf("   Supply units: %s\n", token["total_supply_units"])
	}
}

// CreateToken creates a fixed-supply custom token.
func (ca *ClientApp) CreateToken() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Print("Enter token name: ")
	name, _ := ca.reader.ReadString('\n')
	name = strings.TrimSpace(name)

	fmt.Print("Enter token symbol (2-12 letters/numbers): ")
	symbol, _ := ca.reader.ReadString('\n')
	symbol = strings.TrimSpace(symbol)

	fmt.Print("Enter decimals (0-18, default 8): ")
	decimalsStr, _ := ca.reader.ReadString('\n')
	decimalsStr = strings.TrimSpace(decimalsStr)
	decimals := 8
	if decimalsStr != "" {
		fmt.Sscanf(decimalsStr, "%d", &decimals)
	}

	fmt.Print("Enter total supply: ")
	supplyStr, _ := ca.reader.ReadString('\n')
	supplyStr = strings.TrimSpace(supplyStr)
	supplyUnits, ok := tokenUnitsFromDecimalString(supplyStr, decimals)
	if !ok {
		fmt.Println("Error: invalid total supply")
		return
	}

	fee, feeUnits, err := ca.fetchTokenCreationFee()
	if err != nil {
		fmt.Printf("Error fetching token creation fee: %v\n", err)
		return
	}
	fmt.Printf("Token creation fee: %.0f TEON (%s units)\n", fee, feeUnits)

	tx := transaction.NewTokenCreateTransaction(ca.wallet.PublicKey, name, symbol, supplyUnits, decimals)
	tx.TokenCreationFee = fee
	tx.TokenCreationFeeUnits = feeUnits
	if err := ca.prepareAndSign(tx); err != nil {
		fmt.Printf("Error signing token creation: %v\n", err)
		return
	}

	result, err := ca.postTransaction("/api/token/create", tx)
	if err != nil {
		fmt.Printf("Error creating token: %v\n", err)
		return
	}
	if success, ok := result["success"].(bool); ok && success {
		data, _ := result["data"].(map[string]interface{})
		fmt.Printf("✓ Token creation submitted\n")
		fmt.Printf("Token ID: %s\n", data["token_id"])
		fmt.Printf("Transaction ID: %s\n", data["transaction_id"])
		fmt.Println("The automatic block producer will confirm it.")
		return
	}
	fmt.Printf("✗ Token creation failed: %v\n", result["message"])
}

// SendToken sends a custom token to another address.
func (ca *ClientApp) SendToken() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Print("Enter token ID: ")
	tokenID, _ := ca.reader.ReadString('\n')
	tokenID = strings.TrimSpace(tokenID)
	token, err := ca.fetchToken(tokenID)
	if err != nil {
		fmt.Printf("Error fetching token: %v\n", err)
		return
	}
	decimals := intFromToken(token["decimals"], 8)

	fmt.Print("Enter recipient address: ")
	recipientAddress, _ := ca.reader.ReadString('\n')
	recipientAddress = strings.TrimSpace(recipientAddress)

	fmt.Print("Enter amount: ")
	amountStr, _ := ca.reader.ReadString('\n')
	amountStr = strings.TrimSpace(amountStr)
	amountUnits, ok := tokenUnitsFromDecimalString(amountStr, decimals)
	if !ok {
		fmt.Println("Error: invalid amount")
		return
	}

	tx := transaction.NewTokenTransferTransaction(ca.wallet.PublicKey, recipientAddress, tokenID, amountUnits)
	if err := ca.prepareAndSign(tx); err != nil {
		fmt.Printf("Error signing token transfer: %v\n", err)
		return
	}

	result, err := ca.postTransaction("/api/token/transfer", tx)
	if err != nil {
		fmt.Printf("Error sending token: %v\n", err)
		return
	}
	if success, ok := result["success"].(bool); ok && success {
		data, _ := result["data"].(map[string]interface{})
		fmt.Printf("✓ Token transfer submitted\n")
		fmt.Printf("Transaction ID: %s\n", data["transaction_id"])
		fmt.Println("The automatic block producer will confirm it.")
		return
	}
	fmt.Printf("✗ Token transfer failed: %v\n", result["message"])
}

// ViewTokenBalance prints the loaded wallet token balance.
func (ca *ClientApp) ViewTokenBalance() {
	if ca.wallet == nil {
		fmt.Println("Error: No wallet loaded")
		return
	}

	fmt.Print("Enter token ID: ")
	tokenID, _ := ca.reader.ReadString('\n')
	tokenID = strings.TrimSpace(tokenID)

	url := fmt.Sprintf("%s/api/token/balance?token_id=%s&address=%s", ca.serverURL, tokenID, ca.wallet.PublicKey)
	resp, err := ca.client.Get(url)
	if err != nil {
		fmt.Printf("Error fetching token balance: %v\n", err)
		return
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	if data, ok := result["data"].(map[string]interface{}); ok {
		fmt.Printf("Token balance units: %v\n", data["balance_units"])
		return
	}
	fmt.Printf("Error: %v\n", result["message"])
}

func shortenAddress(addr string) string {
	if len(addr) > 16 {
		return addr[:8] + "..." + addr[len(addr)-8:]
	}
	return addr
}

func (ca *ClientApp) fetchBalanceUnits() (string, string, error) {
	url := fmt.Sprintf("%s/api/wallet/balance?address=%s", ca.serverURL, ca.wallet.PublicKey)
	resp, err := ca.client.Get(url)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", "", err
	}

	if data, ok := result["data"].(map[string]interface{}); ok {
		balance, balanceOK := data["balance_units"].(string)
		available, availableOK := data["available_balance_units"].(string)
		if balanceOK && availableOK {
			return balance, available, nil
		}
	}

	return "", "", fmt.Errorf("invalid balance response")
}

func (ca *ClientApp) claimInitialSupplyIfAvailable() {
	if ca.wallet == nil {
		return
	}
	resp, err := ca.client.Get(ca.serverURL + "/api/status")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var status map[string]interface{}
	if json.NewDecoder(resp.Body).Decode(&status) != nil {
		return
	}
	data, _ := status["data"].(map[string]interface{})
	available, _ := data["initial_supply_available"].(bool)
	networkID, _ := data["network_id"].(string)
	if !available || networkID == "" {
		return
	}

	proof := transaction.NewTransactionFromUnits(ca.wallet.PublicKey, ca.wallet.PublicKey, "1")
	proof.NetworkID = networkID
	proof.Nonce = 1
	if err := ca.wallet.SignTransaction(proof); err != nil {
		fmt.Printf("Could not sign initial supply claim: %v\n", err)
		return
	}
	result, err := ca.postTransaction("/api/genesis/claim", proof)
	if err != nil {
		fmt.Printf("Initial supply is available but could not be claimed: %v\n", err)
		return
	}
	if success, _ := result["success"].(bool); success {
		fmt.Printf("✓ Initial supply assigned: %s TEON\n", transaction.InitialSupplyTEON)
	}
}

func (ca *ClientApp) fetchNextNonce() (int64, error) {
	url := fmt.Sprintf("%s/api/wallet/nonce?address=%s", ca.serverURL, ca.wallet.PublicKey)
	resp, err := ca.client.Get(url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, err
	}

	if data, ok := result["data"].(map[string]interface{}); ok {
		if nonce, ok := data["next_nonce"].(float64); ok {
			return int64(nonce), nil
		}
	}

	return 0, fmt.Errorf("invalid nonce response")
}

func (ca *ClientApp) fetchNetworkID() (string, error) {
	url := fmt.Sprintf("%s/api/status", ca.serverURL)
	resp, err := ca.client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	if data, ok := result["data"].(map[string]interface{}); ok {
		if networkID, ok := data["network_id"].(string); ok && networkID != "" {
			return networkID, nil
		}
	}

	return "", fmt.Errorf("invalid status response")
}

func (ca *ClientApp) fetchTokenCreationFee() (float64, string, error) {
	url := fmt.Sprintf("%s/api/blockchain/info", ca.serverURL)
	resp, err := ca.client.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, "", err
	}

	data, ok := result["data"].(map[string]interface{})
	if !ok {
		return 0, "", fmt.Errorf("invalid blockchain info response")
	}
	fee, _ := data["token_creation_fee"].(float64)
	feeUnits, _ := data["token_creation_fee_units"].(string)
	if feeUnits == "" {
		return 0, "", fmt.Errorf("missing token creation fee")
	}
	return fee, feeUnits, nil
}

func (ca *ClientApp) prepareAndSign(tx *transaction.Transaction) error {
	networkID, err := ca.fetchNetworkID()
	if err != nil {
		return err
	}
	tx.NetworkID = networkID
	nonce, err := ca.fetchNextNonce()
	if err != nil {
		return err
	}
	tx.Nonce = nonce
	return ca.wallet.SignTransaction(tx)
}

func (ca *ClientApp) postTransaction(path string, tx *transaction.Transaction) (map[string]interface{}, error) {
	jsonData, _ := json.Marshal(tx)
	url := fmt.Sprintf("%s%s", ca.serverURL, path)
	resp, err := ca.client.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

func (ca *ClientApp) fetchToken(tokenID string) (map[string]interface{}, error) {
	url := fmt.Sprintf("%s/api/token/info?token_id=%s", ca.serverURL, tokenID)
	resp, err := ca.client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if data, ok := result["data"].(map[string]interface{}); ok {
		return data, nil
	}
	return nil, fmt.Errorf("invalid token response")
}

// Run starts the main application loop
func (ca *ClientApp) Run() {
	fmt.Println("Welcome to TEON Network Wallet Client!")
	fmt.Printf("Server: %s\n", ca.serverURL)
	fmt.Printf("Wallet directory: %s\n", config.WalletDir())

	for {
		ca.PrintMenu()
		choice, ok := readMenuChoice(ca.reader)
		if !ok {
			fmt.Println("\nInput closed. Goodbye!")
			return
		}

		switch choice {
		case "1":
			ca.CreateWallet()
		case "2":
			ca.ImportWallet()
		case "3":
			ca.ViewBalance()
		case "4":
			ca.SendCoins()
		case "5":
			ca.ViewWalletInfo()
		case "6":
			ca.ExportWallet()
		case "7":
			ca.GetTransactionHistory()
		case "8":
			ca.ListTokens()
		case "9":
			ca.CreateToken()
		case "10":
			ca.SendToken()
		case "11":
			ca.ViewTokenBalance()
		case "12":
			fmt.Println("Goodbye!")
			return
		default:
			fmt.Println("Invalid option")
		}
	}
}

func readMenuChoice(reader *bufio.Reader) (string, bool) {
	choice, err := reader.ReadString('\n')
	choice = strings.TrimSpace(choice)
	if err != nil && choice == "" {
		return "", false
	}
	return choice, true
}

func tokenUnitsFromDecimalString(amount string, decimals int) (string, bool) {
	if decimals < 0 || decimals > 18 {
		return "", false
	}
	amount = strings.TrimSpace(amount)
	if amount == "" || strings.HasPrefix(amount, "-") {
		return "", false
	}
	parts := strings.Split(amount, ".")
	if len(parts) > 2 {
		return "", false
	}
	whole := parts[0]
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if whole == "" {
		whole = "0"
	}
	if len(fraction) > decimals {
		return "", false
	}
	for _, r := range whole + fraction {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	fraction += strings.Repeat("0", decimals-len(fraction))
	raw := strings.TrimLeft(whole+fraction, "0")
	if raw == "" {
		return "", false
	}
	if _, ok := transaction.ParseUnits(raw); !ok {
		return "", false
	}
	return raw, true
}

func formatUnits(units string, decimals int) string {
	value := strings.TrimLeft(units, "0")
	if value == "" {
		return "0"
	}
	if decimals == 0 {
		return value
	}
	if len(value) <= decimals {
		value = strings.Repeat("0", decimals-len(value)+1) + value
	}
	split := len(value) - decimals
	whole := value[:split]
	fraction := strings.TrimRight(value[split:], "0")
	if fraction == "" {
		return whole
	}
	return whole + "." + fraction
}

func intFromToken(value interface{}, fallback int) int {
	if number, ok := value.(float64); ok {
		return int(number)
	}
	return fallback
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-h", "--help", "help":
			fmt.Println("Usage: teon-client")
			fmt.Println("Starts the interactive TEON wallet client.")
			return
		default:
			fmt.Fprintf(os.Stderr, "Unknown argument: %s\n", os.Args[1])
			fmt.Fprintln(os.Stderr, "Usage: teon-client")
			os.Exit(2)
		}
	}

	if err := config.LoadProjectDotEnv(); err != nil {
		fmt.Printf("Warning: could not load .env: %v\n", err)
	}

	app := NewClientApp()
	app.Run()
}
