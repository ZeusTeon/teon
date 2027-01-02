package transaction

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"

	"teon.network/crypto"
)

const UnitsPerTEON int64 = 100000000
const InitialSupplyTEON = "10000000000000"
const InitialSupplyUnitsString = "1000000000000000000000"
const TransactionTypeTokenCreate = "token_create"
const TransactionTypeTokenTransfer = "token_transfer"
const MaxMemoLength = 64
const MaxUnitsDigits = 78
const MaxJSONSafeNonce int64 = 9007199254740991

// HybridTestNetwork is a separate, disposable chain. Never activate by local config on mainnet.
const HybridTestNetwork = "teon-pq-test-v1"

var ErrInvalidAmount = errors.New("invalid transaction amount")

// Transaction represents a transaction
type Transaction struct {
	ID                    string  `json:"id"`
	Type                  string  `json:"type,omitempty"`
	NetworkID             string  `json:"network_id"`
	From                  string  `json:"from"`
	To                    string  `json:"to"`
	Amount                float64 `json:"amount"`
	AmountUnits           string  `json:"amount_units,omitempty"`
	Fee                   float64 `json:"fee"`
	FeeUnits              string  `json:"fee_units,omitempty"`
	Nonce                 int64   `json:"nonce"`
	Timestamp             int64   `json:"timestamp"`
	Signature             string  `json:"signature"`
	Memo                  string  `json:"memo,omitempty"`
	TokenID               string  `json:"token_id,omitempty"`
	TokenName             string  `json:"token_name,omitempty"`
	TokenSymbol           string  `json:"token_symbol,omitempty"`
	TokenDecimals         int     `json:"token_decimals,omitempty"`
	TokenCreationFee      float64 `json:"token_creation_fee,omitempty"`
	TokenCreationFeeUnits string  `json:"token_creation_fee_units,omitempty"`
}

