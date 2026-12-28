package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	abciserver "github.com/cometbft/cometbft/abci/server"

	"teon.network/blockchain"
	"teon.network/buildinfo"
	"teon.network/config"
	teoncomet "teon.network/consensus/cometbft"
	"teon.network/network"
	"teon.network/server"
	"teon.network/storage"
	"teon.network/transaction"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(buildinfo.Version)
		return
	}
	if err := config.LoadProjectDotEnv(); err != nil {
		fmt.Printf("Warning: could not load .env: %v\n", err)
	}

	port := os.Getenv("TEON_PORT")
	if port == "" {
		port = os.Getenv("SERVER_PORT")
	}
	if port == "" {
		port = "8080"
	}

	fmt.Println("=========================================")
	fmt.Println("    TEON Network Node - Server")
	fmt.Printf("    Version %s\n", buildinfo.Version)
	fmt.Println("=========================================")

	if err := config.EnsureRuntimeDirs(); err != nil {
		fmt.Printf("Could not initialize runtime directories: %v\n", err)
		os.Exit(1)
	}
	if config.ProductionMode() {
		if config.IsUnsafeSecret(config.AdminToken()) {
			fmt.Println("TEON_PRODUCTION=true requires a strong TEON_ADMIN_TOKEN")
			os.Exit(1)
		}
		if !config.UsesCometBFT() {
			fmt.Println("TEON_PRODUCTION=true requires TEON_CONSENSUS_MODE=cometbft")
			os.Exit(1)
		}
		for _, origin := range config.CORSOrigins() {
			if origin == "*" || origin == "null" || !isHTTPSRoot(origin) {
				fmt.Println("TEON_PRODUCTION=true allows only explicit HTTPS TEON_CORS_ORIGINS")
				os.Exit(1)
			}
		}
		if config.ServeWeb() && !isSafeWalletEndpoint(config.BindAddress(), config.PublicURL(port)) {
			fmt.Println("The production Web Wallet requires HTTPS or an HTTP endpoint bound exclusively to loopback")
			os.Exit(1)
		}
	}
	if config.UsesCometBFT() {
		if !isPrivateServiceAddress(config.CometABCIAddress(), "tcp", "unix") {
			fmt.Println("TEON_COMETBFT_ABCI_ADDRESS must use a loopback TCP or local Unix socket")
			os.Exit(1)
		}
		if !isPrivateServiceAddress(config.CometRPCURL(), "http", "https") {
			fmt.Println("TEON_COMETBFT_RPC_URL must use a loopback HTTP(S) endpoint")
			os.Exit(1)
		}
	} else if config.ProductionMode() {
		if config.IsUnsafeSecret(config.NodeSecret()) {
			fmt.Println("legacy production mode requires a strong TEON_NODE_SECRET")
			os.Exit(1)
		}
		for _, peer := range config.BootstrapPeers() {
			if !isHTTPSRoot(peer) {
				fmt.Printf("TEON_PRODUCTION=true requires HTTPS bootstrap peers: %s\n", peer)
				os.Exit(1)
			}
		}
	}

	// Инициализируем хранилище и загружаем блокчейн
	store := storage.NewBlockchainStorage(config.BlockchainPath())
	bc, err := store.LoadBlockchain()
	if err != nil {
		fmt.Printf("Could not load blockchain: %v\n", err)
		os.Exit(1)
	}
	storageExists := true
	if _, statErr := os.Stat(config.BlockchainPath()); os.IsNotExist(statErr) {
		storageExists = false
	}
	if bc.NetworkID != config.NetworkID() {
		fmt.Printf("Blockchain network id mismatch: storage=%s env=%s\n", bc.NetworkID, config.NetworkID())
		os.Exit(1)
	}
	if bc.MiningReward != 0 {
		fmt.Printf("Unsupported mining reward %f: TEON fixed-supply mode requires 0\n", bc.MiningReward)
		os.Exit(1)
	}
	if bc.Difficulty != blockchain.ProtocolDifficulty {
		fmt.Printf("Unsupported block difficulty %d: protocol requires %d\n", bc.Difficulty, blockchain.ProtocolDifficulty)
		os.Exit(1)
	}
	if storageExists {
		if bc.MaxBlocksInMemory != config.MaxBlocksInMemory() ||
			bc.MaxChainBytes != config.MaxChainBytes() ||
			bc.CheckpointKeepBlocks != config.CheckpointKeepBlocks() ||
			bc.MaxPendingTx != config.MaxPendingTransactions() ||
			bc.MaxTransactionsPerBlock != config.MaxTransactionsPerBlock() {
			fmt.Printf("Consensus config mismatch: storage blocks=%d bytes=%d keep=%d pending=%d tx_per_block=%d, env blocks=%d bytes=%d keep=%d pending=%d tx_per_block=%d\n",
				bc.MaxBlocksInMemory, bc.MaxChainBytes, bc.CheckpointKeepBlocks, bc.MaxPendingTx, bc.MaxTransactionsPerBlock,
				config.MaxBlocksInMemory(), config.MaxChainBytes(), config.CheckpointKeepBlocks(), config.MaxPendingTransactions(), config.MaxTransactionsPerBlock())
			os.Exit(1)
		}
	} else {
		bc.MaxBlocksInMemory = config.MaxBlocksInMemory()
		bc.MaxChainBytes = config.MaxChainBytes()
		bc.CheckpointKeepBlocks = config.CheckpointKeepBlocks()
		bc.MaxPendingTx = config.MaxPendingTransactions()
		bc.MaxTransactionsPerBlock = config.MaxTransactionsPerBlock()
	}
	if !bc.IsChainValid() {
		fmt.Println("Stored blockchain failed integrity validation")
		os.Exit(1)
	}
	bc.RebuildState()
	fmt.Println("✓ Blockchain initialized")

	teonNetwork := network.NewNetwork()
	var node *network.Node
	var peerStore *storage.PeerStore
	if config.UsesCometBFT() {
		fmt.Println("✓ Legacy peer network disabled; CometBFT owns P2P and consensus")
	} else {
		node = network.NewNode(config.NodeID(), config.PublicURL(port), bc)
		node.NodeSecret = config.NodeSecret()
		teonNetwork.RegisterNode(node)
		peerStore = storage.NewPeerStore(config.PeerStorePath())
		savedPeers, loadErr := peerStore.LoadPeers()
		if loadErr != nil {
			fmt.Printf("Could not load peers: %v\n", loadErr)
			os.Exit(1)
		}
		for _, peer := range savedPeers {
			node.AddPeer(peer)
		}
		for _, peer := range config.BootstrapPeers() {
			node.AddPeer(peer)
		}
		if err := peerStore.SavePeers(node.GetPeers()); err != nil {
			fmt.Printf("Warning: Could not save peers: %v\n", err)
		}
		fmt.Println("✓ Legacy node created and registered")
	}

	if err := store.SaveBlockchain(bc); err != nil {
		fmt.Printf("Warning: Could not save blockchain: %v\n", err)
	}
	fmt.Println("✓ Storage initialized")

	txArchive := storage.NewTransactionArchive(config.TransactionArchiveDir())
	if err := txArchive.Ensure(); err != nil {
		fmt.Printf("Could not initialize transaction archive: %v\n", err)
		os.Exit(1)
	}
	if err := txArchive.BackfillChain(bc.GetChain()); err != nil {
		fmt.Printf("Could not backfill transaction archive: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("✓ Transaction archive initialized")

	// Создаем и запускаем сервер
	srv := server.NewServer(port, bc, teonNetwork)
	srv.Node = node
	srv.Storage = store
	srv.TxArchive = txArchive
	srv.PeerStore = peerStore
	srv.NodeSecret = config.NodeSecret()
	srv.AdminToken = config.AdminToken()
	srv.RequiredConfirmations = config.RequiredConfirmations()
	srv.MaxRequestBytes = config.MaxRequestBytes()
	srv.RateLimitPerMinute = config.RateLimitPerMinute()

	if config.UsesCometBFT() {
		app, appErr := teoncomet.NewApplication(bc, store, txArchive, config.CometRetainBlocks())
		if appErr != nil {
			fmt.Printf("Could not initialize TEON ABCI application: %v\n", appErr)
			os.Exit(1)
		}
		abciService := abciserver.NewSocketServer(config.CometABCIAddress(), app)
		if err := abciService.Start(); err != nil {
			fmt.Printf("Could not start TEON ABCI service: %v\n", err)
			os.Exit(1)
		}
		defer func() {
			if err := abciService.Stop(); err != nil {
				fmt.Printf("Warning: could not stop TEON ABCI service: %v\n", err)
			}
		}()

		consensusClient, clientErr := teoncomet.NewClient(config.CometRPCURL())
		if clientErr != nil {
			fmt.Printf("Could not initialize CometBFT RPC client: %v\n", clientErr)
			os.Exit(1)
		}
		srv.ConsensusClient = consensusClient
		srv.BlockProducer = false
		fmt.Printf("✓ TEON ABCI listening at %s\n", config.CometABCIAddress())
		fmt.Printf("✓ CometBFT RPC configured at %s\n", config.CometRPCURL())
		if config.CometRetainBlocks() == 0 {
			fmt.Println("✓ CometBFT retention: archive mode (full history)")
		} else {
			fmt.Printf("✓ CometBFT retention: last %d blocks\n", config.CometRetainBlocks())
		}
	} else if node != nil {
		for _, peer := range node.GetPeers() {
			srv.RegisterWithPeer(peer)
			srv.SyncFromPeer(peer)
		}
	}

	fmt.Println("\n=== Server Configuration ===")
	fmt.Printf("Port: %s\n", port)
	fmt.Printf("Bind address: %s\n", srv.BindAddress)
	fmt.Println("Network: TEON (The Extensible Open Network)")
	fmt.Printf("Network ID: %s\n", bc.NetworkID)
	fmt.Printf("Consensus mode: %s\n", config.ConsensusMode())
	if node != nil {
		fmt.Printf("Legacy node ID: %s\n", node.ID)
		fmt.Printf("Legacy public URL: %s\n", node.Address)
	}
	if config.ProductionMode() {
		fmt.Println("Production mode: enabled")
	} else {
		fmt.Println("Production mode: disabled")
	}
	if !config.UsesCometBFT() {
		if srv.NodeSecret == "" {
			fmt.Println("Node secret: not configured (legacy peer endpoints are disabled)")
		} else {
			fmt.Println("Node secret: configured for legacy peer endpoints")
		}
	}
	if srv.AdminToken == "" {
		fmt.Println("Admin token: not configured (admin endpoints are disabled)")
	} else {
		fmt.Println("Admin token: configured")
	}
	fmt.Println("Transaction fee: 0 TEON")
	fmt.Printf("Token creation fee: %.0f TEON now, +%d TEON per token, max %d TEON\n",
		bc.GetNextTokenCreationFee(), blockchain.TokenCreationFeeStepTEON, blockchain.TokenCreationFeeMaxTEON)
	fmt.Printf("Token creation fee vault: %s\n", blockchain.TokenCreationFeeVaultAddress)
	fmt.Println("Mining reward: 0 TEON")
	fmt.Printf("Initial supply: %s TEON (%s units)\n", transaction.InitialSupplyTEON, transaction.InitialSupplyUnitsString)
	fmt.Printf("Required confirmations: %d\n", srv.RequiredConfirmations)
	if srv.BlockProducer {
		fmt.Printf("Automatic blocks: enabled every %s\n", srv.BlockInterval)
	} else {
		fmt.Println("Automatic blocks: disabled")
	}
	fmt.Printf("Max request bytes: %d\n", srv.MaxRequestBytes)
	if srv.RateLimitPerMinute > 0 {
		fmt.Printf("Rate limit: %d requests/minute per client\n", srv.RateLimitPerMinute)
	} else {
		fmt.Println("Rate limit: disabled")
	}
	if bc.MaxBlocksInMemory > 0 {
		fmt.Printf("Max blocks in memory: %d\n", bc.MaxBlocksInMemory)
	} else {
		fmt.Println("Max blocks in memory: unlimited")
	}
	if bc.MaxChainBytes > 0 {
		fmt.Printf("Max chain bytes: %d\n", bc.MaxChainBytes)
	} else {
		fmt.Println("Max chain bytes: unlimited")
	}
	fmt.Printf("Checkpoint keep blocks: %d\n", bc.CheckpointKeepBlocks)
	if bc.MaxPendingTx > 0 {
		fmt.Printf("Max pending transactions: %d\n", bc.MaxPendingTx)
	} else {
		fmt.Println("Max pending transactions: unlimited")
	}
	if bc.MaxTransactionsPerBlock > 0 {
		fmt.Printf("Max transactions per block: %d\n", bc.MaxTransactionsPerBlock)
	} else {
		fmt.Println("Max transactions per block: unlimited")
	}
	fmt.Printf("Data dir: %s\n", config.DataDir())
	fmt.Printf("Wallet dir: %s\n", config.WalletDir())
	fmt.Printf("Transaction archive dir: %s\n", config.TransactionArchiveDir())
	if peerStore != nil {
		fmt.Printf("Legacy peer store path: %s\n", config.PeerStorePath())
	}
	if srv.ServeWeb {
		fmt.Printf("Web Wallet: http://%s\n", netAddress(srv.BindAddress, port))
	} else {
		fmt.Println("Web Wallet: disabled (headless node)")
	}
	fmt.Println("\n=== Available Endpoints ===")
	fmt.Println("GET  /api/status                - Server status")
	fmt.Println("GET  /health/live               - Liveness")
	fmt.Println("GET  /health/ready              - Readiness")
	fmt.Println("POST /api/wallet/create         - Create new wallet")
	fmt.Println("POST /api/genesis/claim         - Claim the one-time initial supply")
	fmt.Println("GET  /api/wallet/balance        - Get balance")
	fmt.Println("GET  /api/wallet/nonce          - Get next nonce")
	fmt.Println("POST /api/transaction/send      - Send coins")
	fmt.Println("POST /api/token/create          - Create custom fixed-supply token")
	fmt.Println("POST /api/token/transfer        - Transfer custom token")
	fmt.Println("GET  /api/token/list            - List custom tokens")
	fmt.Println("GET  /api/token/info            - Get custom token metadata")
	fmt.Println("GET  /api/token/balance         - Get custom token balance")
	fmt.Println("GET  /api/transaction/status    - Transaction status")
	fmt.Println("GET  /api/transaction/history   - Transaction history")
	fmt.Println("GET  /api/transaction/receipts  - Transaction receipts")
	fmt.Println("GET  /api/blockchain/info       - Blockchain info")
	fmt.Println("GET  /api/blockchain/block      - Get block by index")
	fmt.Println("GET  /exchange/v1/network       - Exchange network metadata")
	fmt.Println("GET  /exchange/v1/assets        - Exchange asset registry")
	fmt.Println("GET  /exchange/v1/events        - Cursor-based committed events")
	fmt.Println("POST /exchange/v1/transactions/broadcast - Submit signed withdrawal")
	fmt.Println("GET  /exchange/v1/openapi.yaml  - Exchange OpenAPI contract")
	if !config.UsesCometBFT() {
		fmt.Println("POST /api/blockchain/mine       - Mine new legacy block")
		fmt.Println("GET  /api/network/peers         - List legacy peers")
		fmt.Println("POST /api/network/peers         - Add legacy peer")
		fmt.Println("POST /api/network/sync          - Sync from legacy peer")
	}
	fmt.Println("\n=========================================")

	// Запускаем сервер
	srv.Start()
}

func isHTTPSRoot(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil &&
		parsed.Scheme == "https" &&
		parsed.Host != "" &&
		(parsed.Path == "" || parsed.Path == "/") &&
		parsed.RawQuery == "" &&
		parsed.Fragment == "" &&
		parsed.User == nil
}

func isSafeWalletEndpoint(bindAddress, publicURL string) bool {
	if isHTTPSRoot(publicURL) {
		return true
	}
	address := net.ParseIP(strings.TrimSpace(bindAddress))
	return address != nil && address.IsLoopback() && isPrivateServiceAddress(publicURL, "http")
}

func isPrivateServiceAddress(value string, allowedSchemes ...string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	allowed := false
	for _, scheme := range allowedSchemes {
		if parsed.Scheme == scheme {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	if parsed.Scheme == "unix" {
		return parsed.Path != "" && parsed.Host == ""
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func netAddress(bindAddress string, port string) string {
	address := strings.TrimSpace(bindAddress)
	if address == "" || address == "0.0.0.0" || address == "::" {
		address = "127.0.0.1"
	}
	if strings.Contains(address, ":") {
		return "[" + strings.Trim(address, "[]") + "]:" + port
	}
	return address + ":" + port
}
