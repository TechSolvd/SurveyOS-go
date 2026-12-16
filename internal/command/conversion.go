// Package command coordinates operations spanning business owners.
package command

import "context"

// Result identifies the committed aggregate for an office command.
type Result struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// Conversion binds each audited operation to the caller's transaction.
type Conversion interface {
	CreateClient(context.Context) (Result, error)
	CreateQuote(ctx context.Context, clientID string) (Result, error)
	MarkConverted(ctx context.Context, clientID, projectID string) error
}

// Convert runs after the existing client (if selected) and qualified lead
// have been locked. Only the outer command records the quote receipt.
func Convert(ctx context.Context, clientID string, steps Conversion) (Result, error) {
	if clientID == "" {
		client, err := steps.CreateClient(ctx)
		if err != nil {
			return Result{}, err
		}
		clientID = client.ID
	}
	quote, err := steps.CreateQuote(ctx, clientID)
	if err != nil {
		return Result{}, err
	}
	if err := steps.MarkConverted(ctx, clientID, quote.ID); err != nil {
		return Result{}, err
	}
	return quote, nil
}
