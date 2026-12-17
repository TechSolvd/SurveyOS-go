package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/jackc/pgx/v5"
)

func (in Input) invoiceChange(action string) billing.Change {
	return billing.Change{Action: action, InvoiceNumber: in.InvoiceNumber, Recipient: in.Recipient,
		Amount: in.Amount, Notes: in.Notes, IssuedOn: in.IssuedOn, DueOn: in.DueOn, PaidOn: in.PaidOn,
		Reference: in.Reference, Reason: in.Reason}
}

func (w *writer) changeInvoice(ctx context.Context) (Result, error) {
	c := w.Input.invoiceChange(w.Action)
	c.OfficeID, c.Actor, c.ID, c.ChildID, c.Version = w.OfficeID, w.actor, w.ID, w.ChildID, w.Version
	result, err := c.Apply(ctx, w.tx)
	if err != nil {
		return Result{}, err
	}
	if result.PaymentID != "" {
		w.facts["paymentId"] = result.PaymentID
	}
	if w.Action == "invoice.create" {
		w.facts["projectId"] = w.ID
	}
	return Result{ID: result.ID, Version: result.Version}, nil
}

func (s *Store) Billing(ctx context.Context, hash [32]byte, f Filter) (billing.Overview, error) {
	var page billing.Overview
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := postgres.New(tx).Current(ctx, hash)
		if err != nil {
			return err
		}
		if !p.Allows(f.OfficeID, "billing.read") {
			return access.ErrForbidden
		}
		offset, err := pageOffset(f, p.StaffID, "billing")
		if err != nil {
			return err
		}
		var more bool
		page, more, err = billing.Read(ctx, tx, f.OfficeID, f.Q, int(offset), pageSize)
		if err != nil {
			return err
		}
		if more {
			page.NextCursor = pageToken(f, p.StaffID, "billing", offset+pageSize)
		}
		return nil
	})
	if err != nil {
		return billing.Overview{}, err
	}
	return page, nil
}
