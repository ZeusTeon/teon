package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	rpchttp "github.com/cometbft/cometbft/rpc/client/http"

	"teon.network/exchangeapi"
	"teon.network/exchangeclient"
	"teon.network/transaction"
	"teon.network/wallet"
)

// Invoked after the last transfer, when the returning validator has a balance
// but may still be catching up with the last CometBFT block.
func TestFiveNodeConvergence(t *testing.T) {
	networkID := os.Getenv("TEON_BFT_CONVERGENCE")
	if networkID != "teon-bft-four-node" && networkID != transaction.HybridTestNetwork {
		t.Skip("only for the disposable BFT test harness")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	var nodes []*rpchttp.HTTP
	for i := 1; i <= 5; i++ {
		client, err := rpchttp.NewWithTimeout(fmt.Sprintf("http://127.0.0.1:%d", 26750+i), "/websocket", 2)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, client)
	}
	for {
		var height int64
		var hash []byte
		matched := 0
		for i, node := range nodes {
			status, err := node.Status(ctx)
			if err != nil || status.NodeInfo.Network != networkID || status.SyncInfo.CatchingUp ||
				status.ValidatorInfo.VotingPower <= 0 {
				break
			}
			info, err := node.ABCIInfo(ctx)
			if err != nil || info.Response.LastBlockHeight <= 0 ||
				info.Response.LastBlockHeight != status.SyncInfo.LatestBlockHeight ||
				len(info.Response.LastBlockAppHash) != sha256.Size {
				break
			}
			if i == 0 {
				height, hash = info.Response.LastBlockHeight, info.Response.LastBlockAppHash
			}
			if info.Response.LastBlockHeight != height || !bytes.Equal(info.Response.LastBlockAppHash, hash) {
				break
			}
			matched++
		}
		if matched == len(nodes) {
			t.Logf("%s: five voting nodes agree at height %d, app hash %x", networkID, height, hash)
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s: only %d validators matched at height %d", networkID, matched, height)
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Only the isolated four-node harness opts into this integration test.
func TestFourNodeThroughput(t *testing.T) {
	path := os.Getenv("TEON_BFT_BENCH_TREASURY")
	if path == "" {
		t.Skip("run scripts/test-bft-four-node.sh with TEON_BFT_BENCH=1")
	}
	client, err := exchangeclient.New("http://127.0.0.1:28081", &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	network, err := client.Network(ctx)
	if err != nil || (network.NetworkID != "teon-bft-four-node" && network.NetworkID != transaction.HybridTestNetwork) || network.TransferFeeUnits != "0" {
		t.Fatalf("expected isolated zero-fee test network: %s (%v)", network.NetworkID, err)
	}
	treasury, err := wallet.ImportWallet(path)
	if err != nil {
		t.Fatal(err)
	}
	balance := func() string {
		account, err := client.Account(ctx, treasury.PublicKey, exchangeapi.NativeAssetID)
		if err != nil {
			t.Fatal(err)
		}
		return account.BalanceUnits
	}
	before := balance()
	create := wallet.CreateWallet
	if network.NetworkID == transaction.HybridTestNetwork {
		create = wallet.CreateHybridTestWallet
	}
	var senders []*wallet.Wallet
	for i := 0; i < 16; i++ {
		w, err := create(fmt.Sprintf("test-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sendNativeTransfer(ctx, client, treasury, w.PublicKey, "1", "test:fund"); err != nil {
			t.Fatal(err)
		}
		senders = append(senders, w)
	}
	sizes := []int{1, 4, 16}
	window := time.Duration(0)
	if os.Getenv("TEON_BFT_MINUTE") == "1" {
		sizes = []int{16}
		window = time.Minute
	}
	for _, concurrency := range sizes {
		batch := senders[:concurrency]
		measureTransfers(t, ctx, client, batch, window)
		for _, w := range batch {
			account, err := client.Account(ctx, w.PublicKey, exchangeapi.NativeAssetID)
			if err != nil || account.BalanceUnits != "1" {
				t.Fatalf("balance changed after self-transfers: %v", err)
			}
		}
	}
	for _, w := range senders {
		if _, err := sendNativeTransfer(ctx, client, w, treasury.PublicKey, "1", "test:return"); err != nil {
			t.Fatal(err)
		}
	}
	if after := balance(); before != after {
		t.Fatalf("treasury changed: %s -> %s", before, after)
	}
}

func measureTransfers(t *testing.T, ctx context.Context, client *exchangeclient.Client, senders []*wallet.Wallet, window time.Duration) {
	t.Helper()
	const rounds = 6
	type result struct {
		duration time.Duration
		end      time.Time
		err      error
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	results := make(chan result, len(senders))
	var workers sync.WaitGroup
	start := time.Now()
	deadline := start.Add(window)
	// Each wallet waits for finality before signing its next nonce.
	for _, sender := range senders {
		workers.Go(func() {
			for i := 0; ctx.Err() == nil; i++ {
				begin := time.Now()
				if (window == 0 && i == rounds) || (window > 0 && !begin.Before(deadline)) {
					return
				}
				timeout, cancel := context.WithTimeout(ctx, 30*time.Second)
				_, err := sendNativeTransfer(timeout, client, sender, sender.PublicKey, "1", "test:self")
				end := time.Now()
				cancel()
				results <- result{end.Sub(begin), end, err}
				if err != nil {
					return
				}
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()
	var samples []time.Duration
	var failure error
	late := 0
	for r := range results {
		if r.err != nil {
			if failure == nil {
				failure = r.err
				stop()
			}
			continue
		}
		if window > 0 && !r.end.Before(deadline) {
			late++
			continue
		}
		samples = append(samples, r.duration)
	}
	elapsed := time.Since(start)
	n := len(samples)
	if failure != nil || n == 0 || ctx.Err() != nil || (window == 0 && n != len(senders)*rounds) {
		t.Fatalf("incomplete benchmark: %d confirmed, err=%v context=%v", n, failure, ctx.Err())
	}
	if window > 0 {
		elapsed = window
	}
	slices.Sort(samples)
	t.Logf("senders=%d finalized=%d elapsed=%s TPS=%.2f rate_per_minute=%.2f p50=%s p95=%s outside_window=%d",
		len(senders), n, elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds(),
		float64(n)/elapsed.Minutes(),
		samples[(n-1)/2].Round(time.Millisecond), samples[(95*n-1)/100].Round(time.Millisecond), late)
}
