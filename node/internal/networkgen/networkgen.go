package networkgen

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	cmtcfg "github.com/cometbft/cometbft/config"
	"github.com/cometbft/cometbft/p2p"
	"github.com/cometbft/cometbft/privval"
	cmttypes "github.com/cometbft/cometbft/types"
	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

const (
	MinimumProductionValidators = 4
	DefaultP2PPort              = "26656"
	DefaultRetainBlocks         = int64(60000)
	MaxGenesisBytes             = int64(16 << 20)
	mainnetID                   = "teon-mainnet"
	// Pin independently of the files distributed with the release.
	mainnetGenesisSHA256 = "8cd301f74dba843ea10ae47927655c259c12893a75e15506b335317a3d4c6bed"
)

var (
	networkIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,49}$`)
	nodeNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,49}$`)
	nodeIDPattern    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	dnsNamePattern   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
)

type Options struct {
	OutputDir       string
	NetworkID       string
	Hosts           []string
	TreasuryAddress string
	Bootstrap       bool
}

type Manifest struct {
	NetworkID       string              `json:"network_id"`
	GenesisHash     string              `json:"genesis_sha256"`
	GeneratedAt     time.Time           `json:"generated_at"`
	Validators      []ManifestValidator `json:"validators"`
	TreasuryAddress string              `json:"treasury_address,omitempty"`
	Bootstrap       bool                `json:"bootstrap,omitempty"`
}

type ManifestValidator struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	P2PNodeID   string `json:"p2p_node_id"`
	Address     string `json:"validator_address"`
	VotingPower int64  `json:"voting_power"`
}

// FullNodeOptions describe a non-validator node that follows an existing chain.
type FullNodeOptions struct {
	OutputDir          string
	GenesisPath        string
	ExpectedGenesisSHA string
	Name               string
	Host               string
	Peers              []string
	Archive            bool
	ServeWeb           bool
}

// FullNodeManifest contains the public identity and trust anchors of a generated node.
type FullNodeManifest struct {
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	NetworkID   string   `json:"network_id"`
	GenesisHash string   `json:"genesis_sha256"`
	P2PNodeID   string   `json:"p2p_node_id"`
	Host        string   `json:"host,omitempty"`
	Peers       []string `json:"persistent_peers"`
	Archive     bool     `json:"archive"`
}

type generatedValidator struct {
	name       string
	host       string
	root       string
	cometHome  string
	config     *cmtcfg.Config
	nodeKey    *p2p.NodeKey
	genesisVal cmttypes.GenesisValidator
}

func validateNewNetworkID(networkID string) error {
	if networkID == mainnetID {
		return fmt.Errorf("%s already exists; use join-network or choose a unique --network-id", mainnetID)
	}
	if !networkIDPattern.MatchString(networkID) {
		return fmt.Errorf("network id must match %s", networkIDPattern)
	}
	return nil
}

