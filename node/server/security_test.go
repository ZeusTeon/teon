package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teon.network/blockchain"
	"teon.network/config"
	"teon.network/network"
	"teon.network/transaction"
	"teon.network/wallet"
)

type readinessClient struct {
	ConsensusClient
	id     string
	height int64
	err    error
}

func (c readinessClient) CommittedHeight(_ context.Context, id string) (int64, error) {
	if id != c.id {
		return 0, fmt.Errorf("network mismatch")
	}
	return c.height, c.err
}

func TestReadinessRequiresMatchingConsensus(t *testing.T) {
	bc := blockchain.NewBlockchain()
	srv := NewServer("8080", bc, network.NewNetwork())
	srv.ConsensusMode = config.ConsensusModeCometBFT
	if _, err := bc.FinalizeConsensusBlock(1, 1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		client ConsensusClient
		ready  bool
	}{
		{"missing", nil, false},
		{"other network", readinessClient{id: "other", height: 1}, false},
		{"behind", readinessClient{id: bc.NetworkID, height: 0}, false},
		{"ahead", readinessClient{id: bc.NetworkID, height: 2}, false},
		{"rpc down", readinessClient{id: bc.NetworkID, err: fmt.Errorf("private endpoint")}, false},
		{"matching idle chain", readinessClient{id: bc.NetworkID, height: 1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv.ConsensusClient = tc.client
			r := httptest.NewRecorder()
			srv.HandleReady(r, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
			want := http.StatusServiceUnavailable
			if tc.ready {
				want = http.StatusOK
			}
			if r.Code != want || strings.Contains(r.Body.String(), "private endpoint") ||
				srv.exchangeNodeReady(t.Context()) != tc.ready || r.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("readiness mismatch: %d %s", r.Code, r.Body.String())
			}
		})
	}
}

func TestNodeAuthenticationRequiresSecretAndConsensusHeaders(t *testing.T) {
	bc := blockchain.NewBlockchain()
	srv := NewServer("8080", bc, network.NewNetwork())
	srv.NodeSecret = "0123456789abcdef0123456789abcdef"

	request := httptest.NewRequest("GET", "/api/network/state", nil)
	request.Header.Set("X-TEON-Node-Secret", srv.NodeSecret)
	request.Header.Set("X-TEON-Node-ID", "peer-a")
	request.Header.Set("X-TEON-Network-ID", bc.NetworkID)
	request.Header.Set("X-TEON-Max-Blocks", fmt.Sprintf("%d", bc.MaxBlocksInMemory))
	request.Header.Set("X-TEON-Max-Chain-Bytes", fmt.Sprintf("%d", bc.MaxChainBytes))
	request.Header.Set("X-TEON-Checkpoint-Keep-Blocks", fmt.Sprintf("%d", bc.CheckpointKeepBlocks))
	request.Header.Set("X-TEON-Max-Tx-Per-Block", fmt.Sprintf("%d", bc.MaxTransactionsPerBlock))
	if !srv.requireNodeAuth(httptest.NewRecorder(), request) {
		t.Fatal("expected complete authenticated peer request to pass")
	}

	request.Header.Del("X-TEON-Max-Blocks")
	if srv.requireNodeAuth(httptest.NewRecorder(), request) {
		t.Fatal("expected missing consensus header to be rejected")
	}
}

func TestEmptyAdminTokenDoesNotOpenAdminEndpoints(t *testing.T) {
	srv := NewServer("8080", blockchain.NewBlockchain(), network.NewNetwork())
	request := httptest.NewRequest("POST", "/api/blockchain/mine", nil)
	if srv.requireAdminAuth(httptest.NewRecorder(), request) {
		t.Fatal("expected empty admin configuration to deny access")
	}
}

