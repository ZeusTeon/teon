package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	unsetEnv(t, "TEON_TEST_DOTENV_ONE")
	unsetEnv(t, "TEON_TEST_DOTENV_TWO")
	unsetEnv(t, "TEON_TEST_DOTENV_THREE")
	unsetEnv(t, "TEON_TEST_DOTENV_FOUR")
	unsetEnv(t, "TEON_TEST_DOTENV_EXISTING")
	t.Setenv("TEON_TEST_DOTENV_EXISTING", "from-process")

	envPath := filepath.Join(t.TempDir(), ".env")
	content := []byte(`
# comment
TEON_TEST_DOTENV_ONE=value
export TEON_TEST_DOTENV_TWO="two words"
TEON_TEST_DOTENV_THREE='three words'
TEON_TEST_DOTENV_FOUR=value # inline comment
TEON_TEST_DOTENV_EXISTING=from-file
`)
	if err := os.WriteFile(envPath, content, 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	if err := LoadDotEnv(envPath); err != nil {
		t.Fatalf("load env: %v", err)
	}

	if got := os.Getenv("TEON_TEST_DOTENV_ONE"); got != "value" {
		t.Fatalf("one = %q", got)
	}
	if got := os.Getenv("TEON_TEST_DOTENV_TWO"); got != "two words" {
		t.Fatalf("two = %q", got)
	}
	if got := os.Getenv("TEON_TEST_DOTENV_THREE"); got != "three words" {
		t.Fatalf("three = %q", got)
	}
	if got := os.Getenv("TEON_TEST_DOTENV_FOUR"); got != "value" {
		t.Fatalf("four = %q", got)
	}
	if got := os.Getenv("TEON_TEST_DOTENV_EXISTING"); got != "from-process" {
		t.Fatalf("existing was overridden: %q", got)
	}
}

func TestRelativeRuntimePathsUseProjectRoot(t *testing.T) {
	projectRoot := t.TempDir()
	t.Setenv("TEON_PROJECT_DIR", projectRoot)
	t.Setenv("TEON_DATA_DIR", "./runtime")
	t.Setenv("TEON_WALLET_DIR", "./runtime/wallets")
	t.Setenv("TEON_BLOCKCHAIN_PATH", "./runtime/blockchain.json")
	t.Setenv("TEON_TX_ARCHIVE_DIR", "./runtime/tx_archive")
	t.Setenv("TEON_PEERS_PATH", "./runtime/peers.json")

	assertPath(t, DataDir(), filepath.Join(projectRoot, "runtime"))
	assertPath(t, WalletDir(), filepath.Join(projectRoot, "runtime", "wallets"))
	assertPath(t, BlockchainPath(), filepath.Join(projectRoot, "runtime", "blockchain.json"))
	assertPath(t, TransactionArchiveDir(), filepath.Join(projectRoot, "runtime", "tx_archive"))
	assertPath(t, PeerStorePath(), filepath.Join(projectRoot, "runtime", "peers.json"))
}

func TestConsensusLimitsIgnoreEnvironment(t *testing.T) {
	t.Setenv("TEON_MAX_BLOCKS_IN_MEMORY", "10")
	t.Setenv("TEON_MAX_CHAIN_BYTES", "1")
	t.Setenv("TEON_CHECKPOINT_KEEP_BLOCKS", "0")
	t.Setenv("TEON_MAX_PENDING_TRANSACTIONS", "1")
	t.Setenv("TEON_MAX_TRANSACTIONS_PER_BLOCK", "1")

	if MaxBlocksInMemory() != DefaultMaxBlocks {
		t.Fatalf("MaxBlocksInMemory = %d", MaxBlocksInMemory())
	}
	if MaxChainBytes() != DefaultMaxChainBytes {
		t.Fatalf("MaxChainBytes = %d", MaxChainBytes())
	}
	if CheckpointKeepBlocks() != DefaultCheckpointKeep {
		t.Fatalf("CheckpointKeepBlocks = %d", CheckpointKeepBlocks())
	}
	if MaxPendingTransactions() != DefaultMaxPendingTx {
		t.Fatalf("MaxPendingTransactions = %d", MaxPendingTransactions())
	}
	if MaxTransactionsPerBlock() != DefaultMaxTxPerBlock {
		t.Fatalf("MaxTransactionsPerBlock = %d", MaxTransactionsPerBlock())
	}
}

func TestCometRetainBlocksIsLocalStoragePolicy(t *testing.T) {
	t.Setenv("TEON_COMETBFT_RETAIN_BLOCKS", "60000")
	if got := CometRetainBlocks(); got != 60000 {
		t.Fatalf("CometRetainBlocks = %d", got)
	}

	t.Setenv("TEON_COMETBFT_RETAIN_BLOCKS", "-1")
	if got := CometRetainBlocks(); got != DefaultCometRetain {
		t.Fatalf("negative retention = %d", got)
	}
}

func TestBindAddressDefaultsToLoopbackInProduction(t *testing.T) {
	t.Setenv("TEON_BIND_ADDRESS", "")
	t.Setenv("TEON_PRODUCTION", "true")
	if got := BindAddress(); got != "127.0.0.1" {
		t.Fatalf("production bind default = %q", got)
	}

	t.Setenv("TEON_BIND_ADDRESS", "10.0.0.10")
	if got := BindAddress(); got != "10.0.0.10" {
		t.Fatalf("explicit bind address = %q", got)
	}
}

func TestLoadDotEnvResolvesRelativeProjectRootFromEnvFile(t *testing.T) {
	unsetEnv(t, "TEON_PROJECT_DIR")

	projectRoot := t.TempDir()
	envPath := filepath.Join(projectRoot, ".env")
	if err := os.WriteFile(envPath, []byte("TEON_PROJECT_DIR=.\n"), 0600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	if err := LoadDotEnv(envPath); err != nil {
		t.Fatalf("load env: %v", err)
	}

	assertPath(t, os.Getenv("TEON_PROJECT_DIR"), projectRoot)
}

func assertPath(t *testing.T, got string, want string) {
	t.Helper()
	if filepath.Clean(got) != filepath.Clean(want) {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func unsetEnv(t *testing.T, name string) {
	t.Helper()
	oldValue, hadValue := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unset %s: %v", name, err)
	}
	t.Cleanup(func() {
		if hadValue {
			_ = os.Setenv(name, oldValue)
			return
		}
		_ = os.Unsetenv(name)
	})
}
