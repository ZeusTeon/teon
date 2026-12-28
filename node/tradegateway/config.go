package tradegateway

import (
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"teon.network/config"
	"teon.network/transaction"
)

const defaultRails = "btc|BTC|Bitcoin;eth|ETH|Ethereum;sol|SOL|Solana;ton|TON|TON;xrp|XRP|XRP Ledger;xmr|XMR|Monero;ada|ADA|Cardano;usdterc20|USDT|Ethereum (ERC20);usdttrc20|USDT|TRON (TRC20);usdtsol|USDT|Solana"

var railIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

type Rail struct {
	ID              string `json:"id"`
	Asset           string `json:"asset"`
	Network         string `json:"network"`
	WalletConnector string `json:"wallet_connector"`
}

type Config struct {
	Enabled           bool
	BindAddress       string
	Port              string
	PublicURL         string
	NodeURL           string
	DataDir           string
	AdminToken        string
	AllowedOrigin     string
	PriceUSD          string
	PriceMicros       *big.Int
	MinimumTEON       string
	MinimumTEONUnits  *big.Int
	MaximumTEON       string
	MaximumTEONUnits  *big.Int
	SettlementAddress string
	ProviderAPIBase   string
	ProviderAPIKey    string
	ProviderIPNSecret string
	Rails             []Rail
	QuoteTTL          time.Duration
	RequestLimit      int
}

type PublicConfig struct {
	Enabled           bool          `json:"enabled"`
	Mode              string        `json:"mode"`
	Provider          string        `json:"provider"`
	PriceUSD          string        `json:"teon_usd_price"`
	MinimumTEON       string        `json:"minimum_teon"`
	MaximumTEON       string        `json:"maximum_teon"`
	SettlementAddress string        `json:"settlement_address,omitempty"`
	QuoteTTLSeconds   int64         `json:"quote_ttl_seconds"`
	Rails             []Rail        `json:"rails"`
	SaleInventory     SaleInventory `json:"sale_inventory"`
}