// InitializeLocal creates a single-validator loopback network for development.
// It deliberately refuses to overwrite an existing CometBFT home.
func InitializeLocal(cometHome string, networkID string) error {
	if err := validateNewNetworkID(networkID); err != nil {
		return err
	}
	absoluteHome, err := filepath.Abs(strings.TrimSpace(cometHome))
	if err != nil || strings.TrimSpace(cometHome) == "" {
		return fmt.Errorf("valid CometBFT home is required")
	}
	if _, err := os.Stat(absoluteHome); err == nil {
		return fmt.Errorf("CometBFT home already exists: %s", absoluteHome)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect CometBFT home: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absoluteHome, "config"), 0o700); err != nil {
		return fmt.Errorf("create local config directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absoluteHome, "data"), 0o700); err != nil {
		return fmt.Errorf("create local data directory: %w", err)
	}

	config := productionConfig(absoluteHome, "teon-local", "127.0.0.1", []string{"127.0.0.1"})
	config.P2P.ListenAddress = "tcp://127.0.0.1:" + DefaultP2PPort
	config.P2P.ExternalAddress = ""
	config.P2P.AllowDuplicateIP = true
	config.P2P.PersistentPeers = ""
	if err := config.ValidateBasic(); err != nil {
		return fmt.Errorf("validate local CometBFT config: %w", err)
	}

	privateValidator := privval.GenFilePV(config.PrivValidatorKeyFile(), config.PrivValidatorStateFile())
	privateValidator.Save()
	publicKey, err := privateValidator.GetPubKey()
	if err != nil {
		return fmt.Errorf("get local validator public key: %w", err)
	}
	if _, err := p2p.LoadOrGenNodeKey(config.NodeKeyFile()); err != nil {
		return fmt.Errorf("generate local P2P key: %w", err)
	}
	genesis := &cmttypes.GenesisDoc{
		GenesisTime:     time.Now().UTC(),
		ChainID:         networkID,
		InitialHeight:   1,
		ConsensusParams: cmttypes.DefaultConsensusParams(),
		Validators: []cmttypes.GenesisValidator{{
			Address: publicKey.Address(),
			PubKey:  publicKey,
			Power:   10,
			Name:    "teon-local",
		}},
	}
	if err := genesis.ValidateAndComplete(); err != nil {
		return fmt.Errorf("validate local genesis: %w", err)
	}
	if err := genesis.SaveAs(config.GenesisFile()); err != nil {
		return fmt.Errorf("write local genesis: %w", err)
	}
	configPath := filepath.Join(absoluteHome, "config", "config.toml")
	cmtcfg.WriteConfigFile(configPath, config)
	if err := os.Chmod(configPath, 0o600); err != nil {
		return fmt.Errorf("protect local config: %w", err)
	}
	return nil
}

func Generate(options Options) (*Manifest, error) {
	outputDir, hosts, err := validateOptions(options)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(outputDir, 0o700); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}

	validators := make([]generatedValidator, 0, len(hosts))
	for i, host := range hosts {
		name := fmt.Sprintf("validator-%d", i+1)
		root := filepath.Join(outputDir, name)
		cometHome := filepath.Join(root, "data", "cometbft")
		configDir := filepath.Join(cometHome, "config")
		dataDir := filepath.Join(cometHome, "data")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s config directory: %w", name, err)
		}
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s data directory: %w", name, err)
		}

		config := productionConfig(cometHome, name, host, hosts)
		privateValidator := privval.GenFilePV(
			config.PrivValidatorKeyFile(),
			config.PrivValidatorStateFile(),
		)
		privateValidator.Save()
		publicKey, err := privateValidator.GetPubKey()
		if err != nil {
			return nil, fmt.Errorf("get %s validator public key: %w", name, err)
		}
		nodeKey, err := p2p.LoadOrGenNodeKey(config.NodeKeyFile())
		if err != nil {
			return nil, fmt.Errorf("generate %s P2P key: %w", name, err)
		}
		validators = append(validators, generatedValidator{
			name:      name,
			host:      host,
			root:      root,
			cometHome: cometHome,
			config:    config,
			nodeKey:   nodeKey,
			genesisVal: cmttypes.GenesisValidator{
				Address: publicKey.Address(),
				PubKey:  publicKey,
				Power:   10,
				Name:    name,
			},
		})
	}

	genesis := &cmttypes.GenesisDoc{
		GenesisTime:     time.Now().UTC(),
		ChainID:         options.NetworkID,
		InitialHeight:   1,
		ConsensusParams: cmttypes.DefaultConsensusParams(),
		Validators:      make([]cmttypes.GenesisValidator, len(validators)),
	}
	if options.TreasuryAddress != "" {
		genesis.AppState, err = json.Marshal(validatorpolicy.Genesis{Version: validatorpolicy.Version, TreasuryAddress: options.TreasuryAddress, Bootstrap: options.Bootstrap})
		if err != nil {
			return nil, err
		}
	}
	for i := range validators {
		genesis.Validators[i] = validators[i].genesisVal
	}
	if err := genesis.ValidateAndComplete(); err != nil {
		return nil, fmt.Errorf("validate genesis: %w", err)
	}

	for i := range validators {
		validator := &validators[i]
		validator.config.P2P.PersistentPeers = persistentPeers(validators, i)
		if err := validator.config.ValidateBasic(); err != nil {
			return nil, fmt.Errorf("validate %s CometBFT config: %w", validator.name, err)
		}
		configPath := filepath.Join(validator.cometHome, "config", "config.toml")
		cmtcfg.WriteConfigFile(configPath, validator.config)
		if err := os.Chmod(configPath, 0o600); err != nil {
			return nil, fmt.Errorf("protect %s config: %w", validator.name, err)
		}
		if err := genesis.SaveAs(filepath.Join(validator.cometHome, "config", "genesis.json")); err != nil {
			return nil, fmt.Errorf("write %s genesis: %w", validator.name, err)
		}
		adminToken, err := randomHex(32)
		if err != nil {
			return nil, fmt.Errorf("generate %s admin token: %w", validator.name, err)
		}
		if err := writeEnv(validator.root, options.NetworkID, validator.name, adminToken); err != nil {
			return nil, err
		}
	}

	genesisBytes, err := os.ReadFile(filepath.Join(validators[0].cometHome, "config", "genesis.json"))
	if err != nil {
		return nil, fmt.Errorf("read generated genesis: %w", err)
	}
	genesisHash := sha256.Sum256(genesisBytes)
	manifest := &Manifest{
		NetworkID:       options.NetworkID,
		GenesisHash:     hex.EncodeToString(genesisHash[:]),
		GeneratedAt:     time.Now().UTC(),
		Validators:      make([]ManifestValidator, len(validators)),
		TreasuryAddress: options.TreasuryAddress,
		Bootstrap:       options.Bootstrap,
	}
	for i, validator := range validators {
		manifest.Validators[i] = ManifestValidator{
			Name:        validator.name,
			Host:        validator.host,
			P2PNodeID:   string(validator.nodeKey.ID()),
			Address:     validator.genesisVal.Address.String(),
			VotingPower: validator.genesisVal.Power,
		}
	}
	if err := writeJSON(filepath.Join(outputDir, "NETWORK.json"), manifest, 0o600); err != nil {
		return nil, err
	}
	return manifest, nil
}

