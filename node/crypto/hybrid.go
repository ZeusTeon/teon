package crypto

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

// This experimental suite is not a CometBFT validator signature scheme.
const (
	hybridPrefix  = "pq1_"
	hybridContext = "TEON/tx/P256+ML-DSA-65/v1"
	classicSize   = 64 // X || Y for public keys, r || s for signatures
	keysSize      = classicSize + mldsa65.PublicKeySize
	proofSize     = keysSize + classicSize + mldsa65.SignatureSize
)

func NewMLDSASeed() string {
	var seed [mldsa65.SeedSize]byte
	rand.Read(seed[:])
	defer clear(seed[:])
	return hex.EncodeToString(seed[:])
}

func hybridKeys(key *ecdsa.PrivateKey, encodedSeed string) ([]byte, *mldsa65.PrivateKey, error) {
	var seed [mldsa65.SeedSize]byte
	defer clear(seed[:])
	if !validSigningKey(key) || len(encodedSeed) != hex.EncodedLen(len(seed)) {
		return nil, nil, errors.New("invalid hybrid key material")
	}
	if _, err := hex.Decode(seed[:], []byte(encodedSeed)); err != nil {
		return nil, nil, errors.New("invalid ML-DSA seed")
	}
	pub, secret := mldsa65.NewKeyFromSeed(&seed)
	keys := make([]byte, keysSize)
	key.X.FillBytes(keys[:32])
	key.Y.FillBytes(keys[32:classicSize])
	copy(keys[classicSize:], pub.Bytes())
	return keys, secret, nil
}

func hybridAddress(keys []byte) string {
	body := hybridPrefix + Hash256(append([]byte("TEON/address/P256+ML-DSA-65/v1\x00"), keys...))
	return body + Hash256([]byte(body))[:8]
}

func HybridAddress(key *ecdsa.PrivateKey, seed string) (string, error) {
	keys, _, err := hybridKeys(key, seed)
	if err != nil {
		return "", err
	}
	return hybridAddress(keys), nil
}

func IsHybridAddress(address string) bool {
	const n = len(hybridPrefix) + 64
	if len(address) != n+8 || !strings.HasPrefix(address, hybridPrefix) {
		return false
	}
	for _, c := range address[len(hybridPrefix):n] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return address[n:] == Hash256([]byte(address[:n]))[:8]
}

// The signed transaction ID includes the network and the commitment to both keys.
func SignHybrid(address, id string, key *ecdsa.PrivateKey, seed string) (string, error) {
	keys, secret, err := hybridKeys(key, seed)
	if err != nil || hybridAddress(keys) != address {
		return "", errors.New("hybrid keys do not match sender")
	}
	classic, err := SignMessage([]byte(hybridContext+"\x00"+id), key)
	if err != nil {
		return "", err
	}
	proof := make([]byte, proofSize)
	copy(proof, keys)
	if _, err := hex.Decode(proof[keysSize:], []byte(classic)); err != nil {
		return "", err
	}
	if err := mldsa65.SignTo(secret, []byte(id), []byte(hybridContext), true, proof[keysSize+classicSize:]); err != nil {
		return "", err
	}
	return hybridPrefix + base64.RawURLEncoding.EncodeToString(proof), nil
}

func VerifyHybrid(address, id, signature string) bool {
	if len(signature) != len(hybridPrefix)+base64.RawURLEncoding.EncodedLen(proofSize) ||
		!strings.HasPrefix(signature, hybridPrefix) {
		return false
	}
	proof, err := base64.RawURLEncoding.Strict().DecodeString(signature[len(hybridPrefix):])
	if err != nil || len(proof) != proofSize || hybridAddress(proof[:keysSize]) != address {
		return false
	}
	classic, err := PublicKeyFromString(hex.EncodeToString(proof[:classicSize]))
	if err != nil || !VerifySignature([]byte(hybridContext+"\x00"+id),
		hex.EncodeToString(proof[keysSize:keysSize+classicSize]), classic) {
		return false
	}
	var pub mldsa65.PublicKey
	if err := pub.UnmarshalBinary(proof[classicSize:keysSize]); err != nil {
		return false
	}
	return mldsa65.Verify(&pub, []byte(id), []byte(hybridContext), proof[keysSize+classicSize:])
}
