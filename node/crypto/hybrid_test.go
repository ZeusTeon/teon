package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestSigningRejectsUnsupportedKeys(t *testing.T) {
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []*ecdsa.PrivateKey{nil, {}, {PublicKey: ecdsa.PublicKey{Curve: elliptic.P256()}}, other} {
		if _, err := SignMessage([]byte("test"), key); err == nil {
			t.Fatal("accepted invalid P-256 signing key")
		}
		if _, err := HybridAddress(key, NewMLDSASeed()); err == nil {
			t.Fatal("derived a hybrid address from an invalid P-256 key")
		}
	}
}

func TestHybridRequiresBothKeysAndBothSignatures(t *testing.T) {
	key, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	seed := NewMLDSASeed()
	address, err := HybridAddress(key, seed)
	if err != nil || !IsHybridAddress(address) || IsHybridAddress(strings.ToUpper(address)) {
		t.Fatal("address round trip failed")
	}
	bad := address[:len(address)-1] + "0"
	if bad == address {
		bad = address[:len(address)-1] + "1"
	}
	if IsHybridAddress(bad) {
		t.Fatal("address checksum ignored")
	}
	id := Hash256([]byte("test transfer"))
	sig, err := SignHybrid(address, id, key, seed)
	if err != nil || !VerifyHybrid(address, id, sig) {
		t.Fatalf("hybrid round trip failed: %v", err)
	}
	if len(sig) != 7190 || len(address) != 76 {
		t.Fatal("unexpected proof or address size; check API contract")
	}
	if _, err := SignHybrid(address, id, key, NewMLDSASeed()); err == nil {
		t.Fatal("accepted a different ML-DSA signing key")
	}
	if VerifyHybrid(address, Hash256([]byte("changed")), sig) {
		t.Fatal("wrong message accepted")
	}
	raw, err := base64.RawURLEncoding.DecodeString(sig[len(hybridPrefix):])
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, classicSize, keysSize, keysSize + classicSize} {
		raw[offset] ^= 1
		modified := hybridPrefix + base64.RawURLEncoding.EncodeToString(raw)
		if VerifyHybrid(address, id, modified) {
			t.Errorf("accepted modified component at byte %d", offset)
		}
		raw[offset] ^= 1
	}
	for _, invalid := range []string{"", sig[:len(sig)-1], sig + "=", sig[:9] + "!" + sig[10:], "bad_" + sig[4:]} {
		if VerifyHybrid(address, id, invalid) {
			t.Error("accepted a malformed proof")
		}
	}
}
