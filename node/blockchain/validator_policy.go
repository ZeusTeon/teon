package blockchain

import (
	"fmt"

	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

func (bc *Blockchain) GetValidatorPolicy() *validatorpolicy.State {
	bc.Mutex.RLock()
	defer bc.Mutex.RUnlock()
	return bc.ValidatorPolicy.Clone()
}

func (bc *Blockchain) InitializeValidatorPolicy(policy *validatorpolicy.State) error {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()
	if err := policy.Validate(); err != nil {
		return err
	}
	if policy.NetworkID != bc.NetworkID || !transaction.IsAddressForNetwork(bc.NetworkID, policy.TreasuryAddress) ||
		bc.ValidatorPolicy != nil || len(bc.Chain) != 1 || bc.Chain[0].Index != 0 {
		return fmt.Errorf("validator policy must be initialized with the reserved treasury at genesis")
	}
	bc.ValidatorPolicy = policy.Clone()
	return nil
}

func (bc *Blockchain) AdvanceValidatorPolicy(height int64) {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()
	if bc.ValidatorPolicy != nil {
		bc.ValidatorPolicy.Advance(height)
	}
}

func (bc *Blockchain) ApplyValidatorAdmission(admission validatorpolicy.Admission, height int64) error {
	bc.Mutex.Lock()
	defer bc.Mutex.Unlock()
	policy := bc.ValidatorPolicy.Clone()
	if err := policy.Apply(admission, height); err != nil {
		return err
	}
	bc.ValidatorPolicy = policy
	return nil
}
