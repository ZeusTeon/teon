package validatorpolicy

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
)

const (
	Version              = 1
	MaxValidators        = 128
	AdmissionPower int64 = 10
)

type Genesis struct {
	Version         int    `json:"version"`
	TreasuryAddress string `json:"treasury_address"`
	Bootstrap       bool   `json:"bootstrap,omitempty"`
}

type Validator struct {
	PublicKey string `json:"public_key"`
	Power     int64  `json:"power"`
}

type PendingSet struct {
	Validators     []Validator `json:"validators"`
	ActivateHeight int64       `json:"activate_height"`
}

type State struct {
	Version         int         `json:"version"`
	NetworkID       string      `json:"network_id"`
	TreasuryAddress string      `json:"treasury_address"`
	Sequence        uint64      `json:"sequence"`
	Validators      []Validator `json:"validators"`
	Pending         *PendingSet `json:"pending,omitempty"`
}

type Approval struct {
	PublicKey string `json:"public_key"`
	Signature string `json:"signature"`
}

type Admission struct {
	NetworkID     string     `json:"network_id"`
	Sequence      uint64     `json:"sequence"`
	ExpiresHeight int64      `json:"expires_height"`
	PublicKey     string     `json:"public_key"`
	Power         int64      `json:"power"`
	Proof         string     `json:"proof"`
	Approvals     []Approval `json:"approvals"`
}

func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != encoded {
		return nil, fmt.Errorf("canonical base64 Ed25519 public key required")
	}
	return ed25519.PublicKey(key), nil
}

func (s *State) Clone() *State {
	if s == nil {
		return nil
	}
	cloned := *s
	cloned.Validators = append([]Validator(nil), s.Validators...)
	if s.Pending != nil {
		pending := *s.Pending
		pending.Validators = append([]Validator(nil), s.Pending.Validators...)
		cloned.Pending = &pending
	}
	return &cloned
}

func (s *State) Validate() error {
	if s == nil || s.Version != Version || s.NetworkID == "" {
		return fmt.Errorf("invalid validator policy")
	}
	if err := validateSet(s.Validators); err != nil {
		return err
	}
	if s.Pending != nil {
		if s.Pending.ActivateHeight < 2 {
			return fmt.Errorf("invalid activation height")
		}
		if err := validateSet(s.Pending.Validators); err != nil {
			return err
		}
	}
	return nil
}

func validateSet(validators []Validator) error {
	if len(validators) == 0 || len(validators) > MaxValidators {
		return fmt.Errorf("validator set must contain 1 to %d entries", MaxValidators)
	}
	last := ""
	for _, validator := range validators {
		if _, err := DecodePublicKey(validator.PublicKey); err != nil {
			return err
		}
		if validator.PublicKey <= last || validator.Power != AdmissionPower {
			return fmt.Errorf("validator keys must be unique and sorted with power %d", AdmissionPower)
		}
		last = validator.PublicKey
	}
	return nil
}

func Sort(validators []Validator) {
	sort.Slice(validators, func(i, j int) bool { return validators[i].PublicKey < validators[j].PublicKey })
}

func (s *State) Advance(height int64) {
	if s != nil && s.Pending != nil && height >= s.Pending.ActivateHeight {
		s.Validators = append([]Validator(nil), s.Pending.Validators...)
		s.Pending = nil
	}
}

// SignBytes is domain-separated from CometBFT consensus signatures.
func (a Admission) SignBytes() ([]byte, error) {
	if a.NetworkID == "" || a.Sequence == 0 || a.ExpiresHeight <= 0 || a.Power != AdmissionPower {
		return nil, fmt.Errorf("invalid admission fields")
	}
	if _, err := DecodePublicKey(a.PublicKey); err != nil {
		return nil, err
	}
	payload := struct {
		NetworkID     string `json:"network_id"`
		Sequence      uint64 `json:"sequence"`
		ExpiresHeight int64  `json:"expires_height"`
		PublicKey     string `json:"public_key"`
		Power         int64  `json:"power"`
	}{a.NetworkID, a.Sequence, a.ExpiresHeight, a.PublicKey, a.Power}
	data, err := json.Marshal(payload)
	return append([]byte("TEON/validator-admission/v1\n"), data...), err
}

func (a Admission) ValidateProof() error {
	message, err := a.SignBytes()
	if err != nil {
		return err
	}
	key, _ := DecodePublicKey(a.PublicKey)
	proof, err := base64.StdEncoding.Strict().DecodeString(a.Proof)
	if err != nil || !ed25519.Verify(key, append([]byte("candidate/"), message...), proof) {
		return fmt.Errorf("candidate ownership proof is invalid")
	}
	if len(a.Approvals) > MaxValidators {
		return fmt.Errorf("too many approvals")
	}
	return nil
}

func (s *State) Apply(a Admission, height int64) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if err := a.ValidateProof(); err != nil {
		return err
	}
	s.Advance(height)
	if s.Pending != nil {
		return fmt.Errorf("previous validator admission has not activated")
	}
	if a.NetworkID != s.NetworkID || a.Sequence != s.Sequence+1 || a.ExpiresHeight < height {
		return fmt.Errorf("admission network, sequence, or expiry does not match")
	}
	if height <= 0 || height > (1<<63-1)-2 || len(s.Validators) >= MaxValidators {
		return fmt.Errorf("validator admission limit reached")
	}
	weights := make(map[string]int64, len(s.Validators))
	var total, approved int64
	for _, validator := range s.Validators {
		if validator.PublicKey == a.PublicKey {
			return fmt.Errorf("candidate is already a validator")
		}
		weights[validator.PublicKey] = validator.Power
		total += validator.Power
	}
	message, _ := a.SignBytes()
	seen := make(map[string]bool)
	for _, approval := range a.Approvals {
		weight, member := weights[approval.PublicKey]
		if !member || seen[approval.PublicKey] {
			return fmt.Errorf("unknown or duplicate validator approval")
		}
		key, _ := DecodePublicKey(approval.PublicKey)
		signature, err := base64.StdEncoding.Strict().DecodeString(approval.Signature)
		if err != nil || !ed25519.Verify(key, message, signature) {
			return fmt.Errorf("invalid validator approval")
		}
		seen[approval.PublicKey] = true
		approved += weight
	}
	if approved*3 <= total*2 {
		return fmt.Errorf("more than two thirds of current voting power must approve")
	}
	validators := append(append([]Validator(nil), s.Validators...), Validator{PublicKey: a.PublicKey, Power: a.Power})
	Sort(validators)
	s.Pending = &PendingSet{Validators: validators, ActivateHeight: height + 2}
	s.Sequence = a.Sequence
	return nil
}