func TestClientKeyIgnoresForwardedForByDefault(t *testing.T) {
	srv := NewServer("8080", blockchain.NewBlockchain(), network.NewNetwork())
	request := httptest.NewRequest("GET", "/api/status", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set("X-Forwarded-For", "203.0.113.8")
	if got := srv.clientKey(request); got != "192.0.2.10" {
		t.Fatalf("expected remote IP, got %s", got)
	}
}

func TestHandleWebServesLocalizationCatalog(t *testing.T) {
	webDir := t.TempDir()
	catalog := []byte(`window.TEON_I18N = {};`)
	if err := os.WriteFile(filepath.Join(webDir, "i18n.js"), catalog, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer("8080", blockchain.NewBlockchain(), network.NewNetwork())
	srv.WebDir = webDir
	request := httptest.NewRequest(http.MethodGet, "/i18n.js", nil)
	response := httptest.NewRecorder()

	srv.HandleWeb(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected localization catalog to be served, got %d", response.Code)
	}
	if got := response.Body.Bytes(); !bytes.Equal(got, catalog) {
		t.Fatalf("unexpected localization response: %q", got)
	}
}

func TestHandleWebRestrictsProductionConnectionsToSameOrigin(t *testing.T) {
	t.Setenv("TEON_PRODUCTION", "true")
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("TEON"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer("8080", blockchain.NewBlockchain(), network.NewNetwork())
	srv.WebDir = webDir
	response := httptest.NewRecorder()
	srv.HandleWeb(response, httptest.NewRequest(http.MethodGet, "/", nil))

	policy := response.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "connect-src 'self'") || strings.Contains(policy, "connect-src 'self' http: https:") {
		t.Fatalf("production CSP allows arbitrary API origins: %q", policy)
	}
}

func TestInitialSupplyClaimRequiresSignedKeyOwnership(t *testing.T) {
	bc := blockchain.NewBlockchain()
	srv := NewServer("8080", bc, network.NewNetwork())
	owner, err := wallet.CreateWallet("owner")
	if err != nil {
		t.Fatal(err)
	}
	proof := transaction.NewTransactionFromUnits(owner.PublicKey, owner.PublicKey, "1")
	proof.NetworkID = bc.NetworkID
	proof.Nonce = 1
	if err := owner.SignTransaction(proof); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/genesis/claim", bytes.NewReader(body))
	response := httptest.NewRecorder()
	srv.HandleClaimInitialSupply(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("expected successful claim, got %d: %s", response.Code, response.Body.String())
	}
	if got := bc.GetBalanceUnits(owner.PublicKey); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("expected initial supply, got %s", got)
	}

	secondRequest := httptest.NewRequest(http.MethodPost, "/api/genesis/claim", bytes.NewReader(body))
	secondResponse := httptest.NewRecorder()
	srv.HandleClaimInitialSupply(secondResponse, secondRequest)
	if secondResponse.Code != http.StatusConflict {
		t.Fatalf("expected second claim conflict, got %d", secondResponse.Code)
	}
}

func TestConsensusStatusKeepsInitialSupplyAvailableAfterEmptyBlock(t *testing.T) {
	bc := blockchain.NewBlockchain()
	if _, err := bc.FinalizeConsensusBlock(1, 1_700_000_000); err != nil {
		t.Fatal(err)
	}
	srv := NewServer("8080", bc, network.NewNetwork())
	srv.ConsensusMode = config.ConsensusModeCometBFT
	request := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	response := httptest.NewRecorder()

	srv.HandleGetStatus(response, request)

	var payload struct {
		Data struct {
			ConsensusMode          string `json:"consensus_mode"`
			InitialSupplyAvailable bool   `json:"initial_supply_available"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.ConsensusMode != "cometbft-abci" {
		t.Fatalf("consensus mode = %q", payload.Data.ConsensusMode)
	}
	if !payload.Data.InitialSupplyAvailable {
		t.Fatal("initial supply should remain available after an empty consensus block")
	}
}

func TestAutomaticBlockProducerConfirmsPendingTransactions(t *testing.T) {
	bc := blockchain.NewBlockchain()
	alice, err := wallet.CreateWallet("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := wallet.CreateWallet("bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, assigned := bc.AssignInitialSupply(alice.PublicKey); !assigned {
		t.Fatal("expected initial supply assignment")
	}
	tx := transaction.NewTransactionFromUnits(alice.PublicKey, bob.PublicKey, "100000000")
	tx.Nonce = bc.GetNextNonce(alice.PublicKey)
	if err := alice.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	if !bc.AddTransaction(tx) {
		t.Fatal("expected transaction to enter the mempool")
	}

	srv := NewServer("8080", bc, network.NewNetwork())
	srv.BlockProducer = true
	srv.BlockInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.startBlockProducer(ctx)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && bc.GetPendingTransactionCount() != 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := bc.GetBalanceUnits(bob.PublicKey); got != "100000000" {
		t.Fatalf("expected automatic block confirmation, got balance %s", got)
	}
}
