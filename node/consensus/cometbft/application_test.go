package cometbft

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	"teon.network/blockchain"
	"teon.network/storage"
	"teon.network/transaction"
	"teon.network/wallet"
)

func TestApplicationCommitsGenesisAndTransfer(t *testing.T) {
	app, chain := newTestApplication(t)
	treasury := newTestWallet(t, "treasury")
	recipient := newTestWallet(t, "recipient")

	genesisProof := transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	genesisProof.Nonce = 1
	if err := treasury.SignTransaction(genesisProof); err != nil {
		t.Fatalf("sign genesis proof: %v", err)
	}
	genesisRaw := encodeTestEnvelope(t, NewGenesisEnvelope(genesisProof))

	assertCheckTxOK(t, app, genesisRaw)
	finalizeAndCommit(t, app, 1, 100, genesisRaw)
	if got := chain.GetBalanceUnits(treasury.PublicKey); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("unexpected treasury balance: %s", got)
	}

	send := transaction.NewTransactionFromUnits(treasury.PublicKey, recipient.PublicKey, "2500000000")
	send.Nonce = 1
	if err := treasury.SignTransaction(send); err != nil {
		t.Fatalf("sign transfer: %v", err)
	}
	sendRaw := encodeTestEnvelope(t, NewTransactionEnvelope(send))

	assertCheckTxOK(t, app, sendRaw)
	finalizeAndCommit(t, app, 2, 105, sendRaw)
	if got := chain.GetBalanceUnits(recipient.PublicKey); got != "2500000000" {
		t.Fatalf("unexpected recipient balance: %s", got)
	}
	if chain.GetLatestIndex() != 2 {
		t.Fatalf("unexpected committed height: %d", chain.GetLatestIndex())
	}
	if !chain.IsChainValid() {
		t.Fatal("committed chain is invalid")
	}
}

func TestHybridRejectsIncompleteProofBeforeAndDuringConsensus(t *testing.T) {
	t.Setenv("TEON_NETWORK_ID", transaction.HybridTestNetwork)
	app, chain := newTestApplication(t)
	w, err := wallet.CreateHybridTestWallet("treasury")
	if err != nil {
		t.Fatal(err)
	}
	proof := transaction.NewTransactionFromUnits(w.PublicKey, w.PublicKey, "1")
	proof.Nonce = 1
	if err := w.SignTransaction(proof); err != nil {
		t.Fatal(err)
	}
	finalizeAndCommit(t, app, 1, 100, encodeTestEnvelope(t, NewGenesisEnvelope(proof)))
	tx := transaction.NewTransactionFromUnits(w.PublicKey, w.PublicKey, "10")
	tx.Nonce = 1
	if err := w.SignTransaction(tx); err != nil {
		t.Fatal(err)
	}
	valid := encodeTestEnvelope(t, NewTransactionEnvelope(tx))
	tx.Signature = tx.Signature[:128]
	bad := encodeTestEnvelope(t, NewTransactionEnvelope(tx))
	check, err := app.CheckTx(t.Context(), &abcitypes.RequestCheckTx{Tx: bad})
	if err != nil || check.Code == abcitypes.CodeTypeOK {
		t.Fatal("mempool accepted truncated signature")
	}
	proposal, err := app.ProcessProposal(t.Context(), &abcitypes.RequestProcessProposal{Txs: [][]byte{bad}})
	if err != nil || proposal.Status != abcitypes.ResponseProcessProposal_REJECT {
		t.Fatal("consensus accepted truncated signature")
	}
	assertCheckTxOK(t, app, valid)
	finalizeAndCommit(t, app, 2, 101, valid)
	restored, err := app.store.LoadBlockchain()
	if err != nil || !bytes.Equal(chain.StateHash(), restored.StateHash()) || restored.CheckCommittedTransaction(tx) {
		t.Fatal("state did not survive reload")
	}
	replayed, err := DecodeEnvelope(valid)
	if err != nil || restored.CheckCommittedTransaction(replayed.Transaction) {
		t.Fatal("restored chain accepted replay")
	}
}

func TestGenesisClaimWorksAfterEmptyConsensusBlock(t *testing.T) {
	app, chain := newTestApplication(t)
	finalizeAndCommit(t, app, 1, 100)
	if !chain.InitialSupplyAvailable() {
		t.Fatal("empty consensus block must not consume initial supply")
	}

	treasury := newTestWallet(t, "treasury")
	proof := transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	proof.Nonce = 1
	if err := treasury.SignTransaction(proof); err != nil {
		t.Fatalf("sign proof: %v", err)
	}
	finalizeAndCommit(t, app, 2, 105, encodeTestEnvelope(t, NewGenesisEnvelope(proof)))

	if got := chain.GetBalanceUnits(treasury.PublicKey); got != transaction.InitialSupplyUnitsString {
		t.Fatalf("unexpected treasury balance: %s", got)
	}
	if chain.InitialSupplyAvailable() {
		t.Fatal("initial supply must be unavailable after allocation")
	}
}

