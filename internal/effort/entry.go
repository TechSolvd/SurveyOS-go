// Package effort owns actual time and its immutable corrections.
package effort

import (
	"context"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// Change targets an assigned employee's own work. A replacement identifies
// its original. A void without replacement has no activity.
type Change struct {
	Office, Project, Worker, Original, Reason string
	Activity, Note                            string
	Start, End                                time.Time
	Billable                                  bool
}

// Record runs after the command has locked the staff and project rows. The
// exclusive staff lock serializes overlaps across every office. A failed
// replacement rolls the original void back with the outer transaction.
func Record(ctx context.Context, tx pgx.Tx, c Change) (string, error) {
	if c.Original != "" {
		var active bool
		err := tx.QueryRow(ctx, `SELECT voided_at IS NULL FROM time_entries
            WHERE office_id=$1 AND project_id=$2 AND staff_id=$3 AND id=$4 FOR UPDATE`,
			c.Office, c.Project, c.Worker, c.Original).Scan(&active)
		if err != nil {
			return "", err
		}
		if !active {
			return "", access.ErrConflict
		}
		_, err = tx.Exec(ctx, `UPDATE time_entries SET voided_at=statement_timestamp(),voided_by=staff_id,
            void_reason=$2 WHERE id=$1 AND voided_at IS NULL`, c.Original, c.Reason)
		if err != nil || c.Activity == "" {
			return "", err
		}
	}
	var future, overlap bool
	err := tx.QueryRow(ctx, `SELECT $3::timestamptz>statement_timestamp(), EXISTS(
        SELECT FROM time_entries WHERE staff_id=$1 AND voided_at IS NULL
         AND started_at<$3 AND ended_at>$2)`, c.Worker, c.Start, c.End).Scan(&future, &overlap)
	if err != nil {
		return "", err
	}
	if future {
		return "", access.ErrInvalid
	}
	if overlap {
		return "", access.ErrConflict
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO time_entries
        (office_id,project_id,staff_id,activity,started_at,ended_at,billable,note,replaces_id)
        VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,'')::uuid)
        RETURNING id::text`, c.Office, c.Project, c.Worker, c.Activity, c.Start, c.End, c.Billable, c.Note, c.Original).Scan(&id)
	return id, err
}
