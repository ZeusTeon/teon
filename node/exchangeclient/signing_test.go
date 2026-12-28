package exchangeclient

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"math/big"
	"strconv"
	"testing"
	"time"

	"teon.network/crypto"
	"teon.network/exchangeapi"
	"teon.network/transaction"
)

func TestBuildTransferSupportsExternalRawSignature(t *testing.T) {
	sender, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := BuildTransfer(
		"teon-mainnet",
		crypto.GetPublicKeyString(&sender.PublicKey),
		crypto.GetPublicKeyString(&recipient.PublicKey),
		exchangeapi.NativeAssetID,
		"100000000",
		"customer:123",
		1,
		time.Now().UnixNano(),
	)
	if err != nil {
		t.Fatal(err)
	}
	r, s, err := ecdsa.Sign(rand.Reader, sender, payload.Digest[:])
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	s.FillBytes(raw[32:])
	signed, err := AttachRawSignature(payload, raw)
	if err != nil {
		t.Fatal(err)
	}

	tx := &transaction.Transaction{
		ID:          signed.ID,
		NetworkID:   signed.NetworkID,
		From:        signed.From,
		To:          signed.To,
		AmountUnits: signed.AmountUnits,
		FeeUnits:    signed.FeeUnits,
		Nonce:       signed.Nonce,
		Timestamp:   mustTimestamp(t, signed.Timestamp),
		Signature:   signed.Signature,
		Memo:        signed.Memo,
	}
	if !tx.IsValid() {
		t.Fatal("expected externally signed transaction to be valid")
	}
	expectedDigest := sha256.Sum256([]byte(tx.ID))
	if payload.Digest != expectedDigest {
		t.Fatal("unexpected signing digest")
	}
}

func mustTimestamp(t *testing.T, value string) int64 {
	t.Helper()
	timestamp, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return timestamp
}

func TestRawP256SignatureFromDER(t *testing.T) {
	der, err := asn1.Marshal(struct {
		R *big.Int
		S *big.Int
	}{
		R: big.NewInt(1),
		S: big.NewInt(2),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := RawP256SignatureFromDER(der)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 64 || raw[31] != 1 || raw[63] != 2 {
		t.Fatalf("unexpected raw signature: %x", raw)
	}
	if _, err := RawP256SignatureFromDER(append(der, 0)); err == nil {
		t.Fatal("expected trailing DER bytes to be rejected")
	}
}