// GenerateFullNode creates a unique non-validator bundle for an existing network.
// The caller must obtain the genesis hash and peer endpoints through a trusted channel.
func GenerateFullNode(options FullNodeOptions) (*FullNodeManifest, error) {
	outputDir, outputExists, err := fullNodeOutputDir(options.OutputDir)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(options.Name)
	if !nodeNamePattern.MatchString(name) {
		return nil, fmt.Errorf("node name must match %s", nodeNamePattern)
	}
	host := strings.TrimSpace(options.Host)
	if host != "" && !validHost(host) {
		return nil, fmt.Errorf("invalid node host %q", options.Host)
	}
	expectedHash := strings.ToLower(strings.TrimSpace(options.ExpectedGenesisSHA))
	if !sha256Pattern.MatchString(expectedHash) {
		return nil, fmt.Errorf("trusted genesis SHA-256 must be 64 lowercase hex characters")
	}
	peers, peerHosts, err := validatePersistentPeers(options.Peers)
	if err != nil {
		return nil, err
	}

	genesisPath, err := filepath.Abs(strings.TrimSpace(options.GenesisPath))
	if err != nil || strings.TrimSpace(options.GenesisPath) == "" {
		return nil, fmt.Errorf("valid genesis path is required")
	}
	info, err := os.Stat(genesisPath)
	if err != nil {
		return nil, fmt.Errorf("inspect genesis: %w", err)
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > MaxGenesisBytes {
		return nil, fmt.Errorf("genesis must be a non-empty file no larger than %d bytes", MaxGenesisBytes)
	}
	genesisBytes, err := os.ReadFile(genesisPath)
	if err != nil {
		return nil, fmt.Errorf("read genesis: %w", err)
	}
	genesisHash := sha256.Sum256(genesisBytes)
	actualHash := hex.EncodeToString(genesisHash[:])
	if actualHash != expectedHash {
		return nil, fmt.Errorf("genesis SHA-256 mismatch: expected %s, got %s", expectedHash, actualHash)
	}
	genesis, err := cmttypes.GenesisDocFromJSON(genesisBytes)
	if err != nil {
		return nil, fmt.Errorf("parse genesis: %w", err)
	}
	if genesis.ChainID == mainnetID && actualHash != mainnetGenesisSHA256 {
		return nil, fmt.Errorf("genesis does not match the pinned %s fingerprint", mainnetID)
	}
	if err := genesis.ValidateAndComplete(); err != nil {
		return nil, fmt.Errorf("validate genesis: %w", err)
	}
	if !networkIDPattern.MatchString(genesis.ChainID) {
		return nil, fmt.Errorf("genesis chain id must match %s", networkIDPattern)
	}
	if len(genesis.Validators) < MinimumProductionValidators {
		var policy validatorpolicy.Genesis
		if json.Unmarshal(genesis.AppState, &policy) != nil || !policy.Bootstrap || policy.Version != validatorpolicy.Version ||
			!transaction.IsAddressForNetwork(genesis.ChainID, policy.TreasuryAddress) || len(genesis.Validators) < 2 {
			return nil, fmt.Errorf("trusted production genesis requires at least %d validators or an explicit two-validator bootstrap policy", MinimumProductionValidators)
		}
	}

	if !outputExists {
		if err := os.Mkdir(outputDir, 0o700); err != nil {
			return nil, fmt.Errorf("create output directory: %w", err)
		}
	}
	cometHome := filepath.Join(outputDir, "data", "cometbft")
	configDir := filepath.Join(cometHome, "config")
	dataDir := filepath.Join(cometHome, "data")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("create full-node config directory: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create full-node data directory: %w", err)
	}

	allHosts := append([]string(nil), peerHosts...)
	if host != "" {
		allHosts = append(allHosts, host)
	}
	config := productionConfig(cometHome, name, host, allHosts)
	config.P2P.PersistentPeers = strings.Join(peers, ",")
	privateValidator := privval.GenFilePV(config.PrivValidatorKeyFile(), config.PrivValidatorStateFile())
	privateValidator.Save()
	nodeKey, err := p2p.LoadOrGenNodeKey(config.NodeKeyFile())
	if err != nil {
		return nil, fmt.Errorf("generate full-node P2P key: %w", err)
	}
	if err := config.ValidateBasic(); err != nil {
		return nil, fmt.Errorf("validate full-node CometBFT config: %w", err)
	}
	configPath := filepath.Join(configDir, "config.toml")
	cmtcfg.WriteConfigFile(configPath, config)
	if err := os.Chmod(configPath, 0o600); err != nil {
		return nil, fmt.Errorf("protect full-node config: %w", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "genesis.json"), genesisBytes, 0o600); err != nil {
		return nil, fmt.Errorf("write trusted genesis: %w", err)
	}
	adminToken, err := randomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generate full-node admin token: %w", err)
	}
	retainBlocks := DefaultRetainBlocks
	if options.Archive {
		retainBlocks = 0
	}
	if err := writeNodeEnv(outputDir, genesis.ChainID, name, adminToken, retainBlocks, options.ServeWeb); err != nil {
		return nil, err
	}

	manifest := &FullNodeManifest{
		Name:        name,
		Role:        "full-node",
		NetworkID:   genesis.ChainID,
		GenesisHash: actualHash,
		P2PNodeID:   string(nodeKey.ID()),
		Host:        host,
		Peers:       peers,
		Archive:     options.Archive,
	}
	if err := writeJSON(filepath.Join(outputDir, "NODE.json"), manifest, 0o600); err != nil {
		return nil, err
	}
	return manifest, nil
}

