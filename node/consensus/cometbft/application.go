package cometbft

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	"teon.network/blockchain"
	"teon.network/storage"
	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

const (
	codeInvalidEnvelope uint32 = 1
	codeInvalidState    uint32 = 2
)

// Application adapts TEON's deterministic asset state machine to CometBFT.
// CometBFT owns peer discovery, proposal voting, ordering, and finality.
type Application struct {
	abcitypes.BaseApplication

	chain   *blockchain.Blockchain
	store   *storage.BlockchainStorage
	archive *storage.TransactionArchive

	mutex        sync.Mutex
	pending      *blockchain.Blockchain
	pendingBlock *blockchain.Block
	pendingHash  []byte
	retainBlocks int64
}

var _ abcitypes.Application = (*Application)(nil)

func NewApplication(
	chain *blockchain.Blockchain,
	store *storage.BlockchainStorage,
	archive *storage.TransactionArchive,
	retainBlocks int64,
) (*Application, error) {
	if chain == nil || store == nil || archive == nil {
		return nil, fmt.Errorf("chain, storage, and archive are required")
	}
	if retainBlocks < 0 {
		return nil, fmt.Errorf("retain blocks must be non-negative")
	}
	if !chain.IsChainValid() {
		return nil, fmt.Errorf("cannot start ABCI with invalid chain")
	}
	return &Application{
		chain:        chain,
		store:        store,
		archive:      archive,
		retainBlocks: retainBlocks,
	}, nil
}

func (app *Application) Info(
	_ context.Context,
	_ *abcitypes.RequestInfo,
) (*abcitypes.ResponseInfo, error) {
	return &abcitypes.ResponseInfo{
		Data:             ApplicationName,
		Version:          ApplicationVersionID,
		AppVersion:       ApplicationVersion,
		LastBlockHeight:  app.chain.GetLatestIndex(),
		LastBlockAppHash: app.chain.StateHash(),
	}, nil
}

func (app *Application) InitChain(
	_ context.Context,
	req *abcitypes.RequestInitChain,
) (*abcitypes.ResponseInitChain, error) {
	if req == nil || req.ChainId != app.chain.NetworkID {
		return nil, fmt.Errorf("CometBFT chain id must match TEON network id")
	}
	if app.chain.GetLatestIndex() != 0 {
		return nil, fmt.Errorf("cannot initialize CometBFT over non-genesis TEON state")
	}
	if len(req.AppStateBytes) > 0 {
		var genesis validatorpolicy.Genesis
		if err := json.Unmarshal(req.AppStateBytes, &genesis); err != nil || genesis.Version != validatorpolicy.Version ||
			!transaction.IsAddressForNetwork(req.ChainId, genesis.TreasuryAddress) {
			return nil, fmt.Errorf("valid genesis policy and reserved treasury address required")
		}
		policy := &validatorpolicy.State{Version: validatorpolicy.Version, NetworkID: req.ChainId, TreasuryAddress: genesis.TreasuryAddress}
		for _, validator := range req.Validators {
			policy.Validators = append(policy.Validators, validatorpolicy.Validator{
				PublicKey: base64.StdEncoding.EncodeToString(validator.PubKey.GetEd25519()), Power: validator.Power,
			})
		}
		validatorpolicy.Sort(policy.Validators)
		if err := policy.Validate(); err != nil {
			return nil, err
		}
		if existing := app.chain.GetValidatorPolicy(); existing != nil {
			expected, _ := json.Marshal(policy)
			actual, _ := json.Marshal(existing)
			if !bytes.Equal(expected, actual) {
				return nil, fmt.Errorf("stored policy does not match genesis")
			}
		} else if err := app.chain.InitializeValidatorPolicy(policy); err != nil {
			return nil, err
		}
		if err := app.store.SaveBlockchain(app.chain); err != nil {
			return nil, err
		}
	} else if app.chain.GetValidatorPolicy() != nil {
		return nil, fmt.Errorf("genesis policy is missing")
	}
	return &abcitypes.ResponseInitChain{AppHash: app.chain.StateHash()}, nil
}

func (app *Application) CheckTx(
	_ context.Context,
	req *abcitypes.RequestCheckTx,
) (*abcitypes.ResponseCheckTx, error) {
	if req == nil {
		return rejectedCheckTx(codeInvalidEnvelope, "transaction is required"), nil
	}
	envelope, err := DecodeEnvelope(req.Tx)
	if err != nil {
		return rejectedCheckTx(codeInvalidEnvelope, err.Error()), nil
	}

	if envelope.Kind == EnvelopeKindTx {
		if !app.chain.CheckCommittedTransaction(envelope.Transaction) {
			return rejectedCheckTx(codeInvalidState, "transaction failed TEON state validation"), nil
		}
	} else if _, err := applyEnvelope(app.chain.CloneCommitted(), envelope); err != nil {
		return rejectedCheckTx(codeInvalidState, err.Error()), nil
	}
	return &abcitypes.ResponseCheckTx{Code: abcitypes.CodeTypeOK}, nil
}

