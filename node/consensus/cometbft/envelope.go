package cometbft

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

const (
	EnvelopeVersion       = 1
	EnvelopeKindTx        = "transaction"
	EnvelopeKindGenesis   = "genesis_claim"
	EnvelopeKindValidator = "validator_admission"
	MaxEnvelopeBytes      = 1 << 20
	ApplicationVersion    = 1
	ApplicationName       = "teon-abci"
	ApplicationVersionID  = "0.1.0"
)

// Envelope is the canonical transaction payload replicated by CometBFT.
type Envelope struct {
	Version     uint32                     `json:"version"`
	Kind        string                     `json:"kind"`
	Transaction *transaction.Transaction   `json:"transaction"`
	Admission   *validatorpolicy.Admission `json:"admission,omitempty"`
}

func NewTransactionEnvelope(tx *transaction.Transaction) Envelope {
	return Envelope{
		Version:     EnvelopeVersion,
		Kind:        EnvelopeKindTx,
		Transaction: tx,
	}
}

func NewGenesisEnvelope(proof *transaction.Transaction) Envelope {
	return Envelope{
		Version:     EnvelopeVersion,
		Kind:        EnvelopeKindGenesis,
		Transaction: proof,
	}
}

func (e Envelope) Encode() ([]byte, error) {
	if err := e.ValidateShape(); err != nil {
		return nil, err
	}
	return json.Marshal(e)
}

func (e Envelope) ValidateShape() error {
	if e.Version != EnvelopeVersion {
		return fmt.Errorf("unsupported envelope version")
	}
	if e.Kind == EnvelopeKindValidator {
		if e.Transaction != nil || e.Admission == nil {
			return fmt.Errorf("only validator admission is required")
		}
		return e.Admission.ValidateProof()
	}
	if e.Transaction == nil || e.Admission != nil {
		return fmt.Errorf("transaction is required")
	}
	switch e.Kind {
	case EnvelopeKindTx, EnvelopeKindGenesis:
		return nil
	default:
		return fmt.Errorf("unsupported envelope kind")
	}
}

func DecodeEnvelope(data []byte) (Envelope, error) {
	if len(data) == 0 || len(data) > MaxEnvelopeBytes {
		return Envelope{}, fmt.Errorf("invalid envelope size")
	}

	var envelope Envelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return Envelope{}, fmt.Errorf("decode envelope: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return Envelope{}, err
	}
	if err := envelope.ValidateShape(); err != nil {
		return Envelope{}, err
	}
	return envelope, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values are not allowed")
		}
		return fmt.Errorf("invalid trailing JSON: %w", err)
	}
	return nil
}
