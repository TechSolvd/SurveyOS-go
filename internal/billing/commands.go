// Package billing owns invoices and manual payment records.
package billing

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

type Change struct {
	OfficeID, Actor, Action, ID, ChildID       string
	Version                                    int64
	InvoiceNumber, Recipient, Notes, Amount    string
	IssuedOn, DueOn, PaidOn, Reference, Reason string
}

func Action(action string) bool {
	switch action {
	case "invoice.create", "invoice.send", "invoice.void", "payment.record", "payment.reverse":
		return true
	}
	return false
}

func text(value string) bool {
	return strings.TrimSpace(value) == value && value != "" && !strings.ContainsRune(value, 0)
}

func date(value string) bool {
	d, err := time.Parse(time.DateOnly, value)
	return err == nil && d.Year() > 0
}

var amountPattern = regexp.MustCompile(`^[0-9]{1,12}([.][0-9]{1,2})?$`)

func amount(value string) bool {
	return amountPattern.MatchString(value) && strings.Trim(value, "0.") != ""
}

func (c Change) Valid() bool {
	switch c.Action {
	case "invoice.create":
		return text(c.InvoiceNumber) && text(c.Recipient) && amount(c.Amount) && (c.Notes == "" || text(c.Notes))
	case "invoice.send":
		return date(c.IssuedOn) && date(c.DueOn) && c.IssuedOn <= c.DueOn
	case "invoice.void", "payment.reverse":
		return text(c.Reason)
	case "payment.record":
		return text(c.Reference) && date(c.PaidOn) && amount(c.Amount)
	}
	return false
}

type Result struct {
	ID        string
	Version   int64
	PaymentID string
}

// Apply runs inside the authorized command transaction. A project lock
// serializes archive against every change, including new invoices. Billing
// remains possible during a hold and on an unarchived terminal project.
func (c Change) Apply(ctx context.Context, tx pgx.Tx) (Result, error) {
	if !c.Valid() {
		return Result{}, access.ErrInvalid
	}
	var result Result
	if c.Action == "invoice.create" {
		var version int64
		err := tx.QueryRow(ctx, `SELECT version FROM projects WHERE office_id=$1 AND id=$2
   AND archived_at IS NULL FOR UPDATE`, c.OfficeID, c.ID).Scan(&version)
		if err != nil {
			return Result{}, err
		}
		if version != c.Version {
			return Result{}, access.ErrStale
		}
		err = tx.QueryRow(ctx, `INSERT INTO invoices(office_id,project_id,invoice_number,amount,billing_recipient,notes)
   VALUES($1,$2,upper($3),$4::text::numeric,$5,NULLIF($6,'')) RETURNING id::text,version`,
			c.OfficeID, c.ID, c.InvoiceNumber, c.Amount, c.Recipient, c.Notes).Scan(&result.ID, &result.Version)
		return result, err
	}
	// Lock in project, invoice order. Then compute the balance in a fresh
	// statement, seeing any payment which committed while this writer waited.
	var project string
	err := tx.QueryRow(ctx, `SELECT p.id::text FROM projects p JOIN invoices i ON i.project_id=p.id
  WHERE p.office_id=$1 AND i.office_id=$1 AND i.id=$2 AND p.archived_at IS NULL
  FOR UPDATE OF p`, c.OfficeID, c.ID).Scan(&project)
	if err != nil {
		return Result{}, err
	}
	var status string
	err = tx.QueryRow(ctx, `SELECT id::text,version,status FROM invoices WHERE office_id=$1 AND id=$2 AND project_id=$3 FOR UPDATE`,
		c.OfficeID, c.ID, project).Scan(&result.ID, &result.Version, &status)
	if err != nil {
		return Result{}, err
	}
	if result.Version != c.Version {
		return Result{}, access.ErrStale
	}
	if status == "void" || (c.Action == "invoice.send" && status != "draft") || (strings.HasPrefix(c.Action, "payment.") && status != "sent") {
		return Result{}, access.ErrConflict
	}
	switch c.Action {
	case "invoice.send":
		_, err = tx.Exec(ctx, `UPDATE invoices SET status='sent',issued_on=$2::text::date,due_on=$3::text::date WHERE id=$1`, c.ID, c.IssuedOn, c.DueOn)
	case "invoice.void":
		var tagID string
		err = tx.QueryRow(ctx, `UPDATE invoices SET status='void',void_reason=$2 WHERE id=$1
   AND NOT EXISTS(SELECT FROM payments WHERE invoice_id=$1 AND reversed_at IS NULL) RETURNING id::text`, c.ID, c.Reason).Scan(&tagID)
	case "payment.record":
		err = tx.QueryRow(ctx, `INSERT INTO payments(invoice_id,amount,paid_on,reference,recorded_by)
   SELECT id,$2::text::numeric,$3::text::date,$4,$5 FROM invoice_balances
   WHERE id=$1 AND balance >= $2::text::numeric RETURNING id::text`,
			c.ID, c.Amount, c.PaidOn, c.Reference, c.Actor).Scan(&result.PaymentID)
	case "payment.reverse":
		err = tx.QueryRow(ctx, `UPDATE payments SET reversed_at=statement_timestamp(),reversed_by=$3,reversal_reason=$4
   WHERE invoice_id=$1 AND id=$2 AND reversed_at IS NULL RETURNING id::text`,
			c.ID, c.ChildID, c.Actor, c.Reason).Scan(&result.PaymentID)
	}
	if err == pgx.ErrNoRows {
		return Result{}, access.ErrConflict
	}
	if err != nil {
		return Result{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE invoices SET version=version+1 WHERE id=$1 AND version=$2 RETURNING version`, c.ID, c.Version).Scan(&result.Version)
	return result, err
}