func validateOptions(options Options) (string, []string, error) {
	if err := validateNewNetworkID(options.NetworkID); err != nil {
		return "", nil, err
	}
	minimum := MinimumProductionValidators
	if options.Bootstrap {
		minimum = 2
	}
	if len(options.Hosts) < minimum || len(options.Hosts) > validatorpolicy.MaxValidators {
		return "", nil, fmt.Errorf("network requires %d to %d validators", minimum, validatorpolicy.MaxValidators)
	}
	if (options.TreasuryAddress != "" || options.Bootstrap) && !transaction.IsAddressForNetwork(options.NetworkID, options.TreasuryAddress) {
		return "", nil, fmt.Errorf("valid reserved treasury address required")
	}
	outputDir, err := newOutputDir(options.OutputDir)
	if err != nil {
		return "", nil, err
	}

	hosts := make([]string, len(options.Hosts))
	seen := make(map[string]bool, len(options.Hosts))
	for i, rawHost := range options.Hosts {
		host := strings.TrimSpace(rawHost)
		if !validHost(host) {
			return "", nil, fmt.Errorf("invalid validator host %q", rawHost)
		}
		key := strings.ToLower(host)
		if seen[key] {
			return "", nil, fmt.Errorf("duplicate validator host %q", host)
		}
		seen[key] = true
		hosts[i] = host
	}
	return outputDir, hosts, nil
}

