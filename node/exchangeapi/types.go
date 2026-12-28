package exchangeapi

const Version = "1.0.0"

const (
	NativeAssetID     = "TEON"
	NativeAssetSymbol = "TEON"
	NativeDecimals    = 8
)

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error Error `json:"error"`
}

type Asset struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	Name             string `json:"name"`
	Symbol           string `json:"symbol"`
	Decimals         int    `json:"decimals"`
	TotalSupplyUnits string `json:"total_supply_units"`
}

type NetworkResponse struct {
	APIVersion            string `json:"api_version"`
	NodeVersion           string `json:"node_version"`
	NetworkID             string `json:"network_id"`
	ChainHeight           int64  `json:"chain_height"`
	GenesisHash           string `json:"genesis_hash"`
	TipHash               string `json:"tip_hash"`
	Consensus             string `json:"consensus"`
	NodeReady             bool   `json:"node_ready"`
	IntegrationAPIReady   bool   `json:"integration_api_ready"`
	ExchangeReady         bool   `json:"exchange_ready"`
	FinalityModel         string `json:"finality_model"`
	RequiredConfirmations int64  `json:"required_confirmations"`
	TransferFeeUnits      string `json:"transfer_fee_units"`
	NativeAsset           Asset  `json:"native_asset"`
}

type AssetsResponse struct {
	APIVersion string  `json:"api_version"`
	NetworkID  string  `json:"network_id"`
	Assets     []Asset `json:"assets"`
}

type AddressValidationRequest struct {
	Address string `json:"address"`
}

type AddressValidationResponse struct {
	NetworkID string `json:"network_id"`
	Address   string `json:"address"`
	Valid     bool   `json:"valid"`
	Reason    string `json:"reason,omitempty"`
}

type AccountResponse struct {
	NetworkID             string `json:"network_id"`
	ChainHeight           int64  `json:"chain_height"`
	Address               string `json:"address"`
	Asset                 Asset  `json:"asset"`
	BalanceUnits          string `json:"balance_units"`
	AvailableBalanceUnits string `json:"available_balance_units"`
	NextNonce             int64  `json:"next_nonce"`
}

type LedgerTransaction struct {
	ID                    string `json:"id"`
	Type                  string `json:"type,omitempty"`
	NetworkID             string `json:"network_id"`
	From                  string `json:"from"`
	To                    string `json:"to"`
	AmountUnits           string `json:"amount_units"`
	FeeUnits              string `json:"fee_units"`
	Nonce                 int64  `json:"nonce"`
	Timestamp             string `json:"timestamp"`
	Signature             string `json:"signature"`
	Memo                  string `json:"memo,omitempty"`
	TokenID               string `json:"token_id,omitempty"`
	TokenName             string `json:"token_name,omitempty"`
	TokenSymbol           string `json:"token_symbol,omitempty"`
	TokenDecimals         *int   `json:"token_decimals,omitempty"`
	TokenCreationFeeUnits string `json:"token_creation_fee_units,omitempty"`
}

type BroadcastTransaction struct {
	ID          string `json:"id"`
	Type        string `json:"type,omitempty"`
	NetworkID   string `json:"network_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	AmountUnits string `json:"amount_units"`
	FeeUnits    string `json:"fee_units"`
	Nonce       int64  `json:"nonce"`
	Timestamp   string `json:"timestamp"`
	Signature   string `json:"signature"`
	Memo        string `json:"memo,omitempty"`
	TokenID     string `json:"token_id,omitempty"`
}

type AssetEvent struct {
	Cursor                string            `json:"cursor"`
	ID                    string            `json:"id"`
	Kind                  string            `json:"kind"`
	NetworkID             string            `json:"network_id"`
	BlockHeight           int64             `json:"block_height"`
	BlockHash             string            `json:"block_hash"`
	BlockTimestamp        int64             `json:"block_timestamp"`
	TransactionIndex      int               `json:"transaction_index"`
	ConfirmedAt           int64             `json:"confirmed_at"`
	Confirmations         int64             `json:"confirmations"`
	RequiredConfirmations int64             `json:"required_confirmations"`
	Final                 bool              `json:"final"`
	Asset                 Asset             `json:"asset"`
	Transaction           LedgerTransaction `json:"transaction"`
}

type EventsResponse struct {
	APIVersion  string       `json:"api_version"`
	NetworkID   string       `json:"network_id"`
	ChainHeight int64        `json:"chain_height"`
	Events      []AssetEvent `json:"events"`
	NextCursor  string       `json:"next_cursor"`
	HasMore     bool         `json:"has_more"`
}

type TransactionResponse struct {
	APIVersion            string            `json:"api_version"`
	NetworkID             string            `json:"network_id"`
	ChainHeight           int64             `json:"chain_height"`
	Status                string            `json:"status"`
	Confirmed             bool              `json:"confirmed"`
	Final                 bool              `json:"final"`
	Confirmations         int64             `json:"confirmations"`
	RequiredConfirmations int64             `json:"required_confirmations"`
	BlockHeight           *int64            `json:"block_height,omitempty"`
	BlockHash             string            `json:"block_hash,omitempty"`
	Transaction           LedgerTransaction `json:"transaction"`
}

type BroadcastRequest struct {
	Transaction BroadcastTransaction `json:"transaction"`
}

type BroadcastResponse struct {
	APIVersion    string `json:"api_version"`
	NetworkID     string `json:"network_id"`
	Status        string `json:"status"`
	TransactionID string `json:"transaction_id"`
	ConsensusHash string `json:"consensus_hash,omitempty"`
}
