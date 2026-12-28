package network

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"teon.network/blockchain"
	"teon.network/transaction"
)

const MaxPeers = 128
const MaxOutboundRequests = 32

// Node represents a node in the network
type Node struct {
	ID              string
	Address         string
	Peers           []string
	Blockchain      *blockchain.Blockchain
	NodeSecret      string
	HTTPClient      *http.Client
	PeerMutex       sync.RWMutex
	TransactionPool map[string]*transaction.Transaction
	PoolMutex       sync.RWMutex
	outboundSlots   chan struct{}
}

// NewNode creates a new node
func NewNode(id string, address string, bc *blockchain.Blockchain) *Node {
	normalizedAddress, err := NormalizePeerURL(address)
	if err == nil {
		address = normalizedAddress
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &Node{
		ID:         id,
		Address:    address,
		Peers:      make([]string, 0),
		Blockchain: bc,
		HTTPClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		TransactionPool: make(map[string]*transaction.Transaction),
		outboundSlots:   make(chan struct{}, MaxOutboundRequests),
	}
}

// AddPeer adds another node to the peer list.
func (n *Node) AddPeer(peerAddress string) bool {
	normalized, err := NormalizePeerURL(peerAddress)
	if err != nil {
		return false
	}
	peerAddress = normalized
	if peerAddress == strings.TrimRight(n.Address, "/") {
		return false
	}

	n.PeerMutex.Lock()
	defer n.PeerMutex.Unlock()

	for _, p := range n.Peers {
		if p == peerAddress {
			return false
		}
	}
	if len(n.Peers) >= MaxPeers {
		return false
	}

	n.Peers = append(n.Peers, peerAddress)
	fmt.Printf("Peer added: %s\n", peerAddress)
	return true
}

// RemovePeer removes a peer from the list
func (n *Node) RemovePeer(peerAddress string) bool {
	normalized, err := NormalizePeerURL(peerAddress)
	if err != nil {
		return false
	}
	peerAddress = normalized
	n.PeerMutex.Lock()
	defer n.PeerMutex.Unlock()

	for i, p := range n.Peers {
		if p == peerAddress {
			n.Peers = append(n.Peers[:i], n.Peers[i+1:]...)
			return true
		}
	}
	return false
}

// GetPeers returns the list of peers
func (n *Node) GetPeers() []string {
	n.PeerMutex.RLock()
	defer n.PeerMutex.RUnlock()

	peers := make([]string, len(n.Peers))
	copy(peers, n.Peers)
	return peers
}

// BroadcastTransaction broadcasts a transaction to all peers
func (n *Node) BroadcastTransaction(tx *transaction.Transaction) {
	for _, peer := range n.GetPeers() {
		n.postToPeerAsync(peer, "/api/network/transaction", tx)
	}

	if tx != nil && len(tx.ID) >= 16 {
		fmt.Printf("Transaction broadcasted: %s\n", tx.ID[:16])
	}
}

// BroadcastBlock broadcasts a block to all peers
func (n *Node) BroadcastBlock(block *blockchain.Block) {
	for _, peer := range n.GetPeers() {
		n.postToPeerAsync(peer, "/api/network/block", block)
	}

	if block != nil && len(block.Hash) >= 16 {
		fmt.Printf("Block broadcasted: %s\n", block.Hash[:16])
	}
}

// ReceiveTransaction receives a transaction from another node
func (n *Node) ReceiveTransaction(tx *transaction.Transaction) bool {
	if !tx.IsValid() {
		return false
	}

	n.PoolMutex.Lock()
	defer n.PoolMutex.Unlock()

	if _, exists := n.TransactionPool[tx.ID]; exists {
		return false
	}
	if len(n.TransactionPool) >= 10000 {
		return false
	}

	n.TransactionPool[tx.ID] = tx
	return true
}

// GetPendingTransactions returns all pending transactions
func (n *Node) GetPendingTransactions() []*transaction.Transaction {
	n.PoolMutex.RLock()
	defer n.PoolMutex.RUnlock()

	txs := make([]*transaction.Transaction, 0, len(n.TransactionPool))
	for _, tx := range n.TransactionPool {
		txs = append(txs, tx)
	}

	return txs
}

// ClearTransactionPool clears the transaction pool
func (n *Node) ClearTransactionPool(broadcastedTxs map[string]bool) {
	n.PoolMutex.Lock()
	defer n.PoolMutex.Unlock()

	for txID := range broadcastedTxs {
		delete(n.TransactionPool, txID)
	}
}

// SyncWithPeer syncs chain with a peer
func (n *Node) SyncWithPeer(peerBlockchain *blockchain.Blockchain) {
	if peerBlockchain != nil && n.Blockchain.ReplaceStateIfNewer(peerBlockchain.ExportState()) {
		fmt.Println("Blockchain synced with peer")
	}
}

func (n *Node) postToPeer(peer string, path string, payload interface{}) {
	data, err := json.Marshal(payload)
	if err != nil {
		fmt.Printf("Could not marshal peer payload: %v\n", err)
		return
	}

	req, err := http.NewRequest(http.MethodPost, peer+path, bytes.NewBuffer(data))
	if err != nil {
		fmt.Printf("Could not create peer request to %s: %v\n", peer, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-TEON-Node-ID", n.ID)
	req.Header.Set("X-TEON-Node-Address", n.Address)
	if n.Blockchain != nil {
		req.Header.Set("X-TEON-Network-ID", n.Blockchain.NetworkID)
		req.Header.Set("X-TEON-Max-Blocks", fmt.Sprintf("%d", n.Blockchain.MaxBlocksInMemory))
		req.Header.Set("X-TEON-Max-Chain-Bytes", fmt.Sprintf("%d", n.Blockchain.MaxChainBytes))
		req.Header.Set("X-TEON-Checkpoint-Keep-Blocks", fmt.Sprintf("%d", n.Blockchain.CheckpointKeepBlocks))
		req.Header.Set("X-TEON-Max-Tx-Per-Block", fmt.Sprintf("%d", n.Blockchain.MaxTransactionsPerBlock))
	}
	if n.NodeSecret != "" {
		req.Header.Set("X-TEON-Node-Secret", n.NodeSecret)
	}

	resp, err := n.HTTPClient.Do(req)
	if err != nil {
		fmt.Printf("Peer request failed to %s: %v\n", peer, err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)

	if resp.StatusCode >= 300 {
		fmt.Printf("Peer %s returned %s for %s\n", peer, resp.Status, path)
	}
}

func (n *Node) postToPeerAsync(peer string, path string, payload interface{}) {
	select {
	case n.outboundSlots <- struct{}{}:
		go func() {
			defer func() { <-n.outboundSlots }()
			n.postToPeer(peer, path, payload)
		}()
	default:
		fmt.Printf("Peer broadcast queue is busy; skipped %s\n", peer)
	}
}

// NormalizePeerURL validates the root URL used for node-to-node requests.
func NormalizePeerURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 2048 {
		return "", fmt.Errorf("invalid peer URL")
	}
	parsed, err := url.Parse(value)
	if err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" ||
		parsed.Hostname() == "" ||
		parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" ||
		parsed.Fragment != "" {
		return "", fmt.Errorf("invalid peer URL")
	}
	parsed.Path = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

// Network manages nodes in the network
type Network struct {
	Nodes map[string]*Node
	Mutex sync.RWMutex
}

// NewNetwork creates a new network
func NewNetwork() *Network {
	return &Network{
		Nodes: make(map[string]*Node),
	}
}

// RegisterNode registers a node in the network
func (net *Network) RegisterNode(node *Node) {
	net.Mutex.Lock()
	defer net.Mutex.Unlock()

	net.Nodes[node.ID] = node
	fmt.Printf("Node registered: %s\n", node.ID)
}

// ConnectNodes connects two nodes
func (net *Network) ConnectNodes(nodeID1, nodeID2 string) {
	net.Mutex.RLock()
	node1, exists1 := net.Nodes[nodeID1]
	node2, exists2 := net.Nodes[nodeID2]
	net.Mutex.RUnlock()

	if !exists1 || !exists2 {
		fmt.Println("One or both nodes not found")
		return
	}

	node1.AddPeer(node2.Address)
	node2.AddPeer(node1.Address)
}

// BroadcastTransactionToNetwork broadcasts a transaction to the network
func (net *Network) BroadcastTransactionToNetwork(tx *transaction.Transaction) {
	net.Mutex.RLock()
	defer net.Mutex.RUnlock()

	for _, node := range net.Nodes {
		node.ReceiveTransaction(tx)
	}
}

// GetNodeByID returns a node by ID
func (net *Network) GetNodeByID(nodeID string) *Node {
	net.Mutex.RLock()
	defer net.Mutex.RUnlock()

	return net.Nodes[nodeID]
}
