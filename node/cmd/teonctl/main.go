package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"teon.network/internal/networkgen"
	"teon.network/transaction"
)

type hostList []string

func (hosts *hostList) String() string {
	return fmt.Sprintf("%v", []string(*hosts))
}

func (hosts *hostList) Set(value string) error {
	*hosts = append(*hosts, value)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "init-network":
		initNetwork(os.Args[2:])
	case "init-full-node":
		initFullNode(os.Args[2:])
	case "join-network":
		if err := joinNetwork(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "init-local":
		initLocal(os.Args[2:])
	case "create-wallet":
		createWallet(os.Args[2:])
	case "claim-supply":
		claimSupply(os.Args[2:])
	case "send":
		sendCoins(os.Args[2:])
	case "validator-status", "validator-request", "validator-approve", "validator-submit":
		if err := validatorCommand(os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func initFullNode(args []string) {
	flags := flag.NewFlagSet("init-full-node", flag.ExitOnError)
	output := flags.String("output", "", "new directory for the non-validator node bundle")
	genesis := flags.String("genesis", "", "trusted genesis.json from the network operator")
	genesisSHA := flags.String("genesis-sha256", "", "trusted SHA-256 fingerprint of genesis.json")
	name := flags.String("name", "teon-full-node", "unique node name")
	host := flags.String("host", "", "public IP or DNS name advertised for inbound P2P; optional")
	archive := flags.Bool("archive", false, "retain all CometBFT blocks instead of the latest 60000")
	var peers hostList
	flags.Var(&peers, "peer", "trusted node-id@host:port; repeat at least twice")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage:")
		fmt.Fprintln(os.Stderr, "  teonctl init-full-node --output ./full-node-1 \\")
		fmt.Fprintln(os.Stderr, "    --genesis ./genesis.json --genesis-sha256 <trusted-sha256> \\")
		fmt.Fprintln(os.Stderr, "    --peer <node-id>@203.0.113.20:26656 \\")
		fmt.Fprintln(os.Stderr, "    --peer <node-id>@203.0.113.21:26656")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 {
		flags.Usage()
		os.Exit(2)
	}

	manifest, err := networkgen.GenerateFullNode(networkgen.FullNodeOptions{
		OutputDir:          *output,
		GenesisPath:        *genesis,
		ExpectedGenesisSHA: *genesisSHA,
		Name:               *name,
		Host:               *host,
		Peers:              peers,
		Archive:            *archive,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not initialize full node: %v\n", err)
		os.Exit(1)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not encode full-node manifest: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(data))
	fmt.Printf("\nNon-validator bundle created in %s.\n", *output)
	fmt.Println("It has unique P2P and inactive validator keys. Never copy this bundle to another server.")
}

func initNetwork(args []string) {
	flags := flag.NewFlagSet("init-network", flag.ExitOnError)
	output := flags.String("output", "", "new directory for private validator bundles")
	networkID := flags.String("network-id", "", "required: unique ID for a new network; use join-network for mainnet")
	treasury := flags.String("treasury-address", "", "public address of the offline treasury reserved in genesis")
	bootstrap := flags.Bool("bootstrap", false, "explicitly allow two initial validators; both are required for progress")
	development := flags.Bool("development", false, "allow unreserved supply in a disposable development network")
	var hosts hostList
	flags.Var(&hosts, "host", "validator IP or DNS name; repeat at least four times")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage:")
		fmt.Fprintln(os.Stderr, "  teonctl init-network --output ./private-network \\")
		fmt.Fprintln(os.Stderr, "    --network-id my-unique-network --treasury-address PUBLIC_ADDRESS \\")
		fmt.Fprintln(os.Stderr, "    --host 203.0.113.10 --host 203.0.113.11 \\")
		fmt.Fprintln(os.Stderr, "    --host 203.0.113.12 --host 203.0.113.13")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 {
		flags.Usage()
		os.Exit(2)
	}

	if !*development && !transaction.IsAddressForNetwork(*networkID, *treasury) {
		fmt.Fprintln(os.Stderr, "--treasury-address is required; use --development only for disposable networks")
		os.Exit(2)
	}
	manifest, err := networkgen.Generate(networkgen.Options{
		OutputDir:       *output,
		NetworkID:       *networkID,
		Hosts:           hosts,
		TreasuryAddress: *treasury,
		Bootstrap:       *bootstrap,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not initialize validator network: %v\n", err)
		os.Exit(1)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not encode network manifest: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(data))
	fmt.Printf("\nPrivate validator bundles created in %s.\n", *output)
	fmt.Println("Keep validator directories secret and deploy each directory to only its matching server.")
}

func initLocal(args []string) {
	flags := flag.NewFlagSet("init-local", flag.ExitOnError)
	home := flags.String("home", "", "new local CometBFT home")
	networkID := flags.String("network-id", "teon-localnet", "local TEON network ID")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if flags.NArg() != 0 {
		flags.PrintDefaults()
		os.Exit(2)
	}
	if err := networkgen.InitializeLocal(*home, *networkID); err != nil {
		fmt.Fprintf(os.Stderr, "Could not initialize local network: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Local single-validator CometBFT home created at %s.\n", *home)
	fmt.Println("This mode is for development only and is not Byzantine fault tolerant.")
}

func usage() {
	fmt.Fprintln(os.Stderr, "TEON operator control")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Commands:")
	fmt.Fprintln(os.Stderr, "  init-network   Generate a production validator set and shared genesis")
	fmt.Fprintln(os.Stderr, "  init-full-node Generate a non-validator API/archive node for an existing network")
	fmt.Fprintln(os.Stderr, "  join-network  Join the public network bundled with a release")
	fmt.Fprintln(os.Stderr, "  validator-status   Read the committed validator admission policy")
	fmt.Fprintln(os.Stderr, "  validator-request  Prove ownership of a candidate validator key")
	fmt.Fprintln(os.Stderr, "  validator-approve  Approve a candidate using a current validator key")
	fmt.Fprintln(os.Stderr, "  validator-submit   Submit an admission with quorum signatures")
	fmt.Fprintln(os.Stderr, "  init-local     Generate a single-validator loopback network for development")
	fmt.Fprintln(os.Stderr, "  create-wallet  Create an offline TEON wallet file")
	fmt.Fprintln(os.Stderr, "  claim-supply   Claim the one-time fixed supply with a wallet ownership proof")
	fmt.Fprintln(os.Stderr, "  send           Sign and submit an exact native TEON transfer")
}
