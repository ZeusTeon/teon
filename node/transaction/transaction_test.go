package transaction

import (
	"strings"
	"testing"

	"teon.network/crypto"
)

func TestUnitsFromAmountUsesEightDecimals(t *testing.T) {
	units, ok := UnitsFromAmount(1.23456789)
	if !ok {
		t.Fatal("expected amount to convert")
	}
	if units.String() != "123456789" {
		t.Fatalf("expected 123456789 units, got %s", units.String())
	}

	if _, ok := UnitsFromAmount(0.000000001); ok {
		t.Fatal("expected sub-atomic amount to be rejected")
	}
}

func TestTransactionCarriesAtomicUnits(t *testing.T) {
	tx := NewTransaction("SYSTEM", "alice", 1.5)
	tx.Signature = "SYSTEM"

	if tx.AmountUnits != "150000000" {
		t.Fatalf("expected 150000000 amount units, got %s", tx.AmountUnits)
	}
	if !tx.IsValid() {
		t.Fatal("expected transaction with atomic units to be valid")
	}
}

func TestInitialSupplyUnitsExceedsInt64Safely(t *testing.T) {
	units := InitialSupplyUnits()
	if units.String() != InitialSupplyUnitsString {
		t.Fatalf("expected %s, got %s", InitialSupplyUnitsString, units.String())
	}
}

func TestRejectsNonCanonicalAtomicUnits(t *testing.T) {
	sender, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tx := NewTransactionFromUnits(
		crypto.GetPublicKeyString(&sender.PublicKey),
		crypto.GetPublicKeyString(&recipient.PublicKey),
		"1",
	)
	tx.AmountUnits = "01"
	tx.Amount = 0
	tx.Nonce = 1
	tx.ID = tx.CalculateHash()
	tx.Signature, err = crypto.SignMessage([]byte(tx.ID), sender)
	if err != nil {
		t.Fatal(err)
	}
	if tx.IsValid() {
		t.Fatal("expected leading-zero amount_units to be rejected")
	}
}

func TestRejectsOversizedAtomicUnits(t *testing.T) {
	if _, ok := ParseUnits(strings.Repeat("9", MaxUnitsDigits+1)); ok {
		t.Fatal("expected oversized atomic value to be rejected")
	}
}

func TestRejectsNonCanonicalRecipientAddress(t *testing.T) {
	sender, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tx := NewTransactionFromUnits(crypto.GetPublicKeyString(&sender.PublicKey), "not-an-address", "1")
	tx.Nonce = 1
	tx.ID = tx.CalculateHash()
	tx.Signature, err = crypto.SignMessage([]byte(tx.ID), sender)
	if err != nil {
		t.Fatal(err)
	}
	if tx.IsValid() {
		t.Fatal("expected invalid recipient address to be rejected")
	}
}

func TestMemoIsSignedAndBackwardCompatibleWhenEmpty(t *testing.T) {
	sender, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := crypto.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tx := NewTransactionFromUnits(
		crypto.GetPublicKeyString(&sender.PublicKey),
		crypto.GetPublicKeyString(&recipient.PublicKey),
		"100",
	)
	tx.Nonce = 1
	hashWithoutMemo := tx.CalculateHash()
	tx.Memo = "customer:12345"
	if tx.CalculateHash() == hashWithoutMemo {
		t.Fatal("expected memo to change the transaction hash")
	}
	if err := tx.SignTransaction(sender); err != nil {
		t.Fatal(err)
	}
	if !tx.IsValid() {
		t.Fatal("expected signed memo transaction to be valid")
	}
	tx.Memo = "customer:54321"
	if tx.IsValid() {
		t.Fatal("expected memo tampering to invalidate the signature")
	}

	tx.Memo = ""
	tx.Signature = ""
	tx.ID = ""
	if tx.CalculateHash() != hashWithoutMemo {
		t.Fatal("expected empty memo to preserve the legacy transaction hash")
	}
}

func TestMemoRejectsUnsafeCharacters(t *testing.T) {
	for _, value := range []string{"contains space", "../escape", strings.Repeat("a", MaxMemoLength+1)} {
		if IsMemo(value) {
			t.Fatalf("expected memo %q to be rejected", value)
		}
	}
	if !IsMemo("exchange:user_123-abc") {
		t.Fatal("expected canonical exchange memo to be accepted")
	}
}

func TestMemoHashMatchesBrowserExchangeVector(t *testing.T) {
	tx := &Transaction{
		NetworkID:   "teon-mainnet",
		From:        strings.Repeat("0", 128),
		To:          strings.Repeat("1", 128),
		AmountUnits: "100000000",
		FeeUnits:    "0",
		Nonce:       1,
		Timestamp:   1760000000000,
		Memo:        "exchange:user_123",
	}
	const expected = "136affdde70d0c3ed4a21233bcb13eff2188bf3a05d9f8609fa539c8f3fa8030"
	if got := tx.CalculateHash(); got != expected {
		t.Fatalf("memo transaction hash = %s, want %s", got, expected)
	}
}
