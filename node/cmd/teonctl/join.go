package main

import (
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"teon.network/internal/networkgen"
)

type publicNetwork struct {
	Version       int      `json:"version"`
	NetworkID     string   `json:"network_id"`
	GenesisFile   string   `json:"genesis_file"`
	GenesisSHA256 string   `json:"genesis_sha256"`
	Peers         []string `json:"peers"`
}

func joinNetwork(args []string) error {
	flags := flag.NewFlagSet("join-network", flag.ContinueOnError)
	network := flags.String("network", "./networks/teon-mainnet/network.json", "bundled public network description")
	output := flags.String("output", ".", "clean extracted release directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	data, err := os.ReadFile(*network)
	if err != nil {
		return err
	}
	if len(data) > 65536 {
		return fmt.Errorf("network description too large")
	}
	var config publicNetwork
	if err := json.Unmarshal(data, &config); err != nil {
		return err
	}
	if config.Version != 1 || config.GenesisFile != "genesis.json" {
		return fmt.Errorf("unsupported bundled network description")
	}
	genesisPath := filepath.Join(filepath.Dir(*network), config.GenesisFile)
	genesis, err := os.ReadFile(genesisPath)
	if err != nil {
		return err
	}
	var header struct {
		ChainID string `json:"chain_id"`
	}
	if err := json.Unmarshal(genesis, &header); err != nil || header.ChainID != config.NetworkID {
		return fmt.Errorf("bundled genesis network id mismatch")
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	manifest, err := networkgen.GenerateFullNode(networkgen.FullNodeOptions{
		OutputDir: *output, Name: fmt.Sprintf("node-%x", random[:]), GenesisPath: genesisPath,
		ExpectedGenesisSHA: config.GenesisSHA256, Peers: config.Peers,
		ServeWeb: true,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Joined %s as an independent full node %s. Validator voting requires quorum admission.\n", manifest.NetworkID, manifest.P2PNodeID)
	return nil
}
