package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"teon.network/config"
	"teon.network/exchangeapi"
	"teon.network/exchangeclient"
	"teon.network/transaction"
	"teon.network/wallet"
)

type apiResponse[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type statusData struct {
	NetworkID              string `json:"network_id"`
	ProductionMode         bool   `json:"production_mode"`
	InitialSupplyAvailable bool   `json:"initial_supply_available"`
}

type balanceData struct {
	BalanceUnits string `json:"balance_units"`
}

func createWallet(args []string) {
	flags := flag.NewFlagSet("create-wallet", flag.ExitOnError)
	name := flags.String("name", "TEON Treasury", "wallet display name")
	output := flags.String("output", "", "new private wallet JSON file")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 || strings.TrimSpace(*output) == "" {
		flags.PrintDefaults()
		os.Exit(2)
	}

	created, path, err := createWalletFile(*name, *output)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not create wallet: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Wallet: %s\n", path)
	fmt.Printf("Address: %s\n", created.PublicKey)
	fmt.Println("The file contains the private key. Keep it offline, backed up, and out of source control.")
}

func createWalletFile(name string, output string) (*wallet.Wallet, string, error) {
	path, err := filepath.Abs(strings.TrimSpace(output))
	if err != nil {
		return nil, "", fmt.Errorf("resolve output path: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		return nil, "", fmt.Errorf("refusing to overwrite existing file %s", path)
	} else if !os.IsNotExist(err) {
		return nil, "", fmt.Errorf("inspect output path: %w", err)
	}
	created, err := wallet.CreateWallet(strings.TrimSpace(name))
	if err != nil {
		return nil, "", err
	}
	if err := created.ExportWallet(path); err != nil {
		return nil, "", err
	}
	return created, path, nil
}

func claimSupply(args []string) {
	flags := flag.NewFlagSet("claim-supply", flag.ExitOnError)
	walletPath := flags.String("wallet", "", "private treasury wallet JSON file")
	serverURL := flags.String("server", "http://127.0.0.1:8080", "loopback HTTP or HTTPS TEON API root")
	envFile := flags.String("env-file", ".env", "operator environment file containing TEON_ADMIN_TOKEN")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 || strings.TrimSpace(*walletPath) == "" {
		flags.PrintDefaults()
		os.Exit(2)
	}

	if strings.TrimSpace(*envFile) != "" {
		if err := config.LoadDotEnv(*envFile); err != nil {
			fmt.Fprintf(os.Stderr, "Could not load operator environment: %v\n", err)
			os.Exit(1)
		}
	}
	treasury, err := wallet.ImportWallet(*walletPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not load treasury wallet: %v\n", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := claimInitialSupply(
		ctx,
		&http.Client{Timeout: 10 * time.Second},
		*serverURL,
		os.Getenv("TEON_ADMIN_TOKEN"),
		treasury,
	); err != nil {
		fmt.Fprintf(os.Stderr, "Could not claim initial supply: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Initial supply committed to %s.\n", treasury.PublicKey)
	fmt.Printf("Balance: %s TEON\n", transaction.InitialSupplyTEON)
}

func claimInitialSupply(
	ctx context.Context,
	client *http.Client,
	rawServerURL string,
	adminToken string,
	treasury *wallet.Wallet,
) error {
	if client == nil || treasury == nil {
		return fmt.Errorf("HTTP client and treasury wallet are required")
	}
	serverURL, err := safeServerURL(rawServerURL)
	if err != nil {
		return err
	}

	var status apiResponse[statusData]
	if err := getJSON(ctx, client, serverURL+"/api/status", &status); err != nil {
		return fmt.Errorf("read node status: %w", err)
	}
	if !status.Success || status.Data.NetworkID == "" {
		return fmt.Errorf("node returned an invalid status")
	}
	if !status.Data.InitialSupplyAvailable {
		return fmt.Errorf("initial supply is no longer available")
	}
	if status.Data.ProductionMode && strings.TrimSpace(adminToken) == "" {
		return fmt.Errorf("TEON_ADMIN_TOKEN is required by the production node")
	}

	proof := transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	proof.NetworkID = status.Data.NetworkID
	proof.Nonce = 1
	if err := treasury.SignTransaction(proof); err != nil {
		return fmt.Errorf("sign ownership proof: %w", err)
	}
	body, err := json.Marshal(proof)
	if err != nil {
		return fmt.Errorf("encode ownership proof: %w", err)
	}
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		serverURL+"/api/genesis/claim",
		bytes.NewReader(body),
	)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if adminToken != "" {
		request.Header.Set("X-TEON-Admin-Token", adminToken)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("submit ownership proof: %w", err)
	}
	defer response.Body.Close()
	var claim apiResponse[json.RawMessage]
	if err := json.NewDecoder(response.Body).Decode(&claim); err != nil {
		return fmt.Errorf("decode claim response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || !claim.Success {
		if claim.Message == "" {
			claim.Message = response.Status
		}
		return fmt.Errorf("claim rejected: %s", claim.Message)
	}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var balance apiResponse[balanceData]
		balanceURL := serverURL + "/api/wallet/balance?address=" + url.QueryEscape(treasury.PublicKey)
		if err := getJSON(ctx, client, balanceURL, &balance); err == nil &&
			balance.Success &&
			balance.Data.BalanceUnits == transaction.InitialSupplyUnitsString {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("claim was accepted but not committed before timeout: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func sendCoins(args []string) {
	flags := flag.NewFlagSet("send", flag.ExitOnError)
	walletPath := flags.String("wallet", "", "private source wallet JSON file")
	destination := flags.String("to", "", "destination TEON address")
	amountText := flags.String("amount", "", "TEON amount with up to 8 decimal places")
	memo := flags.String("memo", "", "optional signed routing memo (1-64 safe characters)")
	serverURL := flags.String("server", "http://127.0.0.1:8080", "loopback HTTP or HTTPS TEON API root")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 || strings.TrimSpace(*walletPath) == "" ||
		strings.TrimSpace(*destination) == "" || strings.TrimSpace(*amountText) == "" {
		flags.PrintDefaults()
		os.Exit(2)
	}

	units, ok := transaction.UnitsFromDecimalString(*amountText)
	if !ok {
		fmt.Fprintln(os.Stderr, "Amount must be positive TEON with at most 8 decimal places.")
		os.Exit(2)
	}
	if !transaction.IsAddress(strings.TrimSpace(*destination)) {
		fmt.Fprintln(os.Stderr, "Destination is not a valid TEON address.")
		os.Exit(2)
	}
	if strings.TrimSpace(*memo) != "" && !transaction.IsMemo(strings.TrimSpace(*memo)) {
		fmt.Fprintln(os.Stderr, "Memo must contain 1-64 letters, digits, dot, underscore, hyphen, or colon.")
		os.Exit(2)
	}
	safeURL, err := safeServerURL(*serverURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	source, err := wallet.ImportWallet(*walletPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not load source wallet: %v\n", err)
		os.Exit(1)
	}
	client, err := exchangeclient.New(safeURL, &http.Client{Timeout: 10 * time.Second})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not initialize TEON API client: %v\n", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	transactionID, err := sendNativeTransfer(
		ctx,
		client,
		source,
		strings.TrimSpace(*destination),
		units.String(),
		strings.TrimSpace(*memo),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not send TEON: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Committed transaction: %s\n", transactionID)
	fmt.Printf("Sent: %s TEON\n", strings.TrimSpace(*amountText))
}

func sendNativeTransfer(
	ctx context.Context,
	client *exchangeclient.Client,
	source *wallet.Wallet,
	destination string,
	amountUnits string,
	memo string,
) (string, error) {
	if client == nil || source == nil {
		return "", fmt.Errorf("TEON API client and source wallet are required")
	}
	amount, ok := transaction.ParseUnits(amountUnits)
	if !ok || amount.Sign() <= 0 {
		return "", fmt.Errorf("amount units must be a positive canonical integer")
	}
	if !transaction.IsAddress(destination) || (memo != "" && !transaction.IsMemo(memo)) {
		return "", fmt.Errorf("invalid transfer destination or memo")
	}
	network, err := client.Network(ctx)
	if err != nil {
		return "", fmt.Errorf("read network: %w", err)
	}
	if !network.NodeReady || !network.IntegrationAPIReady || !transaction.IsNetworkID(network.NetworkID) {
		return "", fmt.Errorf("TEON node is not ready for signed transfers")
	}
	account, err := client.Account(ctx, source.PublicKey, exchangeapi.NativeAssetID)
	if err != nil {
		return "", fmt.Errorf("read source account: %w", err)
	}
	available, ok := transaction.ParseUnits(account.AvailableBalanceUnits)
	if !ok || available.Cmp(amount) < 0 {
		return "", fmt.Errorf("insufficient available TEON balance")
	}
	if account.NextNonce < 1 || account.NextNonce > transaction.MaxJSONSafeNonce {
		return "", fmt.Errorf("node returned an invalid next nonce")
	}

	tx := transaction.NewTransactionFromUnits(source.PublicKey, destination, amountUnits)
	tx.NetworkID = network.NetworkID
	tx.Nonce = account.NextNonce
	tx.Memo = memo
	if err := source.SignTransaction(tx); err != nil {
		return "", fmt.Errorf("sign transfer: %w", err)
	}
	broadcast, err := client.Broadcast(ctx, exchangeapi.BroadcastTransaction{
		ID:          tx.ID,
		NetworkID:   tx.NetworkID,
		From:        tx.From,
		To:          tx.To,
		AmountUnits: tx.AmountUnits,
		FeeUnits:    tx.FeeUnits,
		Nonce:       tx.Nonce,
		Timestamp:   strconv.FormatInt(tx.Timestamp, 10),
		Signature:   tx.Signature,
		Memo:        tx.Memo,
	})
	if err != nil {
		return "", fmt.Errorf("broadcast transfer: %w", err)
	}
	if broadcast.TransactionID != tx.ID {
		return "", fmt.Errorf("node returned a different transaction id")
	}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		confirmed, err := client.Transaction(ctx, tx.ID)
		if err == nil && confirmed.Final && confirmed.Transaction.ID == tx.ID {
			return tx.ID, nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("transfer was broadcast but not finalized before timeout: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func getJSON(ctx context.Context, client *http.Client, endpoint string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("HTTP %s", response.Status)
	}
	return json.NewDecoder(response.Body).Decode(target)
}

func safeServerURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" ||
		parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" ||
		parsed.Fragment != "" {
		return "", fmt.Errorf("server must be an HTTP(S) root URL without credentials, path, query, or fragment")
	}
	if parsed.Scheme == "http" {
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", fmt.Errorf("plain HTTP is allowed only for a loopback TEON API")
		}
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}
