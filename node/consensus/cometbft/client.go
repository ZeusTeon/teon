package cometbft

import (
	"context"
	"fmt"
	"strings"

	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	cmttypes "github.com/cometbft/cometbft/types"

	"teon.network/transaction"
	"teon.network/validatorpolicy"
)

// Client submits signed TEON envelopes to a local CometBFT RPC endpoint.
type Client struct {
	rpc *rpchttp.HTTP
}

func NewClient(rpcURL string) (*Client, error) {
	rpcURL = strings.TrimSpace(rpcURL)
	if rpcURL == "" {
		return nil, fmt.Errorf("CometBFT RPC URL is required")
	}
	client, err := rpchttp.NewWithTimeout(rpcURL, "/websocket", 10)
	if err != nil {
		return nil, fmt.Errorf("create CometBFT RPC client: %w", err)
	}
	return &Client{rpc: client}, nil
}

func (c *Client) SubmitTransaction(
	ctx context.Context,
	tx *transaction.Transaction,
) (string, error) {
	return c.submit(ctx, NewTransactionEnvelope(tx))
}

func (c *Client) SubmitGenesisClaim(
	ctx context.Context,
	proof *transaction.Transaction,
) (string, error) {
	return c.submit(ctx, NewGenesisEnvelope(proof))
}

func (c *Client) SubmitValidatorAdmission(ctx context.Context, admission *validatorpolicy.Admission) (string, error) {
	return c.submit(ctx, Envelope{Version: EnvelopeVersion, Kind: EnvelopeKindValidator, Admission: admission})
}

func (c *Client) CommittedHeight(ctx context.Context, networkID string) (int64, error) {
	if c == nil || c.rpc == nil {
		return 0, fmt.Errorf("CometBFT RPC client is not configured")
	}
	status, err := c.rpc.Status(ctx)
	if err != nil {
		return 0, fmt.Errorf("CometBFT RPC is unavailable: %w", err)
	}
	if status.NodeInfo.Network != networkID || networkID == "" {
		return 0, fmt.Errorf("CometBFT network mismatch")
	}
	if status.SyncInfo.CatchingUp {
		return 0, fmt.Errorf("CometBFT node is still catching up")
	}
	return status.SyncInfo.LatestBlockHeight, nil
}

// ValidatorCount reports the current consensus set size, not online peers.
func (c *Client) ValidatorCount(ctx context.Context) (int, error) {
	if c == nil || c.rpc == nil {
		return 0, fmt.Errorf("CometBFT RPC client is not configured")
	}
	perPage := 1
	result, err := c.rpc.Validators(ctx, nil, nil, &perPage)
	if err != nil {
		return 0, err
	}
	return result.Total, nil
}

func (c *Client) submit(ctx context.Context, envelope Envelope) (string, error) {
	if c == nil || c.rpc == nil {
		return "", fmt.Errorf("CometBFT RPC client is not configured")
	}
	raw, err := envelope.Encode()
	if err != nil {
		return "", err
	}
	result, err := c.rpc.BroadcastTxSync(ctx, cmttypes.Tx(raw))
	if err != nil {
		return "", fmt.Errorf("broadcast to CometBFT: %w", err)
	}
	if result.Code != 0 {
		message := strings.TrimSpace(result.Log)
		if message == "" {
			message = "transaction rejected by TEON consensus"
		}
		return "", fmt.Errorf("%s", message)
	}
	return fmt.Sprintf("%X", []byte(result.Hash)), nil
}
