// Package command coordinates operations spanning business owners.
package command

import (
	"context"
	"errors"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/effort"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store combines workspace reads with the office command transaction.
type Store struct{ *work.Store }

func New(pool *pgxpool.Pool) *Store { return &Store{Store: &work.Store{Pool: pool}} }

// Execute commits a single office-scoped change, its audit and its replay
// receipt together. Never retry an ambiguous commit or a cancelled request.
func (s *Store) Execute(ctx context.Context, hash [32]byte, c work.Command) (work.Result, error) {
	for attempt := 0; ; attempt++ {
		var result work.Result
		err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			var e error
			result, e = work.Apply(ctx, tx, hash, c, convert, effort.Record, production.Save)
			return e
		})
		if err == nil {
			return result, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return work.Result{}, access.ErrNotFound
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) {
			return work.Result{}, err
		}
		switch pg.Code {
		case "23505", "22003":
			return work.Result{}, access.ErrConflict
		case "40001", "40P01":
			if attempt == 2 || ctx.Err() != nil {
				return work.Result{}, err
			}
		default:
			return work.Result{}, err
		}
	}
}

// convert runs after the existing client (if selected) and qualified lead
// have been locked. Only the outer command records the quote receipt.
func convert(ctx context.Context, clientID string, steps work.Conversion) (work.Result, error) {
	if clientID == "" {
		client, err := steps.CreateClient(ctx)
		if err != nil {
			return work.Result{}, err
		}
		clientID = client.ID
	}
	quote, err := steps.CreateQuote(ctx, clientID)
	if err != nil {
		return work.Result{}, err
	}
	if err := steps.MarkConverted(ctx, clientID, quote.ID); err != nil {
		return work.Result{}, err
	}
	return quote, nil
}