func productionConfig(root string, name string, host string, allHosts []string) *cmtcfg.Config {
	config := cmtcfg.DefaultConfig()
	config.SetRoot(root)
	config.Moniker = name
	config.ProxyApp = "tcp://127.0.0.1:26658"
	config.RPC.ListenAddress = "tcp://127.0.0.1:26657"
	config.RPC.GRPCListenAddress = ""
	config.RPC.Unsafe = false
	config.RPC.CORSAllowedOrigins = nil
	config.P2P.ListenAddress = "tcp://0.0.0.0:" + DefaultP2PPort
	if host != "" {
		config.P2P.ExternalAddress = net.JoinHostPort(host, DefaultP2PPort)
	} else {
		config.P2P.ExternalAddress = ""
	}
	config.P2P.PexReactor = true
	config.P2P.SeedMode = false
	publicPeers := allHostsPublic(allHosts)
	config.P2P.AllowDuplicateIP = !publicPeers
	config.P2P.AddrBookStrict = publicPeers
	config.Mempool.Size = 10000
	config.Mempool.CacheSize = 20000
	config.Mempool.MaxTxBytes = 1 << 20
	config.Mempool.MaxTxsBytes = 256 << 20
	config.Consensus.CreateEmptyBlocks = false
	config.Consensus.CreateEmptyBlocksInterval = 0
	config.Storage.DiscardABCIResponses = false
	return config
}

func persistentPeers(validators []generatedValidator, self int) string {
	peers := make([]string, 0, len(validators)-1)
	for i, validator := range validators {
		if i == self {
			continue
		}
		peers = append(peers, fmt.Sprintf(
			"%s@%s",
			validator.nodeKey.ID(),
			net.JoinHostPort(validator.host, DefaultP2PPort),
		))
	}
	return strings.Join(peers, ",")
}

func writeEnv(root string, networkID string, nodeID string, adminToken string) error {
	return writeNodeEnv(root, networkID, nodeID, adminToken, DefaultRetainBlocks, false)
}

func writeNodeEnv(root string, networkID string, nodeID string, adminToken string, retainBlocks int64, serveWeb bool) error {
	content := fmt.Sprintf(`TEON_PORT=8080
TEON_BIND_ADDRESS=127.0.0.1
TEON_NETWORK_ID=%s
TEON_PRODUCTION=true
TEON_CONSENSUS_MODE=cometbft
TEON_NODE_ID=%s
TEON_BLOCK_PRODUCER=false
TEON_ADMIN_TOKEN=%s
TEON_COMETBFT_HOME=./data/cometbft
TEON_COMETBFT_ABCI_ADDRESS=tcp://127.0.0.1:26658
TEON_COMETBFT_RPC_URL=http://127.0.0.1:26657
TEON_COMETBFT_RETAIN_BLOCKS=%d
TEON_PROJECT_DIR=.
TEON_DATA_DIR=./data/teon
TEON_SERVE_WEB=%t
TEON_CORS_ORIGINS=
TEON_TRUST_PROXY=false
TEON_REQUIRED_CONFIRMATIONS=1
TEON_MAX_REQUEST_BYTES=1048576
TEON_RATE_LIMIT_PER_MINUTE=600
`, networkID, nodeID, adminToken, retainBlocks, serveWeb)
	path := filepath.Join(root, ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write %s environment: %w", nodeID, err)
	}
	return nil
}

