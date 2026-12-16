package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

// The coordinator and office have already been reauthorized under lock.
// Include archived projects here only so restore and receipt replay can
// resolve the same identity. A lifecycle change never resets stage age.
func (w *writer) lifecycle(ctx context.Context, prior Result, replay bool) (Result, error) {
	var current Result
	var held, archived, terminal bool
	err := w.tx.QueryRow(ctx, `SELECT id::text,version,held_at IS NOT NULL,archived_at IS NOT NULL,
		stage IN ('complete','cancelled') FROM projects WHERE office_id=$1 AND id=$2 FOR UPDATE`,
		w.OfficeID, w.ID).Scan(&current.ID, &current.Version, &held, &archived, &terminal)
	if err != nil {
		return Result{}, err
	}
	if replay {
		return prior, nil
	}
	if archived && w.Action != "project.restore" {
		return Result{}, access.ErrNotFound
	}
	if current.Version != w.Version {
		return Result{}, access.ErrStale
	}
	switch w.Action {
	case "project.hold":
		if terminal || held {
			return Result{}, access.ErrConflict
		}
		held = true
	case "project.resume":
		if !held {
			return Result{}, access.ErrConflict
		}
		held = false
	case "project.restore":
		if !archived {
			return Result{}, access.ErrConflict
		}
		archived = false
	case "project.archive":
		if !terminal {
			return Result{}, access.ErrConflict
		}
		if err = w.prepareArchive(ctx); err != nil {
			return Result{}, err
		}
		archived = true
	default:
		return Result{}, access.ErrInvalid
	}
	w.facts["held"], w.facts["archived"] = held, archived
	err = w.tx.QueryRow(ctx, `UPDATE projects SET
		held_at=CASE WHEN $4 THEN statement_timestamp() END,
		hold_reason=CASE WHEN $4 THEN $5::text END,
		archived_at=CASE WHEN $6 THEN statement_timestamp() END,
		version=version+1 WHERE office_id=$1 AND id=$2 AND version=$3 RETURNING version`,
		w.OfficeID, w.ID, w.Version, held, w.Input.Reason, archived).Scan(&current.Version)
	return current, err
}

// Read blockers in a fresh snapshot after obtaining the project lock. One
// settled invoice cannot offset another invoice's outstanding balance.
func (w *writer) prepareArchive(ctx context.Context) error {
	var blocked bool
	err := w.tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM tasks WHERE project_id=$1 AND status IN ('open','in_progress'))
		OR EXISTS(SELECT FROM schedule_events WHERE project_id=$1 AND status IN ('planned','confirmed'))
		OR EXISTS(SELECT FROM invoice_balances WHERE project_id=$1 AND (status='draft' OR balance<>0))`,
		w.ID).Scan(&blocked)
	if err != nil {
		return err
	}
	if blocked {
		return access.ErrConflict
	}
	_, err = w.tx.Exec(ctx, "DELETE FROM recent_projects WHERE office_id=$1 AND project_id=$2", w.OfficeID, w.ID)
	return err
}
