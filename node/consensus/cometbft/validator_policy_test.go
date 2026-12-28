package cometbft

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	"teon.network/storage"
	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

func TestReservedTreasuryAndValidatorAdmissionSurviveRestart(t *testing.T) {
	app, chain := newTestApplication(t)
	treasury := newTestWallet(t, "reserved treasury")
	outsider := newTestWallet(t, "outsider")
	var privateKeys []ed25519.PrivateKey
	var validators []abcitypes.ValidatorUpdate
	for i := 0; i < 2; i++ {
		public, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		privateKeys = append(privateKeys, key)
		validators = append(validators, abcitypes.Ed25519ValidatorUpdate(public, validatorpolicy.AdmissionPower))
	}
	genesis, _ := json.Marshal(validatorpolicy.Genesis{Version: validatorpolicy.Version, TreasuryAddress: treasury.PublicKey, Bootstrap: true})
	init := &abcitypes.RequestInitChain{ChainId: chain.NetworkID, AppStateBytes: genesis, Validators: validators}
	if _, err := app.InitChain(context.Background(), init); err != nil {
		t.Fatal(err)
	}
	if _, err := app.InitChain(context.Background(), init); err != nil {
		t.Fatalf("InitChain replay: %v", err)
	}
	proof := transaction.NewTransactionFromUnits(outsider.PublicKey, outsider.PublicKey, "1")
	proof.Nonce = 1
	if err := outsider.SignTransaction(proof); err != nil {
		t.Fatal(err)
	}
	rejected, err := app.CheckTx(context.Background(), &abcitypes.RequestCheckTx{Tx: encodeTestEnvelope(t, NewGenesisEnvelope(proof))})
	if err != nil || rejected.Code == 0 {
		t.Fatal("unreserved wallet could claim supply")
	}
	proof = transaction.NewTransactionFromUnits(treasury.PublicKey, treasury.PublicKey, "1")
	proof.Nonce = 1
	if err := treasury.SignTransaction(proof); err != nil {
		t.Fatal(err)
	}
	finalizeAndCommit(t, app, 1, 100, encodeTestEnvelope(t, NewGenesisEnvelope(proof)))
	public, candidate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := validatorpolicy.Admission{NetworkID: chain.NetworkID, Sequence: 1, ExpiresHeight: 100, PublicKey: base64.StdEncoding.EncodeToString(public), Power: validatorpolicy.AdmissionPower}
	message, _ := a.SignBytes()
	a.Proof = base64.StdEncoding.EncodeToString(ed25519.Sign(candidate, append([]byte("candidate/"), message...)))
	for _, key := range privateKeys {
		a.Approvals = append(a.Approvals, validatorpolicy.Approval{PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, message))})
	}
	raw := encodeTestEnvelope(t, Envelope{Version: EnvelopeVersion, Kind: EnvelopeKindValidator, Admission: &a})
	assertCheckTxOK(t, app, raw)
	result := finalizeOnly(t, app, 2, 105, raw)
	if len(result.ValidatorUpdates) != 1 || result.ValidatorUpdates[0].Power != 10 {
		t.Fatal("missing consensus validator update")
	}
	if _, err := app.Commit(context.Background(), &abcitypes.RequestCommit{}); err != nil {
		t.Fatal(err)
	}
	store := storage.NewBlockchainStorage(app.store.FilePath)
	restored, err := store.LoadBlockchain()
	if err != nil {
		t.Fatal(err)
	}
	if restored.GetValidatorPolicy().Pending.ActivateHeight != 4 {
		t.Fatal("pending admission lost on restart")
	}
	if restored.GetBalanceUnits(treasury.PublicKey) != transaction.InitialSupplyUnitsString {
		t.Fatal("admission changed treasury balance")
	}
	if string(restored.StateHash()) != string(chain.StateHash()) {
		t.Fatal("application hash changed after reload")
	}
	finalizeAndCommit(t, app, 3, 110)
	finalizeAndCommit(t, app, 4, 115)
	if len(chain.GetValidatorPolicy().Validators) != 3 {
		t.Fatal("new validator never activated")
	}
	rejected, err = app.CheckTx(context.Background(), &abcitypes.RequestCheckTx{Tx: raw})
	if err != nil || rejected.Code == 0 {
		t.Fatal("replayed admission accepted")
	}
}