// UnmarshalJSON accepts amount_units/fee_units as either JSON strings or legacy numbers.
func (t *Transaction) UnmarshalJSON(data []byte) error {
	type transactionJSON Transaction
	var raw struct {
		transactionJSON
		AmountUnits           json.RawMessage `json:"amount_units"`
		FeeUnits              json.RawMessage `json:"fee_units"`
		TokenCreationFeeUnits json.RawMessage `json:"token_creation_fee_units"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	*t = Transaction(raw.transactionJSON)
	var err error
	t.AmountUnits, err = parseUnitsRaw(raw.AmountUnits)
	if err != nil {
		return err
	}
	t.FeeUnits, err = parseUnitsRaw(raw.FeeUnits)
	if err != nil {
		return err
	}
	t.TokenCreationFeeUnits, err = parseUnitsRaw(raw.TokenCreationFeeUnits)
	return err
}

// NewTransaction creates a new transaction
func NewTransaction(from, to string, amount float64) *Transaction {
	tx := &Transaction{
		NetworkID: DefaultNetworkID(),
		From:      from,
		To:        to,
		Amount:    amount,
		Timestamp: time.Now().UnixNano(),
	}
	tx.NormalizeAmounts()
	tx.ID = tx.CalculateHash()
	return tx
}

// NewTransactionFromUnits creates a transaction from atomic TEON units.
func NewTransactionFromUnits(from, to string, amountUnits string) *Transaction {
	tx := &Transaction{
		NetworkID:   DefaultNetworkID(),
		From:        from,
		To:          to,
		AmountUnits: amountUnits,
		Timestamp:   time.Now().UnixNano(),
	}
	tx.NormalizeAmounts()
	tx.ID = tx.CalculateHash()
	return tx
}

// NewTokenCreateTransaction creates a signed-token definition transaction.
func NewTokenCreateTransaction(creator, name, symbol, supplyUnits string, decimals int) *Transaction {
	tx := &Transaction{
		Type:          TransactionTypeTokenCreate,
		NetworkID:     DefaultNetworkID(),
		From:          creator,
		To:            creator,
		AmountUnits:   supplyUnits,
		TokenName:     strings.TrimSpace(name),
		TokenSymbol:   strings.ToUpper(strings.TrimSpace(symbol)),
		TokenDecimals: decimals,
		Timestamp:     time.Now().UnixNano(),
	}
	tx.NormalizeAmounts()
	tx.TokenID = tx.CalculateTokenID()
	tx.ID = tx.CalculateHash()
	return tx
}

// NewTokenTransferTransaction creates a token transfer transaction.
func NewTokenTransferTransaction(from, to, tokenID, amountUnits string) *Transaction {
	tx := &Transaction{
		Type:        TransactionTypeTokenTransfer,
		NetworkID:   DefaultNetworkID(),
		From:        from,
		To:          to,
		AmountUnits: amountUnits,
		TokenID:     strings.TrimSpace(tokenID),
		Timestamp:   time.Now().UnixNano(),
	}
	tx.NormalizeAmounts()
	tx.ID = tx.CalculateHash()
	return tx
}

// CalculateHash calculates the hash of a transaction
func (t *Transaction) CalculateHash() string {
	if t.AmountUnits == "" && t.FeeUnits == "" {
		payload := map[string]interface{}{
			"from":       t.From,
			"network_id": t.NetworkID,
			"to":         t.To,
			"amount":     t.Amount,
			"fee":        t.Fee,
			"nonce":      t.Nonce,
			"timestamp":  t.Timestamp,
		}
		addTokenHashFields(payload, t)
		addMemoHashField(payload, t)
		txJSON, _ := json.Marshal(payload)
		return crypto.Hash256(txJSON)
	}

	payload := map[string]interface{}{
		"amount_units": t.AmountUnits,
		"fee_units":    t.FeeUnits,
		"from":         t.From,
		"network_id":   t.NetworkID,
		"nonce":        t.Nonce,
		"timestamp":    t.Timestamp,
		"to":           t.To,
	}
	addTokenHashFields(payload, t)
	addMemoHashField(payload, t)
	txJSON, _ := json.Marshal(payload)
	return crypto.Hash256(txJSON)
}

// CalculateTokenID derives a deterministic id for a custom token definition.
func (t *Transaction) CalculateTokenID() string {
	tokenJSON, _ := json.Marshal(map[string]interface{}{
		"amount_units":     t.AmountUnits,
		"creator":          t.From,
		"decimals":         t.TokenDecimals,
		"name":             strings.TrimSpace(t.TokenName),
		"network_id":       t.NetworkID,
		"symbol":           strings.ToUpper(strings.TrimSpace(t.TokenSymbol)),
		"timestamp":        t.Timestamp,
		"transaction_type": TransactionTypeTokenCreate,
	})
	return crypto.Hash256(tokenJSON)
}

// SignTransaction signs a transaction
func (t *Transaction) SignTransaction(privateKey *ecdsa.PrivateKey) error {
	return t.sign(privateKey, "")
}

func (t *Transaction) SignHybridTransaction(privateKey *ecdsa.PrivateKey, seed string) error {
	if seed == "" {
		t.Signature = ""
		return errors.New("ML-DSA seed required")
	}
	return t.sign(privateKey, seed)
}

func (t *Transaction) sign(privateKey *ecdsa.PrivateKey, seed string) error {
	t.Signature = ""
	if t.NetworkID == "" {
		t.NetworkID = DefaultNetworkID()
	}
	if privateKey == nil || (t.NetworkID == HybridTestNetwork) != (seed != "") ||
		!IsAddressForNetwork(t.NetworkID, t.To) {
		return errors.New("key type or recipient incompatible with network")
	}
	if !t.NormalizeAmounts() {
		return ErrInvalidAmount
	}
	t.Fee = 0
	t.FeeUnits = "0"
	if t.IsTokenCreate() {
		t.TokenID = t.CalculateTokenID()
	}
	t.ID = t.CalculateHash()
	if seed != "" {
		sig, err := crypto.SignHybrid(t.From, t.ID, privateKey, seed)
		t.Signature = sig
		return err
	}
	if t.From != crypto.GetPublicKeyString(&privateKey.PublicKey) {
		return errors.New("private key does not match sender")
	}
	sig, err := crypto.SignMessage([]byte(t.ID), privateKey)
	t.Signature = sig
	return err
}

// IsValid checks if transaction is valid
func (t *Transaction) IsValid() bool {
	if !isNetworkID(t.NetworkID) {
		return false
	}
	if t.From == "" || t.To == "" {
		return false
	}
	if !t.hasValidType() {
		return false
	}
	if (t.Memo != "" && !IsMemo(t.Memo)) || (t.IsTokenCreate() && t.Memo != "") {
		return false
	}
	if t.Fee != 0 {
		return false
	}
	if t.Nonce < 0 || t.Nonce > MaxJSONSafeNonce || t.Timestamp < 0 {
		return false
	}
	amountUnits, ok := t.AmountInUnits()
	if !ok || amountUnits.Sign() <= 0 {
		return false
	}
	if t.AmountUnits != "" && t.AmountUnits != amountUnits.String() {
		return false
	}
	feeUnits, ok := t.FeeInUnits()
	if !ok || feeUnits.Sign() != 0 {
		return false
	}
	if t.FeeUnits != "" && t.FeeUnits != feeUnits.String() {
		return false
	}
	tokenCreationFeeUnits, ok := t.TokenCreationFeeInUnits()
	if !ok {
		return false
	}
	if t.TokenCreationFeeUnits != "" && t.TokenCreationFeeUnits != tokenCreationFeeUnits.String() {
		return false
	}
	if t.IsTokenCreate() {
		if tokenCreationFeeUnits.Sign() <= 0 {
			return false
		}
	} else if tokenCreationFeeUnits.Sign() != 0 {
		return false
	}
	if t.ID == "" || t.ID != t.CalculateHash() {
		return false
	}
	if !isLowerHex(t.ID, 64) {
		return false
	}
	if t.IsTokenCreate() && !t.hasValidTokenDefinition() {
		return false
	}
	if t.IsTokenTransfer() && (!isLowerHex(t.TokenID, 64) || t.hasUnexpectedTokenDefinitionFields()) {
		return false
	}
	if t.IsTEONTransfer() && t.hasUnexpectedTokenFields() {
		return false
	}
	if t.From == "SYSTEM" {
		return t.Nonce == 0 && t.Signature == "SYSTEM"
	}
	if t.Nonce <= 0 || t.Timestamp <= 0 ||
		!IsAddressForNetwork(t.NetworkID, t.From) || !IsAddressForNetwork(t.NetworkID, t.To) {
		return false
	}
	if t.NetworkID == HybridTestNetwork {
		return crypto.VerifyHybrid(t.From, t.ID, t.Signature)
	}
	if !isLowerHex(t.Signature, 128) {
		return false
	}

	publicKey, err := crypto.PublicKeyFromString(t.From)
	if err != nil {
		return false
	}

	return crypto.VerifySignature([]byte(t.ID), t.Signature, publicKey)
}

// IsTEONTransfer returns true for the native TEON transfer transaction type.
func (t *Transaction) IsTEONTransfer() bool {
	return t.Type == ""
}

// IsTokenCreate returns true when the transaction defines a custom token.
func (t *Transaction) IsTokenCreate() bool {
	return t.Type == TransactionTypeTokenCreate
}

// IsTokenTransfer returns true when the transaction transfers a custom token.
func (t *Transaction) IsTokenTransfer() bool {
	return t.Type == TransactionTypeTokenTransfer
}

// NormalizeAmounts makes display amounts match atomic unit fields.
func (t *Transaction) NormalizeAmounts() bool {
	amountUnits, ok := t.AmountInUnits()
	if !ok {
		return false
	}
	feeUnits, ok := t.FeeInUnits()
	if !ok || feeUnits.Sign() != 0 {
		return false
	}
	tokenCreationFeeUnits, ok := t.TokenCreationFeeInUnits()
	if !ok {
		return false
	}
	t.AmountUnits = amountUnits.String()
	t.Amount = AmountFromUnits(t.AmountUnits)
	t.FeeUnits = "0"
	t.Fee = 0
	if tokenCreationFeeUnits.Sign() > 0 {
		t.TokenCreationFeeUnits = tokenCreationFeeUnits.String()
		t.TokenCreationFee = AmountFromUnits(t.TokenCreationFeeUnits)
	} else {
		t.TokenCreationFeeUnits = ""
		t.TokenCreationFee = 0
	}
	t.TokenName = strings.TrimSpace(t.TokenName)
	t.TokenSymbol = strings.ToUpper(strings.TrimSpace(t.TokenSymbol))
	t.TokenID = strings.TrimSpace(t.TokenID)
	return true
}

// AmountInUnits returns the transaction amount in atomic TEON units.
func (t *Transaction) AmountInUnits() (*big.Int, bool) {
	if t.AmountUnits != "" {
		units, ok := ParseUnits(t.AmountUnits)
		if !ok || units.Sign() <= 0 {
			return nil, false
		}
		if t.Amount > 0 && !amountMatchesUnits(t.Amount, units.String()) {
			return nil, false
		}
		return units, true
	}
	return UnitsFromAmount(t.Amount)
}

// FeeInUnits returns the transaction fee in atomic TEON units.
func (t *Transaction) FeeInUnits() (*big.Int, bool) {
	if t.FeeUnits != "" {
		units, ok := ParseUnits(t.FeeUnits)
		return units, ok
	}
	if t.Fee == 0 {
		return big.NewInt(0), true
	}
	units, ok := UnitsFromAmount(t.Fee)
	return units, ok
}

// TokenCreationFeeInUnits returns the protocol token-creation fee in TEON units.
func (t *Transaction) TokenCreationFeeInUnits() (*big.Int, bool) {
	if t.TokenCreationFeeUnits != "" {
		units, ok := ParseUnits(t.TokenCreationFeeUnits)
		if !ok {
			return nil, false
		}
		if t.TokenCreationFee > 0 && !amountMatchesUnits(t.TokenCreationFee, units.String()) {
			return nil, false
		}
		return units, true
	}
	if t.TokenCreationFee == 0 {
		return big.NewInt(0), true
	}
	return UnitsFromAmount(t.TokenCreationFee)
}

// UnitsFromAmount converts a TEON amount to atomic units with 8 decimal places.
func UnitsFromAmount(amount float64) (*big.Int, bool) {
	if amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil, false
	}
	return UnitsFromDecimalString(formatAmount(amount))
}

// UnitsFromDecimalString converts a decimal TEON amount string to atomic units.
func UnitsFromDecimalString(amount string) (*big.Int, bool) {
	amount = strings.TrimSpace(amount)
	if amount == "" || strings.HasPrefix(amount, "-") {
		return nil, false
	}
	parts := strings.Split(amount, ".")
	if len(parts) > 2 {
		return nil, false
	}

	whole := parts[0]
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if whole == "" {
		whole = "0"
	}
	if len(fraction) > 8 {
		return nil, false
	}
	for _, r := range whole + fraction {
		if r < '0' || r > '9' {
			return nil, false
		}
	}
	fraction = fraction + strings.Repeat("0", 8-len(fraction))
	raw := strings.TrimLeft(whole+fraction, "0")
	if raw == "" {
		return nil, false
	}
	return ParseUnits(raw)
}

// ParseUnits parses a non-negative atomic unit integer.
func ParseUnits(value string) (*big.Int, bool) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > MaxUnitsDigits {
		return nil, false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return nil, false
		}
	}
	units, ok := new(big.Int).SetString(value, 10)
	if !ok || units.Sign() < 0 {
		return nil, false
	}
	return units, true
}

// InitialSupplyUnits returns the fixed total TEON supply in atomic units.
func InitialSupplyUnits() *big.Int {
	units, _ := ParseUnits(InitialSupplyUnitsString)
	return units
}

// AmountFromUnits converts atomic units to a TEON display amount.
func AmountFromUnits(units string) float64 {
	value, ok := ParseUnits(units)
	if !ok {
		return 0
	}
	ratio := new(big.Rat).SetFrac(value, big.NewInt(UnitsPerTEON))
	display, _ := ratio.Float64()
	return display
}

func amountMatchesUnits(amount float64, units string) bool {
	expected := AmountFromUnits(units)
	return math.Abs(amount-expected) <= 1e-9
}

func formatAmount(amount float64) string {
	return strconv.FormatFloat(amount, 'f', 8, 64)
}

func addTokenHashFields(payload map[string]interface{}, t *Transaction) {
	if t.Type == "" {
		return
	}
	payload["type"] = t.Type
	payload["token_id"] = t.TokenID
	if t.IsTokenCreate() {
		payload["token_name"] = strings.TrimSpace(t.TokenName)
		payload["token_symbol"] = strings.ToUpper(strings.TrimSpace(t.TokenSymbol))
		payload["token_decimals"] = t.TokenDecimals
		payload["token_creation_fee_units"] = t.TokenCreationFeeUnits
	}
}

func addMemoHashField(payload map[string]interface{}, t *Transaction) {
	if t.Memo != "" {
		payload["memo"] = t.Memo
	}
}

func (t *Transaction) hasValidType() bool {
	return t.Type == "" || t.Type == TransactionTypeTokenCreate || t.Type == TransactionTypeTokenTransfer
}

func (t *Transaction) hasValidTokenDefinition() bool {
	if t.From == "SYSTEM" || t.To != t.From {
		return false
	}
	if !isLowerHex(t.TokenID, 64) || t.TokenID != t.CalculateTokenID() {
		return false
	}
	if !isTokenName(t.TokenName) || !isTokenSymbol(t.TokenSymbol) {
		return false
	}
	return t.TokenDecimals >= 0 && t.TokenDecimals <= 18
}

func isTokenName(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) < 3 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == ' ' || r == '.' || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isTokenSymbol(value string) bool {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) < 2 || len(value) > 12 {
		return false
	}
	for _, r := range value {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func parseUnitsRaw(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", err
		}
		if value == "" {
			return "", nil
		}
		if _, ok := ParseUnits(value); !ok {
			return "", ErrInvalidAmount
		}
		return value, nil
	}

	value := string(raw)
	if _, ok := ParseUnits(value); !ok {
		return "", ErrInvalidAmount
	}
	return value, nil
}

// DefaultNetworkID returns the network id used in signed transaction payloads.
func DefaultNetworkID() string {
	if id := os.Getenv("TEON_NETWORK_ID"); id != "" {
		return id
	}
	return "teon-mainnet"
}

// IsAddressForNetwork selects the account scheme by signed chain ID, never by the supplied signature.
func IsAddressForNetwork(networkID, address string) bool {
	if networkID == HybridTestNetwork {
		return crypto.IsHybridAddress(address)
	}
	return IsAddress(address)
}

// IsAddress validates the canonical uncompressed P-256 TEON address format.
func IsAddress(address string) bool {
	if !isLowerHex(address, 128) {
		return false
	}
	_, err := crypto.PublicKeyFromString(address)
	return err == nil
}

// IsTokenID validates a canonical SHA-256 token identifier.
func IsTokenID(tokenID string) bool {
	return isLowerHex(tokenID, 64)
}

// IsTokenMetadata validates user-visible fixed-supply token metadata.
func IsTokenMetadata(name string, symbol string, decimals int) bool {
	return isTokenName(name) && isTokenSymbol(symbol) && decimals >= 0 && decimals <= 18
}

// IsNetworkID validates the canonical signed network identifier format.
func IsNetworkID(value string) bool {
	return isNetworkID(value)
}

// IsMemo validates the optional signed exchange routing tag.
func IsMemo(value string) bool {
	if len(value) < 1 || len(value) > MaxMemoLength {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func isNetworkID(value string) bool {
	if len(value) < 3 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isLowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (t *Transaction) hasUnexpectedTokenFields() bool {
	return t.TokenID != "" ||
		t.TokenName != "" ||
		t.TokenSymbol != "" ||
		t.TokenDecimals != 0 ||
		t.TokenCreationFee != 0 ||
		t.TokenCreationFeeUnits != ""
}

func (t *Transaction) hasUnexpectedTokenDefinitionFields() bool {
	return t.TokenName != "" ||
		t.TokenSymbol != "" ||
		t.TokenDecimals != 0 ||
		t.TokenCreationFee != 0 ||
		t.TokenCreationFeeUnits != ""
}

// IsValidWithPublicKey checks transaction with public key
func (t *Transaction) IsValidWithPublicKey(publicKeyStr string) bool {
	if !t.IsValid() {
		return false
	}
	if t.From != publicKeyStr {
		return false
	}
	return true
}
