package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBundledJoinCreatesIndependentWalletReadyFullNodes(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join("..", "..", "networks", "teon-mainnet", "network.json")
	for _, name := range []string{"first", "second"} {
		output := filepath.Join(root, name)
		if err := joinNetwork([]string{"--network", config, "--output", output}); err != nil {
			t.Fatal(err)
		}
		env, err := os.ReadFile(filepath.Join(output, ".env"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(env, []byte("TEON_SERVE_WEB=true")) || !bytes.Contains(env, []byte("TEON_PRODUCTION=true")) {
			t.Fatal("joined node has no local wallet or production policy")
		}
	}
	first, err := os.ReadFile(filepath.Join(root, "first", "data", "cometbft", "config", "node_key.json"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(filepath.Join(root, "second", "data", "cometbft", "config", "node_key.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("new nodes reused a P2P key")
	}
}
