package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultDataDirName     = "data"
	DefaultWalletDirName   = "wallets"
	DefaultMaxBlocks       = 60000
	DefaultMaxChainBytes   = 100 * 1024 * 1024
	DefaultCheckpointKeep  = 30000
	DefaultMaxPendingTx    = 10000
	DefaultMaxTxPerBlock   = 1000
	DefaultConfirmations   = 6
	DefaultMaxRequestBytes = 1 << 20
	DefaultRateLimit       = 600
	DefaultBlockInterval   = 5
	DefaultCometRetain     = int64(0)
	MaxCometRetain         = int64(100000000)
	ConsensusModeLegacy    = "legacy"
	ConsensusModeCometBFT  = "cometbft"
)

// ProductionMode enables strict startup checks for public/production nodes.
func ProductionMode() bool {
	return boolFromEnv("TEON_PRODUCTION", false)
}

// ConsensusMode selects the legacy local engine or CometBFT-backed consensus.
func ConsensusMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TEON_CONSENSUS_MODE"))) {
	case ConsensusModeCometBFT:
		return ConsensusModeCometBFT
	default:
		return ConsensusModeLegacy
	}
}

func UsesCometBFT() bool {
	return ConsensusMode() == ConsensusModeCometBFT
}

// CometABCIAddress is the private socket address CometBFT uses for ABCI.
func CometABCIAddress() string {
	if value := strings.TrimSpace(os.Getenv("TEON_COMETBFT_ABCI_ADDRESS")); value != "" {
		return value
	}
	return "tcp://127.0.0.1:26658"
}

// CometRPCURL is the private CometBFT RPC endpoint used to submit transactions.
func CometRPCURL() string {
	if value := strings.TrimSpace(os.Getenv("TEON_COMETBFT_RPC_URL")); value != "" {
		return strings.TrimRight(value, "/")
	}
	return "http://127.0.0.1:26657"
}

// CometRetainBlocks controls local CometBFT block retention. Zero keeps the
// full history and should be used by archive nodes.
func CometRetainBlocks() int64 {
	value := strings.TrimSpace(os.Getenv("TEON_COMETBFT_RETAIN_BLOCKS"))
	if value == "" {
		return DefaultCometRetain
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 || parsed > MaxCometRetain {
		return DefaultCometRetain
	}
	return parsed
}

// ProjectRoot returns the directory TEON should use for project-local data.
func ProjectRoot() string {
	if root := os.Getenv("TEON_PROJECT_DIR"); root != "" {
		return absPath(root)
	}

	cwd, err := os.Getwd()
	if err == nil {
		if _, statErr := os.Stat(filepath.Join(cwd, "go.mod")); statErr == nil {
			return absPath(cwd)
		}
	}

	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		if filepath.Base(dir) == "bin" {
			return filepath.Dir(dir)
		}
		return dir
	}

	return absPath(".")
}

// DataDir returns the directory for blockchain state and local runtime files.
func DataDir() string {
	if dir := os.Getenv("TEON_DATA_DIR"); dir != "" {
		return projectPath(dir)
	}
	return filepath.Join(ProjectRoot(), DefaultDataDirName)
}

// WalletDir returns the directory for wallet key files.
func WalletDir() string {
	if dir := os.Getenv("TEON_WALLET_DIR"); dir != "" {
		return projectPath(dir)
	}
	return filepath.Join(DataDir(), DefaultWalletDirName)
}

// BlockchainPath returns the blockchain storage file path.
func BlockchainPath() string {
	if path := os.Getenv("TEON_BLOCKCHAIN_PATH"); path != "" {
		return projectPath(path)
	}
	return filepath.Join(DataDir(), "blockchain.json")
}

// TransactionArchiveDir returns the directory for durable transaction receipts.
func TransactionArchiveDir() string {
	if dir := os.Getenv("TEON_TX_ARCHIVE_DIR"); dir != "" {
		return projectPath(dir)
	}
	return filepath.Join(DataDir(), "tx_archive")
}

// PeerStorePath returns the file path for persisted peer addresses.
func PeerStorePath() string {
	if path := os.Getenv("TEON_PEERS_PATH"); path != "" {
		return projectPath(path)
	}
	return filepath.Join(DataDir(), "peers.json")
}

// LoadProjectDotEnv loads .env from the project/release root without overriding
// variables that were already provided by the process manager.
func LoadProjectDotEnv() error {
	return LoadDotEnv(filepath.Join(ProjectRoot(), ".env"))
}

// LoadDotEnv loads simple KEY=value environment files.
func LoadDotEnv(path string) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}

		value = normalizeEnvValue(value)
		if key == "TEON_PROJECT_DIR" && value != "" && !filepath.IsAbs(value) {
			value = filepath.Join(filepath.Dir(path), value)
		}
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// MaxBlocksInMemory returns how many blocks to keep before checkpoint compaction.
func MaxBlocksInMemory() int {
	return DefaultMaxBlocks
}

// MaxChainBytes returns the maximum canonical chain JSON size before checkpointing.
func MaxChainBytes() int64 {
	return DefaultMaxChainBytes
}

// CheckpointKeepBlocks returns how many recent blocks remain after checkpointing.
func CheckpointKeepBlocks() int {
	return DefaultCheckpointKeep
}

// MaxPendingTransactions returns the maximum mempool size.
func MaxPendingTransactions() int {
	return DefaultMaxPendingTx
}

// MaxTransactionsPerBlock returns how many pending transactions can enter one block.
func MaxTransactionsPerBlock() int {
	return DefaultMaxTxPerBlock
}