func newOutputDir(raw string) (string, error) {
	outputDir, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("valid output directory is required")
	}
	if _, err := os.Stat(outputDir); err == nil {
		return "", fmt.Errorf("output directory already exists: %s", outputDir)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("inspect output directory: %w", err)
	}
	return outputDir, nil
}

func fullNodeOutputDir(raw string) (string, bool, error) {
	outputDir, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return "", false, fmt.Errorf("valid output directory is required")
	}
	info, err := os.Stat(outputDir)
	if os.IsNotExist(err) {
		return outputDir, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("inspect output directory: %w", err)
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("output path is not a directory: %s", outputDir)
	}
	for _, forbidden := range []string{".env", "NODE.json", filepath.Join("data", "cometbft")} {
		if _, err := os.Stat(filepath.Join(outputDir, forbidden)); err == nil {
			return "", false, fmt.Errorf("refusing to overwrite existing full-node state: %s", filepath.Join(outputDir, forbidden))
		} else if !os.IsNotExist(err) {
			return "", false, fmt.Errorf("inspect full-node output: %w", err)
		}
	}
	if !regularFileExists(filepath.Join(outputDir, "VERSION")) ||
		(!regularFileExists(filepath.Join(outputDir, "bin", "teonctl")) &&
			!regularFileExists(filepath.Join(outputDir, "bin", "teonctl.exe"))) {
		return "", false, fmt.Errorf("existing output directory must be a clean extracted TEON release")
	}
	return outputDir, true, nil
}

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func validatePersistentPeers(rawPeers []string) ([]string, []string, error) {
	if len(rawPeers) < 2 {
		return nil, nil, fmt.Errorf("full node requires at least two trusted persistent peers")
	}
	peers := make([]string, 0, len(rawPeers))
	hosts := make([]string, 0, len(rawPeers))
	seenIDs := make(map[string]bool, len(rawPeers))
	seenEndpoints := make(map[string]bool, len(rawPeers))
	for _, rawPeer := range rawPeers {
		peer := strings.TrimSpace(rawPeer)
		parts := strings.Split(peer, "@")
		if len(parts) != 2 || !nodeIDPattern.MatchString(parts[0]) {
			return nil, nil, fmt.Errorf("invalid persistent peer %q; expected 40-lowercase-hex-node-id@host:port", rawPeer)
		}
		host, portText, err := net.SplitHostPort(parts[1])
		if err != nil || !validHost(host) {
			return nil, nil, fmt.Errorf("invalid persistent peer endpoint %q", rawPeer)
		}
		port, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || port == 0 {
			return nil, nil, fmt.Errorf("invalid persistent peer port %q", rawPeer)
		}
		if seenIDs[parts[0]] || seenEndpoints[strings.ToLower(parts[1])] {
			return nil, nil, fmt.Errorf("duplicate persistent peer %q", rawPeer)
		}
		seenIDs[parts[0]] = true
		seenEndpoints[strings.ToLower(parts[1])] = true
		peers = append(peers, peer)
		hosts = append(hosts, host)
	}
	return peers, hosts, nil
}

func writeJSON(path string, value any, mode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, mode); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

func randomHex(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func validHost(host string) bool {
	if host == "" || strings.ContainsAny(host, "/@ \t\r\n") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !ip.IsUnspecified() && !ip.IsMulticast()
	}
	if len(host) > 253 || !dnsNamePattern.MatchString(host) || strings.Contains(host, "..") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

func allHostsPublic(hosts []string) bool {
	for _, host := range hosts {
		ip := net.ParseIP(host)
		if ip != nil && (!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback()) {
			return false
		}
	}
	return true
}
