// Package directory owns client and contact mutations.
package directory

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// Change contains only the directory fields of a validated command.
type Change struct {
	OfficeID, Action, ID, ChildID            string
	Version                                  int64
	Kind, Name, BillingAddress, Email, Phone string
	Primary                                  bool
}

// Result identifies the changed client, including for a contact mutation.
type Result struct {
	ID      string
	Version int64
}

// LockClient keeps an active office client eligible through project creation.
func LockClient(ctx context.Context, tx pgx.Tx, officeID, id string) error {
	tag, err := tx.Exec(ctx, `SELECT 1 FROM clients WHERE office_id=$1 AND id=$2
		AND archived_at IS NULL FOR SHARE`, officeID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return access.ErrNotFound
	}

	return nil
}

// Contacts have no independent version. Lock the office's client first and
// commit every contact change, including promotion, under its version.
func (w Change) Apply(ctx context.Context, tx pgx.Tx, facts map[string]any) (Result, error) {
	if w.Action == "client.create" {
		var result Result
		err := tx.QueryRow(ctx, `INSERT INTO clients(office_id,kind,name,billing_address)
			VALUES($1,$2,$3,NULLIF($4,'')) RETURNING id::text,version`,
			w.OfficeID, w.Kind, w.Name, w.BillingAddress).Scan(&result.ID, &result.Version)
		return result, err
	}
	var version int64
	err := tx.QueryRow(ctx, `SELECT version FROM clients WHERE office_id=$1 AND id=$2
		AND archived_at IS NULL FOR UPDATE`, w.OfficeID, w.ID).Scan(&version)
	if err != nil {
		return Result{}, err
	}
	if version != w.Version {
		return Result{}, access.ErrStale
	}
	if w.Action != "client.edit" && w.Action != "client.archive" {
		if err = w.changeContact(ctx, tx, facts); err != nil {
			return Result{}, err
		}
	}
	err = tx.QueryRow(ctx, `UPDATE clients SET version=version+1,
		kind=CASE WHEN $4='client.edit' THEN $5 ELSE kind END,
		name=CASE WHEN $4='client.edit' THEN $6 ELSE name END,
		billing_address=CASE WHEN $4='client.edit' THEN NULLIF($7,'') ELSE billing_address END,
		archived_at=CASE WHEN $4='client.archive' THEN statement_timestamp() ELSE archived_at END
		WHERE office_id=$1 AND id=$2 AND version=$3 RETURNING version`,
		w.OfficeID, w.ID, w.Version, w.Action, w.Kind, w.Name, w.BillingAddress).Scan(&version)
	return Result{ID: w.ID, Version: version}, err
}

func (w Change) changeContact(ctx context.Context, tx pgx.Tx, facts map[string]any) error {
	if w.Action == "contact.primary" || w.Primary {
		// A missing or retired target rolls the demotion back with the command.
		if _, err := tx.Exec(ctx, `UPDATE contacts SET is_primary=false
			WHERE client_id=$1 AND is_primary AND retired_at IS NULL`, w.ID); err != nil {
			return err
		}
	}
	var id string
	var err error
	switch w.Action {
	case "contact.create":
		err = tx.QueryRow(ctx, `INSERT INTO contacts(client_id,name,email,phone,is_primary)
			VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),$5) RETURNING id::text`,
			w.ID, w.Name, w.Email, w.Phone, w.Primary).Scan(&id)
	case "contact.edit":
		err = tx.QueryRow(ctx, `UPDATE contacts SET name=$3,email=NULLIF($4,''),phone=NULLIF($5,''),is_primary=$6
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`,
			w.ID, w.ChildID, w.Name, w.Email, w.Phone, w.Primary).Scan(&id)
	case "contact.retire":
		err = tx.QueryRow(ctx, `UPDATE contacts SET retired_at=statement_timestamp(),is_primary=false
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`, w.ID, w.ChildID).Scan(&id)
	case "contact.primary":
		err = tx.QueryRow(ctx, `UPDATE contacts SET is_primary=true
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`, w.ID, w.ChildID).Scan(&id)
	default:
		return access.ErrInvalid
	}
	facts["contactId"] = id
	return err
}
