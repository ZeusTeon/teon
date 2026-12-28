package tradegateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"teon.network/transaction"
)

var ErrTransactionNotFinal = errors.New("TEON transaction is not final")

type TransferVerifier interface {
	VerifyFinalTransfer(
		context.Context,
		string,
		string,
		string,
		string,
	) error
}

type NodeClient struct {
	BaseURL string
	Client  *http.Client
}

func NewNodeClient(cfg Config) *NodeClient {
	return &NodeClient{
		BaseURL: cfg.NodeURL,
		Client:  &http.Client{Timeout: 8 * time.Second},
	}
}

func (client *NodeClient) VerifyFinalTransfer(
	ctx context.Context,
	transactionID string,
	from string,
	to string,
	amountUnits string,
) error {
	if !transaction.IsTokenID(transactionID) {
		return fmt.Errorf("invalid TEON transaction id")
	}
	endpoint := client.BaseURL + "/api/transaction/status?" + url.Values{
		"id": {transactionID},
	}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := client.Client.Do(request)
	if err != nil {
		return fmt.Errorf("TEON node unavailable: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("TEON node returned HTTP %d", response.StatusCode)
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Found       bool                     `json:"found"`
			Final       bool                     `json:"final"`
			Transaction *transaction.Transaction `json:"transaction"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("decode TEON transaction status: %w", err)
	}
	if !payload.Success || !payload.Data.Found || payload.Data.Transaction == nil ||
		!payload.Data.Final {
		return ErrTransactionNotFinal
	}
	tx := payload.Data.Transaction
	if strings.ToLower(tx.ID) != strings.ToLower(transactionID) ||
		strings.ToLower(tx.From) != strings.ToLower(from) ||
		strings.ToLower(tx.To) != strings.ToLower(to) ||
		tx.AmountUnits != amountUnits ||
		tx.Type != "" {
		return fmt.Errorf("TEON transaction does not match the order")
	}
	return nil
}