func TestProcessProposalRejectsDuplicateNonce(t *testing.T) {
	app, _ := newTestApplication(t)
	treasury := newTestWallet(t, "treasury")
	recipientA := newTestWallet(t, "recipient-a")
	recipientB := newTestWallet(t, "recipient-b")

	proof := transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	proof.Nonce = 1
	if err := treasury.SignTransaction(proof); err != nil {
		t.Fatalf("sign proof: %v", err)
	}
	finalizeAndCommit(t, app, 1, 100, encodeTestEnvelope(t, NewGenesisEnvelope(proof)))

	first := transaction.NewTransactionFromUnits(treasury.PublicKey, recipientA.PublicKey, "1")
	first.Nonce = 1
	if err := treasury.SignTransaction(first); err != nil {
		t.Fatalf("sign first transaction: %v", err)
	}
	second := transaction.NewTransactionFromUnits(treasury.PublicKey, recipientB.PublicKey, "1")
	second.Nonce = 1
	if err := treasury.SignTransaction(second); err != nil {
		t.Fatalf("sign second transaction: %v", err)
	}

	response, err := app.ProcessProposal(context.Background(), &abcitypes.RequestProcessProposal{
		Txs: [][]byte{
			encodeTestEnvelope(t, NewTransactionEnvelope(first)),
			encodeTestEnvelope(t, NewTransactionEnvelope(second)),
		},
	})
	if err != nil {
		t.Fatalf("process proposal: %v", err)
	}
	if response.Status != abcitypes.ResponseProcessProposal_REJECT {
		t.Fatalf("expected duplicate nonce proposal to be rejected, got %s", response.Status)
	}
}

func TestIndependentApplicationsProduceSameHash(t *testing.T) {
	appA, _ := newTestApplication(t)
	appB, _ := newTestApplication(t)
	treasury := newTestWallet(t, "treasury")

	proof := transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	proof.Nonce = 1
	if err := treasury.SignTransaction(proof); err != nil {
		t.Fatalf("sign proof: %v", err)
	}
	raw := encodeTestEnvelope(t, NewGenesisEnvelope(proof))

	responseA := finalizeOnly(t, appA, 1, 100, raw)
	responseB := finalizeOnly(t, appB, 1, 100, raw)
	if !bytes.Equal(responseA.AppHash, responseB.AppHash) {
		t.Fatalf("application hash mismatch:\nA=%x\nB=%x", responseA.AppHash, responseB.AppHash)
	}
	if _, err := appA.Commit(context.Background(), &abcitypes.RequestCommit{}); err != nil {
		t.Fatalf("commit application A: %v", err)
	}
	if _, err := appB.Commit(context.Background(), &abcitypes.RequestCommit{}); err != nil {
		t.Fatalf("commit application B: %v", err)
	}
}

func TestCheckTxRejectsUnknownEnvelopeFields(t *testing.T) {
	app, _ := newTestApplication(t)
	response, err := app.CheckTx(context.Background(), &abcitypes.RequestCheckTx{
		Tx: []byte(`{"version":1,"kind":"transaction","transaction":{},"unexpected":true}`),
	})
	if err != nil {
		t.Fatalf("check transaction: %v", err)
	}
	if response.Code == abcitypes.CodeTypeOK {
		t.Fatal("expected unknown envelope field to be rejected")
	}
}

func TestCommitReportsLocalRetentionBoundary(t *testing.T) {
	app, _ := newTestApplicationWithRetention(t, 2)
	finalizeAndCommit(t, app, 1, 100)
	finalizeAndCommit(t, app, 2, 101)
	finalizeOnly(t, app, 3, 102)

	response, err := app.Commit(context.Background(), &abcitypes.RequestCommit{})
	if err != nil {
		t.Fatalf("commit retained application: %v", err)
	}
	if response.RetainHeight != 2 {
		t.Fatalf("retain height = %d, want 2", response.RetainHeight)
	}
}

func newTestApplication(t *testing.T) (*Application, *blockchain.Blockchain) {
	return newTestApplicationWithRetention(t, 0)
}

func newTestApplicationWithRetention(t *testing.T, retainBlocks int64) (*Application, *blockchain.Blockchain) {
	t.Helper()
	root := t.TempDir()
	chain := blockchain.NewBlockchain()
	store := storage.NewBlockchainStorage(filepath.Join(root, "blockchain.json"))
	archive := storage.NewTransactionArchive(filepath.Join(root, "tx_archive"))
	if err := archive.Ensure(); err != nil {
		t.Fatalf("initialize archive: %v", err)
	}
	app, err := NewApplication(chain, store, archive, retainBlocks)
	if err != nil {
		t.Fatalf("create application: %v", err)
	}
	return app, chain
}

func newTestWallet(t *testing.T, name string) *wallet.Wallet {
	t.Helper()
	result, err := wallet.CreateWallet(name)
	if err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	return result
}

func encodeTestEnvelope(t *testing.T, envelope Envelope) []byte {
	t.Helper()
	raw, err := envelope.Encode()
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
	return raw
}

func assertCheckTxOK(t *testing.T, app *Application, raw []byte) {
	t.Helper()
	response, err := app.CheckTx(context.Background(), &abcitypes.RequestCheckTx{Tx: raw})
	if err != nil {
		t.Fatalf("check transaction: %v", err)
	}
	if response.Code != abcitypes.CodeTypeOK {
		t.Fatalf("transaction rejected: %s", response.Log)
	}
}

func finalizeAndCommit(t *testing.T, app *Application, height int64, unixTime int64, txs ...[]byte) {
	t.Helper()
	finalizeOnly(t, app, height, unixTime, txs...)
	if _, err := app.Commit(context.Background(), &abcitypes.RequestCommit{}); err != nil {
		t.Fatalf("commit height %d: %v", height, err)
	}
}

func finalizeOnly(
	t *testing.T,
	app *Application,
	height int64,
	unixTime int64,
	txs ...[]byte,
) *abcitypes.ResponseFinalizeBlock {
	t.Helper()
	response, err := app.FinalizeBlock(context.Background(), &abcitypes.RequestFinalizeBlock{
		Height: height,
		Time:   time.Unix(unixTime, 0).UTC(),
		Txs:    txs,
	})
	if err != nil {
		t.Fatalf("finalize height %d: %v", height, err)
	}
	for i, result := range response.TxResults {
		if result.Code != abcitypes.CodeTypeOK {
			t.Fatalf("transaction %d failed at height %d: %s", i, height, result.Log)
		}
	}
	return response
}
