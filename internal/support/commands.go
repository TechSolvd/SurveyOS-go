// Package support owns office issue reports and their triage history.
package support

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

type Change struct {
	Office, Actor, Action, ID, ProjectID          string
	Version                                       int64
	Coordinator                                   bool
	Kind, Module, Priority, Title, Description    string
	Reproduction, Expected, Actual                string
	AssigneeID, PriorAssignee, Status, Resolution string
}

type Result struct {
	ID      string
	Version int64
	Facts   map[string]any
}

// Discover the old owner before locking participating staff. The write
// compares the owner again under the issue lock.
func Owner(ctx context.Context, tx pgx.Tx, office, id string) (string, error) {
	var prior string
	err := tx.QueryRow(ctx, `SELECT coalesce(assignee_id::text,'') FROM issues WHERE office_id=$1 AND id=$2`, office, id).Scan(&prior)
	return prior, err
}

// A historical issue or receipt never grants project access. Recheck
// assignment in a fresh statement after any concurrent project edit.
func (c Change) checkProject(ctx context.Context, tx pgx.Tx) error {
	if c.ProjectID == "" {
		return nil
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM projects WHERE office_id=$1 AND id=$2 AND (archived_at IS NULL OR $3) FOR SHARE`, c.Office, c.ProjectID, c.Coordinator && c.Action != "issue.create")
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return access.ErrNotFound
	}
	if !c.Coordinator {
		tag, err = tx.Exec(ctx, `SELECT 1 FROM project_assignments WHERE office_id=$1 AND project_id=$2 AND staff_id=$3`, c.Office, c.ProjectID, c.Actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return access.ErrNotFound
		}
	}
	return nil
}

func (c Change) Apply(ctx context.Context, tx pgx.Tx, replayID string) (Result, error) {
	if c.Action != "issue.create" && !c.Coordinator {
		return Result{}, access.ErrForbidden
	}
	if replayID != "" || c.Action != "issue.create" {
		id := c.ID
		if replayID != "" {
			id = replayID
		}
		err := tx.QueryRow(ctx, `SELECT coalesce(project_id::text,'') FROM issues
			WHERE office_id=$1 AND id=$2 AND ($3 OR reported_by=$4)`, c.Office, id, c.Coordinator, c.Actor).Scan(&c.ProjectID)
		if err != nil {
			return Result{}, err
		}
	}
	if err := c.checkProject(ctx, tx); err != nil {
		return Result{}, err
	}
	if replayID != "" {
		return Result{}, nil
	}
	if c.Action == "issue.create" {
		r := Result{Facts: map[string]any{"status": "open"}}
		err := tx.QueryRow(ctx, `INSERT INTO issues(office_id,project_id,reported_by,module,kind,priority,title,description,reproduction,expected,actual)
			VALUES($1,NULLIF($2,'')::uuid,$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''))
			RETURNING id::text,version`, c.Office, c.ProjectID, c.Actor, c.Module, c.Kind, c.Priority, c.Title, c.Description, c.Reproduction, c.Expected, c.Actual).Scan(&r.ID, &r.Version)
		return r, err
	}
	return c.triage(ctx, tx)
}

func (c Change) triage(ctx context.Context, tx pgx.Tx) (Result, error) {
	var status, owner string
	var version int64
	err := tx.QueryRow(ctx, `SELECT status,coalesce(assignee_id::text,''),version FROM issues
		WHERE office_id=$1 AND id=$2 FOR UPDATE`, c.Office, c.ID).Scan(&status, &owner, &version)
	if err != nil {
		return Result{}, err
	}
	if version != c.Version || owner != c.PriorAssignee {
		return Result{}, access.ErrStale
	}
	if status == "closed" {
		return Result{}, access.ErrConflict
	}
	r := Result{ID: c.ID, Facts: map[string]any{"previousStatus": status}}
	switch c.Action {
	case "issue.assign":
		if owner == c.AssigneeID {
			return Result{}, access.ErrConflict
		}
		r.Facts["previousAssigneeId"], r.Facts["assigneeId"] = owner, c.AssigneeID
		owner = c.AssigneeID
	case "issue.status":
		if owner == "" || !transition(status, c.Status) {
			return Result{}, access.ErrConflict
		}
		status = c.Status
	default:
		return Result{}, access.ErrInvalid
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM employee_scope e WHERE e.office_id=$1 AND e.staff_id=$2
		AND e.role_code='employee' AND e.permission_code='dashboard.read'
		AND ($3='' OR EXISTS(SELECT FROM project_assignments a WHERE a.office_id=e.office_id
			AND a.project_id=NULLIF($3,'')::uuid AND a.staff_id=e.staff_id))`, c.Office, owner, c.ProjectID)
	if err != nil {
		return Result{}, err
	}
	if tag.RowsAffected() == 0 {
		if c.Action == "issue.assign" {
			return Result{}, access.ErrNotFound
		}
		return Result{}, access.ErrConflict
	}
	r.Facts["status"] = status
	err = tx.QueryRow(ctx, `UPDATE issues SET assignee_id=$3,status=$4,
		resolution=coalesce(NULLIF($5,''),resolution),version=version+1
		WHERE office_id=$1 AND id=$2 AND version=$6 RETURNING version`, c.Office, c.ID, owner, status, c.Resolution, c.Version).Scan(&r.Version)
	return r, err
}

func transition(from, to string) bool {
	return from == "open" && to == "in_progress" || from == "in_progress" && to == "resolved" || from == "resolved" && to == "closed"
}

// Record the approved business projection alongside the matching audit ID.
// Freeform text is never included in audit change facts.
func Record(ctx context.Context, tx pgx.Tx, id string, version int64, event string) error {
	tag, err := tx.Exec(ctx, `INSERT INTO issue_changes(issue_id,version,event_id,status,assignee_id,resolution)
		SELECT id,version,$3,status,assignee_id,resolution FROM issues WHERE id=$1 AND version=$2`, id, version, event)
	if err == nil && tag.RowsAffected() != 1 {
		return access.ErrConflict
	}
	return err
}
