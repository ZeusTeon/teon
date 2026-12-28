package networkgen

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cometbft/cometbft/p2p"
	cmttypes "github.com/cometbft/cometbft/types"
	"teon.network/wallet"
)

func TestMainnetIdentityIsReserved(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "new")
	if err := InitializeLocal(output, mainnetID); err == nil {
		t.Fatal("local genesis reused mainnet id")
	}
	_, err := Generate(Options{OutputDir: output, NetworkID: mainnetID,
		Hosts: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"}})
	if err == nil {
		t.Fatal("independent network reused mainnet id")
	}
	// Even a matching manifest and genesis must agree with the independent pin.
	file := filepath.Join(root, "genesis.json")
	genesis, err := os.ReadFile("../../networks/teon-mainnet/genesis.json")
	if err != nil {
		t.Fatal(err)
	}
	modified := bytes.Replace(genesis, []byte("validator-1"), []byte("other-validator"), 1)
	if err := os.WriteFile(file, modified, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GenerateFullNode(FullNodeOptions{
		OutputDir: output, Name: "local", GenesisPath: file,
		ExpectedGenesisSHA: fmt.Sprintf("%x", sha256.Sum256(modified)),
		Peers:              []string{strings.Repeat("a", 40) + "@10.0.0.1:26656", strings.Repeat("b", 40) + "@10.0.0.2:26656"},
	})
	if err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("expected a mainnet fingerprint error, got %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("rejected network initialization wrote output")
	}
}

func TestExplicitBootstrapReservesTreasuryAndAllowsFullNode(t *testing.T) {
	root := t.TempDir()
	treasury, err := wallet.CreateWallet("test treasury")
	if err != nil {
		t.Fatal(err)
	}
	networkRoot := filepath.Join(root, "network")
	manifest, err := Generate(Options{OutputDir: networkRoot, NetworkID: "teon-bootstrap", Hosts: []string{"10.0.0.1", "10.0.0.2"}, Bootstrap: true, TreasuryAddress: treasury.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	if !manifest.Bootstrap || manifest.TreasuryAddress != treasury.PublicKey {
		t.Fatal("bootstrap trust metadata missing")
	}
	var peers []string
	for _, v := range manifest.Validators {
		peers = append(peers, v.P2PNodeID+"@"+v.Host+":26656")
	}
	_, err = GenerateFullNode(FullNodeOptions{OutputDir: filepath.Join(root, "api"), Name: "api-node", GenesisPath: filepath.Join(networkRoot, "validator-1/data/cometbft/config/genesis.json"), ExpectedGenesisSHA: manifest.GenesisHash, Peers: peers})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateCreatesIndependentFourValidatorNetwork(t *testing.T) {
	output := filepath.Join(t.TempDir(), "network")
	manifest, err := Generate(Options{
		OutputDir: output,
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.10.0.1", "10.10.0.2", "10.10.0.3", "10.10.0.4"},
	})
	if err != nil {
		t.Fatalf("generate network: %v", err)
	}
	if len(manifest.Validators) != 4 {
		t.Fatalf("validators = %d", len(manifest.Validators))
	}

	var canonicalGenesis []byte
	nodeIDs := make(map[string]bool)
	for i := 1; i <= 4; i++ {
		root := filepath.Join(output, fmt.Sprintf("validator-%d", i))
		cometHome := filepath.Join(root, "data", "cometbft")
		genesisPath := filepath.Join(cometHome, "config", "genesis.json")
		genesisBytes, err := os.ReadFile(genesisPath)
		if err != nil {
			t.Fatal(err)
		}
		if canonicalGenesis == nil {
			canonicalGenesis = genesisBytes
		} else if !bytes.Equal(canonicalGenesis, genesisBytes) {
			t.Fatal("validators received different genesis files")
		}
		genesis, err := cmttypes.GenesisDocFromFile(genesisPath)
		if err != nil {
			t.Fatal(err)
		}
		if genesis.ChainID != "teon-testnet" || len(genesis.Validators) != 4 {
			t.Fatalf("unexpected genesis: chain=%s validators=%d", genesis.ChainID, len(genesis.Validators))
		}

		nodeKey, err := p2p.LoadNodeKey(filepath.Join(cometHome, "config", "node_key.json"))
		if err != nil {
			t.Fatal(err)
		}
		if nodeIDs[string(nodeKey.ID())] {
			t.Fatal("duplicate P2P node ID")
		}
		nodeIDs[string(nodeKey.ID())] = true

		configBytes, err := os.ReadFile(filepath.Join(cometHome, "config", "config.toml"))
		if err != nil {
			t.Fatal(err)
		}
		configText := string(configBytes)
		if strings.Count(configText, "@10.10.0.") != 3 {
			t.Fatalf("validator %d persistent peers were not generated:\n%s", i, configText)
		}
		if !strings.Contains(configText, "create_empty_blocks = false") {
			t.Fatalf("validator %d creates empty blocks", i)
		}
		if !strings.Contains(configText, "allow_duplicate_ip = true") {
			t.Fatalf("validator %d private-network config rejects shared IPs", i)
		}

		envPath := filepath.Join(root, ".env")
		envBytes, err := os.ReadFile(envPath)
		if err != nil {
			t.Fatal(err)
		}
		envText := string(envBytes)
		if !strings.Contains(envText, "TEON_CONSENSUS_MODE=cometbft") ||
			!strings.Contains(envText, "TEON_COMETBFT_RETAIN_BLOCKS=60000") {
			t.Fatalf("validator %d environment is incomplete:\n%s", i, envText)
		}
		info, err := os.Stat(envPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("validator %d .env permissions = %o", i, info.Mode().Perm())
		}
	}
}

func TestInitializeLocalCreatesLoopbackNetworkAndRefusesOverwrite(t *testing.T) {
	home := filepath.Join(t.TempDir(), "cometbft")
	if err := InitializeLocal(home, "teon-localnet"); err != nil {
		t.Fatalf("initialize local network: %v", err)
	}
	genesis, err := cmttypes.GenesisDocFromFile(filepath.Join(home, "config", "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if genesis.ChainID != "teon-localnet" || len(genesis.Validators) != 1 {
		t.Fatalf("unexpected local genesis: chain=%s validators=%d", genesis.ChainID, len(genesis.Validators))
	}
	configBytes, err := os.ReadFile(filepath.Join(home, "config", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(configBytes), `laddr = "tcp://127.0.0.1:26656"`) {
		t.Fatal("local P2P listener is not loopback-only")
	}
	if err := InitializeLocal(home, "teon-localnet"); err == nil {
		t.Fatal("expected existing local home to be rejected")
	}
}

func TestGenerateFullNodeUsesTrustedGenesisAndUniqueNonValidatorKeys(t *testing.T) {
	root := t.TempDir()
	networkDir := filepath.Join(root, "network")
	networkManifest, err := Generate(Options{
		OutputDir: networkDir,
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.20.0.1", "10.20.0.2", "10.20.0.3", "10.20.0.4"},
	})
	if err != nil {
		t.Fatalf("generate validator network: %v", err)
	}
	genesisPath := filepath.Join(networkDir, "validator-1", "data", "cometbft", "config", "genesis.json")
	peers := make([]string, 0, len(networkManifest.Validators))
	for _, validator := range networkManifest.Validators {
		peers = append(peers, fmt.Sprintf("%s@%s:%s", validator.P2PNodeID, validator.Host, DefaultP2PPort))
	}

	fullNodeDir := filepath.Join(root, "full-node")
	manifest, err := GenerateFullNode(FullNodeOptions{
		OutputDir:          fullNodeDir,
		GenesisPath:        genesisPath,
		ExpectedGenesisSHA: networkManifest.GenesisHash,
		Name:               "public-api-1",
		Host:               "10.20.0.10",
		Peers:              peers,
		Archive:            true,
	})
	if err != nil {
		t.Fatalf("generate full node: %v", err)
	}
	if manifest.Role != "full-node" || manifest.NetworkID != "teon-testnet" || !manifest.Archive {
		t.Fatalf("unexpected full-node manifest: %+v", manifest)
	}
	if manifest.GenesisHash != networkManifest.GenesisHash || !nodeIDPattern.MatchString(manifest.P2PNodeID) {
		t.Fatalf("unexpected full-node trust data: %+v", manifest)
	}
	for _, validator := range networkManifest.Validators {
		if manifest.P2PNodeID == validator.P2PNodeID {
			t.Fatal("full node reused a validator P2P key")
		}
	}

	originalGenesis, err := os.ReadFile(genesisPath)
	if err != nil {
		t.Fatal(err)
	}
	fullNodeGenesis, err := os.ReadFile(filepath.Join(fullNodeDir, "data", "cometbft", "config", "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(originalGenesis, fullNodeGenesis) {
		t.Fatal("full node did not preserve the trusted genesis bytes")
	}
	configBytes, err := os.ReadFile(filepath.Join(fullNodeDir, "data", "cometbft", "config", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	configText := string(configBytes)
	if strings.Count(configText, "@10.20.0.") != 4 || !strings.Contains(configText, `external_address = "10.20.0.10:26656"`) {
		t.Fatalf("full-node P2P config is incomplete:\n%s", configText)
	}
	envBytes, err := os.ReadFile(filepath.Join(fullNodeDir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(envBytes), "TEON_COMETBFT_RETAIN_BLOCKS=0") ||
		!strings.Contains(string(envBytes), "TEON_SERVE_WEB=false") {
		t.Fatalf("full-node environment is incomplete:\n%s", envBytes)
	}
	genesis, err := cmttypes.GenesisDocFromFile(filepath.Join(fullNodeDir, "data", "cometbft", "config", "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(genesis.Validators) != 4 {
		t.Fatalf("full node modified validator set: %d", len(genesis.Validators))
	}
}

func TestGenerateFullNodeRejectsUntrustedOrUnderconnectedInputs(t *testing.T) {
	root := t.TempDir()
	networkDir := filepath.Join(root, "network")
	manifest, err := Generate(Options{
		OutputDir: networkDir,
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.30.0.1", "10.30.0.2", "10.30.0.3", "10.30.0.4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	genesisPath := filepath.Join(networkDir, "validator-1", "data", "cometbft", "config", "genesis.json")
	peer := fmt.Sprintf("%s@%s:%s", manifest.Validators[0].P2PNodeID, manifest.Validators[0].Host, DefaultP2PPort)
	if _, err := GenerateFullNode(FullNodeOptions{
		OutputDir:          filepath.Join(root, "bad-hash"),
		GenesisPath:        genesisPath,
		ExpectedGenesisSHA: strings.Repeat("0", 64),
		Name:               "full-node-1",
		Peers:              []string{peer, fmt.Sprintf("%s@%s:%s", manifest.Validators[1].P2PNodeID, manifest.Validators[1].Host, DefaultP2PPort)},
	}); err == nil {
		t.Fatal("expected an untrusted genesis hash to be rejected")
	}
	if _, err := GenerateFullNode(FullNodeOptions{
		OutputDir:          filepath.Join(root, "one-peer"),
		GenesisPath:        genesisPath,
		ExpectedGenesisSHA: manifest.GenesisHash,
		Name:               "full-node-1",
		Peers:              []string{peer},
	}); err == nil {
		t.Fatal("expected a single persistent peer to be rejected")
	}
}

func TestGenerateFullNodeCanInitializeCleanExtractedReleaseInPlace(t *testing.T) {
	root := t.TempDir()
	networkDir := filepath.Join(root, "network")
	manifest, err := Generate(Options{
		OutputDir: networkDir,
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.40.0.1", "10.40.0.2", "10.40.0.3", "10.40.0.4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	genesisPath := filepath.Join(networkDir, "validator-1", "data", "cometbft", "config", "genesis.json")
	peers := []string{
		fmt.Sprintf("%s@%s:%s", manifest.Validators[0].P2PNodeID, manifest.Validators[0].Host, DefaultP2PPort),
		fmt.Sprintf("%s@%s:%s", manifest.Validators[1].P2PNodeID, manifest.Validators[1].Host, DefaultP2PPort),
	}
	releaseDir := filepath.Join(root, "teon-release")
	if err := os.MkdirAll(filepath.Join(releaseDir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "VERSION"), []byte("0.6.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "bin", "teonctl"), []byte("release marker"), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := GenerateFullNode(FullNodeOptions{
		OutputDir:          releaseDir,
		GenesisPath:        genesisPath,
		ExpectedGenesisSHA: manifest.GenesisHash,
		Name:               "community-node-1",
		Peers:              peers,
	}); err != nil {
		t.Fatalf("initialize extracted release: %v", err)
	}
	if !regularFileExists(filepath.Join(releaseDir, ".env")) ||
		!regularFileExists(filepath.Join(releaseDir, "data", "cometbft", "config", "genesis.json")) {
		t.Fatal("in-place full-node initialization did not create runtime configuration")
	}
	if _, err := GenerateFullNode(FullNodeOptions{
		OutputDir:          releaseDir,
		GenesisPath:        genesisPath,
		ExpectedGenesisSHA: manifest.GenesisHash,
		Name:               "community-node-1",
		Peers:              peers,
	}); err == nil {
		t.Fatal("expected repeat in-place initialization to be refused")
	}
}

func TestGenerateRefusesUnsafeValidatorCountAndOverwrite(t *testing.T) {
	root := t.TempDir()
	if _, err := Generate(Options{
		OutputDir: filepath.Join(root, "too-small"),
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.0.0.1"},
	}); err == nil {
		t.Fatal("expected single-validator production network to be rejected")
	}

	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(Options{
		OutputDir: existing,
		NetworkID: "teon-testnet",
		Hosts:     []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"},
	}); err == nil {
		t.Fatal("expected existing output directory to be rejected")
	}
}
