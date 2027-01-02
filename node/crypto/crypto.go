package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
)

// GenerateKeyPair generates ECDSA key pair
func GenerateKeyPair() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// TEON encodes coordinates and signature components in fixed 32-byte fields.
func validSigningKey(key *ecdsa.PrivateKey) bool {
	curve := elliptic.P256()
	return key != nil && key.Curve == curve && key.X != nil && key.Y != nil &&
		key.D != nil && key.D.Sign() > 0 && key.D.Cmp(curve.Params().N) < 0 &&
		curve.IsOnCurve(key.X, key.Y)
}

// SignMessage signs a message with a private key
func SignMessage(message []byte, privateKey *ecdsa.PrivateKey) (string, error) {
	if !validSigningKey(privateKey) {
		return "", fmt.Errorf("invalid P-256 signing key")
	}
	hash := sha256.Sum256(message)
	r, s, err := ecdsa.Sign(rand.Reader, privateKey, hash[:])
	if err != nil {
		return "", err
	}

	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return hex.EncodeToString(signature), nil
}

// VerifySignature verifies a message signature
func VerifySignature(message []byte, signature string, publicKey *ecdsa.PublicKey) bool {
	sigBytes, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}

	if len(sigBytes) != 64 {
		return false
	}

	r := new(big.Int).SetBytes(sigBytes[:32])
	s := new(big.Int).SetBytes(sigBytes[32:])
	hash := sha256.Sum256(message)
	return ecdsa.Verify(publicKey, hash[:], r, s)
}

// Hash256 hashes data using SHA256
func Hash256(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// GetPublicKeyString returns public key as string
func GetPublicKeyString(publicKey *ecdsa.PublicKey) string {
	return fmt.Sprintf("%064x%064x", publicKey.X, publicKey.Y)
}

// GetPrivateKeyString returns private key as string
func GetPrivateKeyString(privateKey *ecdsa.PrivateKey) string {
	return fmt.Sprintf("%064x", privateKey.D)
}

// PublicKeyFromString parses a TEON public key string.
func PublicKeyFromString(publicKeyStr string) (*ecdsa.PublicKey, error) {
	raw, err := hex.DecodeString(publicKeyStr)
	if err != nil {
		return nil, err
	}

	curve := elliptic.P256()
	var x, y *big.Int
	switch len(raw) {
	case 65:
		x, y = elliptic.Unmarshal(curve, raw)
	case 64:
		x = new(big.Int).SetBytes(raw[:32])
		y = new(big.Int).SetBytes(raw[32:])
	default:
		return nil, fmt.Errorf("invalid public key length")
	}

	if x == nil || y == nil || !curve.IsOnCurve(x, y) {
		return nil, fmt.Errorf("invalid public key")
	}

	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// PrivateKeyFromString parses a TEON private key string and derives its public key.
func PrivateKeyFromString(privateKeyStr string) (*ecdsa.PrivateKey, error) {
	raw, err := hex.DecodeString(privateKeyStr)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > 32 {
		return nil, fmt.Errorf("invalid private key length")
	}

	curve := elliptic.P256()
	d := new(big.Int).SetBytes(raw)
	if d.Sign() <= 0 || d.Cmp(curve.Params().N) >= 0 {
		return nil, fmt.Errorf("invalid private key")
	}

	x, y := curve.ScalarBaseMult(d.Bytes())
	return &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y},
		D:         d,
	}, nil
}