func (app *Application) PrepareProposal(
	_ context.Context,
	req *abcitypes.RequestPrepareProposal,
) (*abcitypes.ResponsePrepareProposal, error) {
	if req == nil {
		return &abcitypes.ResponsePrepareProposal{}, nil
	}

	candidate := app.chain.CloneCommitted()
	selected := make([][]byte, 0, len(req.Txs))
	var selectedBytes int64
	for _, raw := range req.Txs {
		if len(selected) >= candidate.MaxTransactionsPerBlock {
			break
		}
		if int64(len(raw))+selectedBytes > req.MaxTxBytes {
			break
		}
		envelope, err := DecodeEnvelope(raw)
		if err != nil {
			continue
		}
		if _, err := applyEnvelope(candidate, envelope); err != nil {
			continue
		}
		selected = append(selected, raw)
		selectedBytes += int64(len(raw))
	}
	return &abcitypes.ResponsePrepareProposal{Txs: selected}, nil
}

func (app *Application) ProcessProposal(
	_ context.Context,
	req *abcitypes.RequestProcessProposal,
) (*abcitypes.ResponseProcessProposal, error) {
	if req == nil || len(req.Txs) > app.chain.MaxTransactionsPerBlock {
		return rejectedProposal(), nil
	}

	candidate := app.chain.CloneCommitted()
	for _, raw := range req.Txs {
		envelope, err := DecodeEnvelope(raw)
		if err != nil {
			return rejectedProposal(), nil
		}
		if _, err := applyEnvelope(candidate, envelope); err != nil {
			return rejectedProposal(), nil
		}
	}
	return &abcitypes.ResponseProcessProposal{
		Status: abcitypes.ResponseProcessProposal_ACCEPT,
	}, nil
}

func (app *Application) FinalizeBlock(
	_ context.Context,
	req *abcitypes.RequestFinalizeBlock,
) (*abcitypes.ResponseFinalizeBlock, error) {
	if req == nil {
		return nil, fmt.Errorf("finalize request is required")
	}

	app.mutex.Lock()
	defer app.mutex.Unlock()
	if app.pending != nil {
		return nil, fmt.Errorf("previous finalized state has not been committed")
	}
	if len(req.Txs) > app.chain.MaxTransactionsPerBlock {
		return nil, fmt.Errorf("consensus block exceeds TEON transaction limit")
	}

	candidate := app.chain.CloneCommitted()
	results := make([]*abcitypes.ExecTxResult, len(req.Txs))
	candidate.AdvanceValidatorPolicy(req.Height)
	var validatorUpdates []abcitypes.ValidatorUpdate
	for i, raw := range req.Txs {
		envelope, err := DecodeEnvelope(raw)
		if err != nil {
			results[i] = rejectedExecTx(codeInvalidEnvelope, err.Error())
			continue
		}
		_, err = applyEnvelope(candidate, envelope)
		if err != nil {
			results[i] = rejectedExecTx(codeInvalidState, err.Error())
			continue
		}
		results[i] = &abcitypes.ExecTxResult{Code: abcitypes.CodeTypeOK}
		if envelope.Kind == EnvelopeKindValidator {
			key, _ := validatorpolicy.DecodePublicKey(envelope.Admission.PublicKey)
			validatorUpdates = append(validatorUpdates, abcitypes.Ed25519ValidatorUpdate(key, envelope.Admission.Power))
		}
	}

	block, err := candidate.FinalizeConsensusBlock(req.Height, req.Time.Unix())
	if err != nil {
		return nil, err
	}
	appHash := candidate.StateHash()
	if len(appHash) == 0 {
		return nil, fmt.Errorf("could not calculate TEON application hash")
	}

	app.pending = candidate
	app.pendingBlock = block
	app.pendingHash = append([]byte(nil), appHash...)
	return &abcitypes.ResponseFinalizeBlock{
		TxResults:        results,
		AppHash:          append([]byte(nil), appHash...),
		ValidatorUpdates: validatorUpdates,
	}, nil
}

