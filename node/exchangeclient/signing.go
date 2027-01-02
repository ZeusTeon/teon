package exchangeclient

import (
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"

	"teon.network/exchangeapi"
	"teon.network/transaction"
)

type SigningPayload struct {
	Transaction exchangeapi.BroadcastTransaction
	Digest      [32]byte
}

// BuildTransfer creates the canonical transaction id and digest for an isolated signer.
// The signer must sign Digest directly with P-256 ECDSA and must not hash it again.
func BuildTransfer(
	networkID string,
	from string,
	to string,
	assetID string,
	amountUnits string,
	memo string,
	nonce int64,
	timestamp int64,
) (SigningPayload, error) {
	if !transaction.IsNetworkID(networkID) || networkID == transaction.HybridTestNetwork {
		return SigningPayload{}, fmt.Errorf("invalid network id")
	}
	if !transaction.IsAddress(from) || !transaction.IsAddress(to) {
		return SigningPayload{}, fmt.Errorf("invalid TEON address")
	}
	amount, ok := transaction.ParseUnits(amountUnits)
	if !ok || amount.Sign() <= 0 {
		return SigningPayload{}, fmt.Errorf("amount_units must be a positive canonical integer")
	}
	if memo != "" && !transaction.IsMemo(memo) {
		return SigningPayload{}, fmt.Errorf("invalid memo")
	}
	if nonce < 1 || nonce > transaction.MaxJSONSafeNonce {
		return SigningPayload{}, fmt.Errorf("invalid nonce")
	}
	if timestamp < 1 {
		return SigningPayload{}, fmt.Errorf("invalid timestamp")
	}

	tx := &transaction.Transaction{
		NetworkID:   networkID,
		From:        from,
		To:          to,
		AmountUnits: amountUnits,
		FeeUnits:    "0",
		Nonce:       nonce,
		Timestamp:   timestamp,
		Memo:        memo,
	}
	switch {
	case assetID == "" || assetID == exchangeapi.NativeAssetID:
	case transaction.IsTokenID(assetID):
		tx.Type = transaction.TransactionTypeTokenTransfer
		tx.TokenID = assetID
	default:
		return SigningPayload{}, fmt.Errorf("asset id must be TEON or a token id")
	}
	tx.ID = tx.CalculateHash()
	digest := sha256.Sum256([]byte(tx.ID))

	return SigningPayload{
		Transaction: exchangeapi.BroadcastTransaction{
			ID:          tx.ID,
			Type:        tx.Type,
			NetworkID:   tx.NetworkID,
			From:        tx.From,
			To:          tx.To,
			AmountUnits: tx.AmountUnits,
			FeeUnits:    tx.FeeUnits,
			Nonce:       tx.Nonce,
			Timestamp:   strconv.FormatInt(tx.Timestamp, 10),
			Memo:        tx.Memo,
			TokenID:     tx.TokenID,
		},
		Digest: digest,
	}, nil
}

// AttachRawSignature adds a fixed-width r || s P-256 signature returned by an HSM.
func AttachRawSignature(
	payload SigningPayload,
	signature []byte,
) (exchangeapi.BroadcastTransaction, error) {
	if len(signature) != 64 {
		return exchangeapi.BroadcastTransaction{}, fmt.Errorf("P-256 signature must contain 64 bytes")
	}
	payload.Transaction.Signature = hex.EncodeToString(signature)
	return payload.Transaction, nil
}

// RawP256SignatureFromDER converts a standard ASN.1 DER ECDSA signature to r || s.
func RawP256SignatureFromDER(der []byte) ([]byte, error) {
	var signature struct {
		R *big.Int
		S *big.Int
	}
	rest, err := asn1.Unmarshal(der, &signature)
	order := elliptic.P256().Params().N
	if err != nil ||
		len(rest) != 0 ||
		signature.R == nil ||
		signature.S == nil ||
		signature.R.Sign() <= 0 ||
		signature.S.Sign() <= 0 ||
		signature.R.Cmp(order) >= 0 ||
		signature.S.Cmp(order) >= 0 {
		return nil, fmt.Errorf("invalid DER P-256 signature")
	}
	raw := make([]byte, 64)
	signature.R.FillBytes(raw[:32])
	signature.S.FillBytes(raw[32:])
	return raw, nil
}
