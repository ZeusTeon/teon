package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"teon.network/exchangeapi"
	"teon.network/exchangeclient"
	"teon.network/wallet"
)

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
	if err != nil || network.NetworkID != "teon-bft-four-node" || network.TransferFeeUnits != "0" {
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
	var senders []*wallet.Wallet
	for i := 0; i < 16; i++ {
		w, err := wallet.CreateWallet(fmt.Sprintf("test-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sendNativeTransfer(ctx, client, treasury, w.PublicKey, "1", "test:fund"); err != nil {
			t.Fatal(err)
		}
		senders = append(senders, w)
	}
	for _, concurrency := range []int{1, 4, 16} {
		measureTransfers(t, ctx, client, senders[:concurrency], 6)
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

func measureTransfers(t *testing.T, ctx context.Context, client *exchangeclient.Client, senders []*wallet.Wallet, rounds int) {
	t.Helper()
	type result struct {
		duration time.Duration
		err      error
	}
	results := make(chan result, len(senders)*rounds)
	start := time.Now()
	// Each wallet waits for finality before signing its next nonce.
	for _, sender := range senders {
		go func() {
			for range rounds {
				begin := time.Now()
				timeout, cancel := context.WithTimeout(ctx, 30*time.Second)
				_, err := sendNativeTransfer(timeout, client, sender, sender.PublicKey, "1", "test:self")
				cancel()
				results <- result{time.Since(begin), err}
				if err != nil {
					return
				}
			}
		}()
	}
	var samples []time.Duration
	want := len(senders) * rounds
	for len(samples) < want {
		r := <-results
		if r.err != nil {
			t.Fatalf("completed %d/%d before failure: %v", len(samples), want, r.err)
		}
		samples = append(samples, r.duration)
	}
	elapsed := time.Since(start)
	slices.Sort(samples)
	t.Logf("senders=%d finalized=%d elapsed=%s TPS=%.2f p50=%s p95=%s",
		len(senders), want, elapsed.Round(time.Millisecond), float64(want)/elapsed.Seconds(),
		samples[(want-1)/2].Round(time.Millisecond), samples[(95*want-1)/100].Round(time.Millisecond))
}