func LoadConfig() (Config, error) {
	enabled, err := booleanEnv("TEON_TRADE_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	priceUSD := envOr("TEON_TRADE_TEON_USD_PRICE", "0.01")
	priceMicros, err := parseDecimal(priceUSD, usdDecimals)
	if err != nil || priceMicros.Sign() <= 0 {
		return Config{}, fmt.Errorf("invalid TEON_TRADE_TEON_USD_PRICE")
	}
	minimumTEON := envOr("TEON_TRADE_MIN_TEON", "100")
	minimumUnits, err := parseDecimal(minimumTEON, teonDecimals)
	if err != nil || minimumUnits.Sign() <= 0 {
		return Config{}, fmt.Errorf("invalid TEON_TRADE_MIN_TEON")
	}
	maximumTEON := envOr("TEON_TRADE_MAX_TEON", "1000000")
	maximumUnits, err := parseDecimal(maximumTEON, teonDecimals)
	if err != nil || maximumUnits.Cmp(minimumUnits) < 0 {
		return Config{}, fmt.Errorf("invalid TEON_TRADE_MAX_TEON")
	}
	rails, err := parseRails(envOr("TEON_TRADE_RAILS", defaultRails))
	if err != nil {
		return Config{}, err
	}
	quoteTTLSeconds, err := positiveEnvInt("TEON_TRADE_QUOTE_TTL_SECONDS", 900, 60, 3600)
	if err != nil {
		return Config{}, err
	}
	requestLimit, err := positiveEnvInt("TEON_TRADE_RATE_LIMIT_PER_MINUTE", 60, 10, 10000)
	if err != nil {
		return Config{}, err
	}

	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("TEON_TRADE_PUBLIC_URL")), "/")
	allowedOrigin := strings.TrimRight(
		strings.TrimSpace(os.Getenv("TEON_TRADE_ALLOWED_ORIGIN")),
		"/",
	)
	if allowedOrigin == "" {
		allowedOrigin = publicURL
	}
	dataDir := envOr("TEON_TRADE_DATA_DIR", "./data/trade")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(config.ProjectRoot(), dataDir)
	}
	cfg := Config{
		Enabled:           enabled,
		BindAddress:       envOr("TEON_TRADE_BIND_ADDRESS", "127.0.0.1"),
		Port:              envOr("TEON_TRADE_PORT", "8090"),
		PublicURL:         publicURL,
		NodeURL:           strings.TrimRight(envOr("TEON_TRADE_NODE_URL", "http://127.0.0.1:8080"), "/"),
		DataDir:           filepath.Clean(dataDir),
		AdminToken:        strings.TrimSpace(os.Getenv("TEON_TRADE_ADMIN_TOKEN")),
		AllowedOrigin:     allowedOrigin,
		PriceUSD:          formatDecimal(priceMicros, usdDecimals),
		PriceMicros:       priceMicros,
		MinimumTEON:       formatDecimal(minimumUnits, teonDecimals),
		MinimumTEONUnits:  minimumUnits,
		MaximumTEON:       formatDecimal(maximumUnits, teonDecimals),
		MaximumTEONUnits:  maximumUnits,
		SettlementAddress: strings.ToLower(strings.TrimSpace(os.Getenv("TEON_TRADE_SETTLEMENT_ADDRESS"))),
		ProviderAPIBase:   strings.TrimRight(envOr("TEON_TRADE_NOWPAYMENTS_API_BASE", "https://api.nowpayments.io/v1"), "/"),
		ProviderAPIKey:    strings.TrimSpace(os.Getenv("TEON_TRADE_NOWPAYMENTS_API_KEY")),
		ProviderIPNSecret: strings.TrimSpace(os.Getenv("TEON_TRADE_NOWPAYMENTS_IPN_SECRET")),
		Rails:             rails,
		QuoteTTL:          time.Duration(quoteTTLSeconds) * time.Second,
		RequestLimit:      requestLimit,
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (cfg Config) Public() PublicConfig {
	public := PublicConfig{
		Enabled:         cfg.Enabled,
		Mode:            "operator_settlement",
		Provider:        "nowpayments",
		PriceUSD:        cfg.PriceUSD,
		MinimumTEON:     cfg.MinimumTEON,
		MaximumTEON:     cfg.MaximumTEON,
		QuoteTTLSeconds: int64(cfg.QuoteTTL / time.Second),
		Rails:           append([]Rail(nil), cfg.Rails...),
	}
	if cfg.Enabled {
		public.SettlementAddress = cfg.SettlementAddress
	}
	return public
}

func (cfg Config) ListenAddress() string {
	return net.JoinHostPort(cfg.BindAddress, cfg.Port)
}

func (cfg Config) validate() error {
	if net.ParseIP(cfg.BindAddress) == nil {
		return fmt.Errorf("TEON_TRADE_BIND_ADDRESS must be an IP address")
	}
	if _, err := strconv.ParseUint(cfg.Port, 10, 16); err != nil || cfg.Port == "0" {
		return fmt.Errorf("invalid TEON_TRADE_PORT")
	}
	if _, err := safeServiceURL(cfg.NodeURL); err != nil {
		return fmt.Errorf("invalid TEON_TRADE_NODE_URL: %w", err)
	}
	if _, err := httpsURL(cfg.ProviderAPIBase); err != nil {
		return fmt.Errorf("invalid TEON_TRADE_NOWPAYMENTS_API_BASE: %w", err)
	}
	if cfg.AllowedOrigin != "" {
		if _, err := httpsOrigin(cfg.AllowedOrigin); err != nil {
			return fmt.Errorf("TEON_TRADE_ALLOWED_ORIGIN must be an HTTPS origin")
		}
	}
	if !cfg.Enabled {
		return nil
	}
	if _, err := httpsOrigin(cfg.PublicURL); err != nil {
		return fmt.Errorf("TEON_TRADE_ENABLED=true requires HTTPS TEON_TRADE_PUBLIC_URL")
	}
	if !transaction.IsAddress(cfg.SettlementAddress) {
		return fmt.Errorf("TEON_TRADE_ENABLED=true requires a valid TEON_TRADE_SETTLEMENT_ADDRESS")
	}
	if config.IsUnsafeSecret(cfg.AdminToken) {
		return fmt.Errorf("TEON_TRADE_ENABLED=true requires a strong TEON_TRADE_ADMIN_TOKEN")
	}
	if len(cfg.ProviderAPIKey) < 16 {
		return fmt.Errorf("TEON_TRADE_ENABLED=true requires TEON_TRADE_NOWPAYMENTS_API_KEY")
	}
	if len(cfg.ProviderIPNSecret) < 16 {
		return fmt.Errorf("TEON_TRADE_ENABLED=true requires TEON_TRADE_NOWPAYMENTS_IPN_SECRET")
	}
	return nil
}

func parseRails(value string) ([]Rail, error) {
	var rails []Rail
	seen := make(map[string]bool)
	for _, item := range strings.Split(value, ";") {
		parts := strings.Split(item, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("TEON_TRADE_RAILS entries must use provider_code|asset|network")
		}
		rail := Rail{
			ID:      strings.ToLower(strings.TrimSpace(parts[0])),
			Asset:   strings.ToUpper(strings.TrimSpace(parts[1])),
			Network: strings.TrimSpace(parts[2]),
		}
		rail.WalletConnector = walletConnectorForRail(rail.ID)
		if !railIDPattern.MatchString(rail.ID) || rail.Asset == "" || len(rail.Asset) > 16 ||
			rail.Network == "" || len(rail.Network) > 64 || seen[rail.ID] {
			return nil, fmt.Errorf("invalid or duplicate trade rail %q", rail.ID)
		}
		seen[rail.ID] = true
		rails = append(rails, rail)
	}
	if len(rails) == 0 || len(rails) > 32 {
		return nil, fmt.Errorf("TEON_TRADE_RAILS must contain 1 to 32 entries")
	}
	return rails, nil
}

func walletConnectorForRail(id string) string {
	switch id {
	case "eth", "usdterc20":
		return "evm"
	case "sol", "usdtsol":
		return "solana"
	case "usdttrc20":
		return "tron"
	default:
		return "manual"
	}
}

func safeServiceURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.Path != "" && parsed.Path != "/" ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("root HTTP(S) URL required")
	}
	if parsed.Scheme == "https" {
		return parsed, nil
	}
	host := parsed.Hostname()
	if parsed.Scheme != "http" || (host != "localhost" && net.ParseIP(host) == nil) {
		return nil, fmt.Errorf("remote services require HTTPS")
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("plain HTTP is allowed only on loopback")
	}
	return parsed, nil
}

func httpsURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("HTTPS URL required")
	}
	return parsed, nil
}

func httpsOrigin(value string) (*url.URL, error) {
	parsed, err := httpsURL(value)
	if err != nil || (parsed.Path != "" && parsed.Path != "/") {
		return nil, fmt.Errorf("HTTPS origin required")
	}
	return parsed, nil
}

func envOr(key string, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func booleanEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", key)
	}
	return parsed, nil
}

func positiveEnvInt(key string, fallback int, minimum int, maximum int) (int, error) {
	value := envOr(key, strconv.Itoa(fallback))
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, fmt.Errorf("%s must be between %d and %d", key, minimum, maximum)
	}
	return parsed, nil
}