func (app *Application) Commit(
	_ context.Context,
	_ *abcitypes.RequestCommit,
) (*abcitypes.ResponseCommit, error) {
	app.mutex.Lock()
	defer app.mutex.Unlock()
	if app.pending == nil || app.pendingBlock == nil {
		return nil, fmt.Errorf("no finalized TEON state to commit")
	}

	if err := app.store.SaveBlockchain(app.pending); err != nil {
		return nil, fmt.Errorf("persist committed TEON state: %w", err)
	}
	if err := app.archive.ArchiveBlock(app.pendingBlock); err != nil {
		return nil, fmt.Errorf("archive consensus block: %w", err)
	}
	if err := app.chain.ReplaceCommitted(app.pending); err != nil {
		return nil, fmt.Errorf("publish committed TEON state: %w", err)
	}

	retainHeight := int64(0)
	if app.retainBlocks > 0 && app.pendingBlock.Index > app.retainBlocks {
		retainHeight = app.pendingBlock.Index - app.retainBlocks + 1
	}
	app.pending = nil
	app.pendingBlock = nil
	app.pendingHash = nil
	return &abcitypes.ResponseCommit{RetainHeight: retainHeight}, nil
}

func (app *Application) Query(
	_ context.Context,
	req *abcitypes.RequestQuery,
) (*abcitypes.ResponseQuery, error) {
	if req == nil {
		return &abcitypes.ResponseQuery{Code: codeInvalidEnvelope, Log: "query is required"}, nil
	}
	switch req.Path {
	case "/status":
		value, err := json.Marshal(map[string]interface{}{
			"network_id": app.chain.NetworkID,
			"height":     app.chain.GetLatestIndex(),
			"app_hash":   hex.EncodeToString(app.chain.StateHash()),
		})
		if err != nil {
			return nil, err
		}
		return &abcitypes.ResponseQuery{
			Code:   abcitypes.CodeTypeOK,
			Key:    []byte(req.Path),
			Value:  value,
			Height: app.chain.GetLatestIndex(),
		}, nil
	case "/balance":
		address := string(req.Data)
		if !transaction.IsAddressForNetwork(app.chain.NetworkID, address) {
			return &abcitypes.ResponseQuery{Code: codeInvalidEnvelope, Log: "valid address required"}, nil
		}
		return &abcitypes.ResponseQuery{
			Code:   abcitypes.CodeTypeOK,
			Key:    []byte(address),
			Value:  []byte(app.chain.GetBalanceUnits(address)),
			Height: app.chain.GetLatestIndex(),
		}, nil
	default:
		return &abcitypes.ResponseQuery{Code: codeInvalidEnvelope, Log: "unknown query path"}, nil
	}
}

func applyEnvelope(candidate *blockchain.Blockchain, envelope Envelope) (bool, error) {
	height := candidate.GetLatestIndex() + 1
	candidate.AdvanceValidatorPolicy(height)
	tx := envelope.Transaction
	switch envelope.Kind {
	case EnvelopeKindValidator:
		if envelope.Admission == nil {
			return false, fmt.Errorf("validator admission required")
		}
		return false, candidate.ApplyValidatorAdmission(*envelope.Admission, height)
	case EnvelopeKindTx:
		if tx.From == "SYSTEM" || !candidate.AddTransaction(tx) {
			return false, fmt.Errorf("transaction failed TEON state validation")
		}
		return false, nil
	case EnvelopeKindGenesis:
		if !validGenesisProof(candidate.NetworkID, tx) {
			return false, fmt.Errorf("invalid signed genesis ownership proof")
		}
		if !candidate.QueueInitialSupply(tx.From) {
			return false, fmt.Errorf("initial supply is already assigned")
		}
		return true, nil
	default:
		return false, fmt.Errorf("unsupported envelope kind")
	}
}

func validGenesisProof(networkID string, proof *transaction.Transaction) bool {
	if proof == nil {
		return false
	}
	amount, amountOK := proof.AmountInUnits()
	return proof.IsValid() &&
		proof.IsTEONTransfer() &&
		proof.NetworkID == networkID &&
		proof.From == proof.To &&
		proof.Nonce == 1 &&
		amountOK &&
		amount.String() == "1"
}

func rejectedCheckTx(code uint32, message string) *abcitypes.ResponseCheckTx {
	return &abcitypes.ResponseCheckTx{Code: code, Log: message, Codespace: "teon"}
}

func rejectedExecTx(code uint32, message string) *abcitypes.ExecTxResult {
	return &abcitypes.ExecTxResult{Code: code, Log: message, Codespace: "teon"}
}

func rejectedProposal() *abcitypes.ResponseProcessProposal {
	return &abcitypes.ResponseProcessProposal{
		Status: abcitypes.ResponseProcessProposal_REJECT,
	}
}
