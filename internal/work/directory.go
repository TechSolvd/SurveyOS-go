package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

// Contacts have no independent version. Lock the office's client first and
// commit every contact change, including promotion, under its version.
func (w *writer) changeClient(ctx context.Context) (Result, error) {
	in := w.Input
	if w.Action == "client.create" {
		var result Result
		err := w.tx.QueryRow(ctx, `INSERT INTO clients(office_id,kind,name,billing_address)
			VALUES($1,$2,$3,NULLIF($4,'')) RETURNING id::text,version`,
			w.OfficeID, in.Kind, in.Name, in.BillingAddress).Scan(&result.ID, &result.Version)
		return result, err
	}
	var version int64
	err := w.tx.QueryRow(ctx, `SELECT version FROM clients WHERE office_id=$1 AND id=$2
		AND archived_at IS NULL FOR UPDATE`, w.OfficeID, w.ID).Scan(&version)
	if err != nil {
		return Result{}, err
	}
	if version != w.Version {
		return Result{}, access.ErrStale
	}
	if w.Action != "client.edit" && w.Action != "client.archive" {
		if err = w.changeContact(ctx); err != nil {
			return Result{}, err
		}
	}
	err = w.tx.QueryRow(ctx, `UPDATE clients SET version=version+1,
		kind=CASE WHEN $4='client.edit' THEN $5 ELSE kind END,
		name=CASE WHEN $4='client.edit' THEN $6 ELSE name END,
		billing_address=CASE WHEN $4='client.edit' THEN NULLIF($7,'') ELSE billing_address END,
		archived_at=CASE WHEN $4='client.archive' THEN statement_timestamp() ELSE archived_at END
		WHERE office_id=$1 AND id=$2 AND version=$3 RETURNING version`,
		w.OfficeID, w.ID, w.Version, w.Action, in.Kind, in.Name, in.BillingAddress).Scan(&version)
	return Result{ID: w.ID, Version: version}, err
}

func (w *writer) changeContact(ctx context.Context) error {
	in := w.Input
	if w.Action == "contact.primary" || in.Primary {
		// A missing or retired target rolls the demotion back with the command.
		if _, err := w.tx.Exec(ctx, `UPDATE contacts SET is_primary=false
			WHERE client_id=$1 AND is_primary AND retired_at IS NULL`, w.ID); err != nil {
			return err
		}
	}
	var id string
	var err error
	switch w.Action {
	case "contact.create":
		err = w.tx.QueryRow(ctx, `INSERT INTO contacts(client_id,name,email,phone,is_primary)
			VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),$5) RETURNING id::text`,
			w.ID, in.Name, in.Email, in.Phone, in.Primary).Scan(&id)
	case "contact.edit":
		err = w.tx.QueryRow(ctx, `UPDATE contacts SET name=$3,email=NULLIF($4,''),phone=NULLIF($5,''),is_primary=$6
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`,
			w.ID, w.ChildID, in.Name, in.Email, in.Phone, in.Primary).Scan(&id)
	case "contact.retire":
		err = w.tx.QueryRow(ctx, `UPDATE contacts SET retired_at=statement_timestamp(),is_primary=false
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`, w.ID, w.ChildID).Scan(&id)
	case "contact.primary":
		err = w.tx.QueryRow(ctx, `UPDATE contacts SET is_primary=true
			WHERE client_id=$1 AND id=$2 AND retired_at IS NULL RETURNING id::text`, w.ID, w.ChildID).Scan(&id)
	default:
		return access.ErrInvalid
	}
	w.facts["contactId"] = id
	return err
}