// NetworkID returns the logical network id.
func NetworkID() string {
	if id := os.Getenv("TEON_NETWORK_ID"); id != "" {
		return id
	}
	return "teon-mainnet"
}

// RequiredConfirmations returns how many confirmations make a transaction final for APIs.
func RequiredConfirmations() int64 {
	return int64(intFromEnv("TEON_REQUIRED_CONFIRMATIONS", DefaultConfirmations))
}

// MaxRequestBytes returns the maximum accepted HTTP request body size.
func MaxRequestBytes() int64 {
	return int64(intFromEnv("TEON_MAX_REQUEST_BYTES", DefaultMaxRequestBytes))
}

// RateLimitPerMinute returns the per-client HTTP request limit. Zero disables it.
func RateLimitPerMinute() int {
	return intFromEnv("TEON_RATE_LIMIT_PER_MINUTE", DefaultRateLimit)
}

// TrustProxy allows a reverse proxy to provide the original client IP.
func TrustProxy() bool {
	return boolFromEnv("TEON_TRUST_PROXY", false)
}

// CORSOrigins returns browser origins allowed to call the node API.
func CORSOrigins() []string {
	value := strings.TrimSpace(os.Getenv("TEON_CORS_ORIGINS"))
	if value == "" {
		return nil
	}

	rawOrigins := strings.Split(value, ",")
	origins := make([]string, 0, len(rawOrigins))
	for _, origin := range rawOrigins {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			origins = append(origins, origin)
		}
	}
	if len(origins) == 0 {
		return nil
	}
	return origins
}

// BindAddress returns the interface used by the HTTP server.
func BindAddress() string {
	if address := strings.TrimSpace(os.Getenv("TEON_BIND_ADDRESS")); address != "" {
		return address
	}
	return "127.0.0.1"
}

// BlockProducer enables automatic block creation for this node.
func BlockProducer() bool {
	return boolFromEnv("TEON_BLOCK_PRODUCER", true)
}

// BlockInterval returns the automatic block interval in seconds.
func BlockInterval() int {
	value := intFromEnv("TEON_BLOCK_INTERVAL_SECONDS", DefaultBlockInterval)
	if value < 1 {
		return DefaultBlockInterval
	}
	if value > 3600 {
		return 3600
	}
	return value
}

// WebDir locates the bundled browser wallet in releases and the monorepo.
func WebDir() string {
	if dir := strings.TrimSpace(os.Getenv("TEON_WEB_DIR")); dir != "" {
		return projectPath(dir)
	}
	releaseDir := filepath.Join(ProjectRoot(), "web")
	if _, err := os.Stat(filepath.Join(releaseDir, "index.html")); err == nil {
		return releaseDir
	}
	return filepath.Join(filepath.Dir(ProjectRoot()), "web")
}

// ServeWeb enables the bundled browser wallet on this API process.
func ServeWeb() bool {
	return boolFromEnv("TEON_SERVE_WEB", true)
}

// AdminToken returns the optional token protecting dangerous admin endpoints.
func AdminToken() string {
	return os.Getenv("TEON_ADMIN_TOKEN")
}

// NodeID returns the local node identifier.
func NodeID() string {
	if id := os.Getenv("TEON_NODE_ID"); id != "" {
		return id
	}
	return "node-1"
}

// PublicURL returns the address other nodes should use to reach this node.
func PublicURL(port string) string {
	if url := os.Getenv("TEON_PUBLIC_URL"); url != "" {
		return strings.TrimRight(url, "/")
	}
	return "http://localhost:" + port
}

// BootstrapPeers returns configured peer URLs.
func BootstrapPeers() []string {
	value := os.Getenv("TEON_BOOTSTRAP_PEERS")
	if value == "" {
		return nil
	}

	rawPeers := strings.Split(value, ",")
	peers := make([]string, 0, len(rawPeers))
	for _, peer := range rawPeers {
		peer = strings.TrimSpace(peer)
		peer = strings.TrimRight(peer, "/")
		if peer != "" {
			peers = append(peers, peer)
		}
	}
	return peers
}

// NodeSecret returns the shared secret for protected node-to-node endpoints.
func NodeSecret() string {
	return os.Getenv("TEON_NODE_SECRET")
}

// IsUnsafeSecret returns true for empty/default secrets that should not protect production nodes.
func IsUnsafeSecret(secret string) bool {
	secret = strings.TrimSpace(secret)
	if len(secret) < 32 {
		return true
	}
	lower := strings.ToLower(secret)
	return strings.Contains(lower, "change-this") || strings.Contains(lower, "example") || strings.Contains(lower, "test-secret")
}

// EnsureRuntimeDirs creates project-local runtime directories.
func EnsureRuntimeDirs() error {
	if err := os.MkdirAll(DataDir(), 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(WalletDir(), 0700); err != nil {
		return err
	}
	return os.MkdirAll(TransactionArchiveDir(), 0700)
}

func boolFromEnv(name string, fallback bool) bool {
	value := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	if value == "" {
		return fallback
	}
	return value == "1" || value == "true" || value == "yes" || value == "on"
}

func intFromEnv(name string, fallback int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func normalizeEnvValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		first := value[0]
		last := value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			return value[1 : len(value)-1]
		}
	}
	if idx := strings.Index(value, " #"); idx >= 0 {
		value = strings.TrimSpace(value[:idx])
	}
	return value
}

func projectPath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(ProjectRoot(), path)
}

func absPath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Join(cwd, path)
}
