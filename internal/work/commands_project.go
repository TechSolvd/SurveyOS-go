package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// The active client has already been locked or created in this transaction.
func (w *writer) createProject(ctx context.Context, leadID string) (Result, error) {
	in := w.Input
	var r Result
	var stage string
	err := w.tx.QueryRow(ctx, `INSERT INTO projects
		(office_id,client_id,job_number,name,service,site_address,county,target_date,estimated_field_minutes,estimated_points,lead_id)
		VALUES($1,$2,allocate_job_number($3),$4,$5,$6,NULLIF($7,''),NULLIF($8,'')::date,$9,$10,NULLIF($11,'')::uuid)
		RETURNING id::text,version,stage`, w.OfficeID, in.ClientID, in.Proposal, in.Name, in.Service,
		in.SiteAddress, in.County, in.TargetDate, in.EstimatedFieldMinutes, in.EstimatedPoints, leadID).Scan(&r.ID, &r.Version, &stage)
	if err != nil {
		return Result{}, err
	}
	w.facts["stage"] = stage
	if in.Terms != nil {
		if err = w.draftProposal(ctx, r.ID); err != nil {
			return Result{}, err
		}
	}
	return r, w.addDuties(ctx, r.ID)
}

func (w *writer) lockProject(ctx context.Context, replay bool) (int64, error) {
	var version int64
	var held, closed bool
	err := w.tx.QueryRow(ctx, `SELECT version,held_at IS NOT NULL,stage IN ('complete','cancelled')
		FROM projects WHERE office_id=$1 AND id=$2 AND archived_at IS NULL FOR UPDATE`, w.OfficeID, w.ID).Scan(&version, &held, &closed)
	if err != nil {
		return 0, err
	}
	// Use a fresh snapshot after waiting for any concurrent assignment edit.
	if !w.coordinator {
		var taskID string
		if w.Action == "task.status" {
			taskID = w.ChildID
		}
		tag, err := w.tx.Exec(ctx, `SELECT 1 FROM project_assignments a
			WHERE a.office_id=$1 AND a.project_id=$2 AND a.staff_id=$3
			AND ($4='' OR EXISTS (SELECT FROM tasks t WHERE t.office_id=a.office_id
			    AND t.project_id=a.project_id AND t.id=NULLIF($4,'')::uuid AND t.assignee_id=a.staff_id))`,
			w.OfficeID, w.ID, w.actor, taskID)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			return 0, access.ErrNotFound
		}
	}
	if !replay && w.Action != "project.view" {
		if version != w.Version {
			return 0, access.ErrStale
		}
		cancelling := ((w.Action == "visit.status" || w.Action == "task.status") && w.Input.Status == "cancelled") ||
			(w.Action == "project.stage" && w.Input.Stage == "cancelled")
		// A correction reconciles existing time without reopening production.
		correcting := w.Action == "time.correct" || w.Action == "time.void"
		if !correcting && (closed || (held && !cancelling)) {
			return 0, access.ErrConflict
		}
	}
	return version, nil
}

func (w *writer) changeProject(ctx context.Context) (Result, error) {
	version, err := w.lockProject(ctx, false)
	if err != nil {
		return Result{}, err
	}
	switch w.Action {
	case "project.view":
		_, err = w.tx.Exec(ctx, `INSERT INTO recent_projects(office_id,staff_id,project_id) VALUES($1,$2,$3)
			ON CONFLICT (staff_id,project_id) DO UPDATE SET viewed_at=EXCLUDED.viewed_at`, w.OfficeID, w.actor, w.ID)
		return Result{ID: w.ID, Version: version}, err
	case "visit.create", "visit.edit", "visit.status":
		err = w.changeVisit(ctx)
	case "time.create", "time.correct", "time.void":
		err = w.changeTime(ctx)
	case "project.points":
		_, err = w.tx.Exec(ctx, `UPDATE projects SET collected_points=$3 WHERE office_id=$1 AND id=$2`, w.OfficeID, w.ID, *w.Input.CollectedPoints)
		w.facts["collectedPoints"] = *w.Input.CollectedPoints
	case "project.production":
		var active bool
		err = w.tx.QueryRow(ctx, "SELECT stage<>'quote' FROM projects WHERE office_id=$1 AND id=$2", w.OfficeID, w.ID).Scan(&active)
		if err != nil {
			return Result{}, err
		}
		if !active {
			return Result{}, access.ErrConflict
		}
		r := *w.Input.Record
		w.facts["recordType"] = r.RecordType
		w.facts["recordId"], err = w.saveProduction(ctx, w.tx, w.ID, r)
		if r.RecordType == "link" {
			w.facts["recordingId"] = r.RecordingID
		}
	case "project.stage":
		err = w.transition(ctx)
	case "proposal.draft":
		err = w.draftProposal(ctx, w.ID)
	case "proposal.send":
		err = w.sendProposal(ctx)
	case "proposal.decide":
		err = w.decideProposal(ctx)
	case "project.assign":
		err = w.replaceDuties(ctx)
	default:
		err = w.changeTask(ctx)
	}
	if err != nil {
		return Result{}, err
	}
	err = w.tx.QueryRow(ctx, `UPDATE projects SET version=version+1 WHERE office_id=$1 AND id=$2 AND version=$3
		RETURNING version`, w.OfficeID, w.ID, w.Version).Scan(&version)
	return Result{ID: w.ID, Version: version}, err
}

func (w *writer) addDuties(ctx context.Context, id string) error {
	assignments := w.Input.Assignments
	w.facts["assignments"] = assignments
	if len(assignments) == 0 {
		return nil
	}
	staff, duties := make([]string, len(assignments)), make([]string, len(assignments))
	for i, a := range assignments {
		staff[i], duties[i] = a.StaffID, a.Duty
	}
	tag, err := w.tx.Exec(ctx, `INSERT INTO project_assignments(office_id,project_id,staff_id,duty)
		SELECT $1,$2,a.staff_id,a.duty FROM unnest($3::text[]::uuid[],$4::text[]) AS a(staff_id,duty)
		WHERE EXISTS (SELECT FROM employee_scope e WHERE e.staff_id=a.staff_id AND e.office_id=$1
		AND e.role_code='employee' AND e.permission_code='dashboard.read')`, w.OfficeID, id, staff, duties)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(assignments)) {
		return access.ErrNotFound
	}
	return nil
}

func (w *writer) replaceDuties(ctx context.Context) error {
	rows, err := w.tx.Query(ctx, `DELETE FROM project_assignments WHERE office_id=$1 AND project_id=$2
		RETURNING staff_id::text,duty`, w.OfficeID, w.ID)
	if err != nil {
		return err
	}
	before, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Assignment])
	if err != nil {
		return err
	}
	w.facts["previousAssignments"] = before
	if err = w.addDuties(ctx, w.ID); err != nil {
		return err
	}

	// A remaining duty preserves open tasks and recents. Completed and
	// cancelled allocations always remain in history.
	rows, err = w.tx.Query(ctx, `UPDATE tasks t SET assignee_id=NULL,version=version+1
		WHERE office_id=$1 AND project_id=$2 AND assignee_id IS NOT NULL AND status IN ('open','in_progress')
		AND NOT EXISTS (SELECT FROM project_assignments a WHERE a.project_id=t.project_id AND a.staff_id=t.assignee_id)
		RETURNING id::text`, w.OfficeID, w.ID)
	if err != nil {
		return err
	}
	unassigned, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	w.facts["unassignedTasks"] = unassigned
	prior := make([]string, len(before))
	for i, a := range before {
		prior[i] = a.StaffID
	}
	_, err = w.tx.Exec(ctx, `DELETE FROM recent_projects r WHERE office_id=$1 AND project_id=$2
		AND staff_id=ANY($3::text[]::uuid[]) AND NOT EXISTS
		(SELECT FROM project_assignments a WHERE a.project_id=r.project_id AND a.staff_id=r.staff_id)
        AND NOT EXISTS (SELECT FROM employee_scope e WHERE e.office_id=r.office_id AND e.staff_id=r.staff_id
            AND e.role_code='coordinator' AND e.permission_code='dashboard.read')`,
		w.OfficeID, w.ID, prior)
	return err
}

func (w *writer) changeTask(ctx context.Context) error {
	in := w.Input
	if in.AssigneeID != "" {
		tag, err := w.tx.Exec(ctx, `SELECT 1 FROM project_assignments a JOIN employee_scope e
			ON e.staff_id=a.staff_id AND e.office_id=a.office_id
			WHERE a.office_id=$1 AND a.project_id=$2 AND a.staff_id=$3
			AND e.role_code='employee' AND e.permission_code='dashboard.read'`, w.OfficeID, w.ID, in.AssigneeID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return access.ErrNotFound
		}
	}
	if w.Action == "task.create" {
		var id string
		err := w.tx.QueryRow(ctx, `INSERT INTO tasks(office_id,project_id,title,assignee_id,due_at)
			VALUES($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::timestamptz) RETURNING id::text`,
			w.OfficeID, w.ID, in.Title, in.AssigneeID, in.DueAt).Scan(&id)
		w.facts["taskId"], w.facts["status"], w.facts["assigneeId"] = id, "open", in.AssigneeID
		return err
	}
	var status string
	var version int64
	err := w.tx.QueryRow(ctx, `SELECT status,version FROM tasks WHERE office_id=$1 AND project_id=$2 AND id=$3 FOR UPDATE`,
		w.OfficeID, w.ID, w.ChildID).Scan(&status, &version)
	if err != nil {
		return err
	}
	if status == "done" || status == "cancelled" || status == in.Status {
		return access.ErrConflict
	}
	w.facts["taskId"], w.facts["previousStatus"] = w.ChildID, status
	if w.Action == "task.status" {
		w.facts["status"] = in.Status
		return w.tx.QueryRow(ctx, `UPDATE tasks SET status=$5,version=version+1
			WHERE office_id=$1 AND project_id=$2 AND id=$3 AND version=$4 RETURNING version`,
			w.OfficeID, w.ID, w.ChildID, version, in.Status).Scan(&version)
	}
	w.facts["assigneeId"] = in.AssigneeID
	return w.tx.QueryRow(ctx, `UPDATE tasks SET title=$5,assignee_id=NULLIF($6,'')::uuid,
		due_at=NULLIF($7,'')::timestamptz, version=version+1
		WHERE office_id=$1 AND project_id=$2 AND id=$3 AND version=$4 RETURNING version`,
		w.OfficeID, w.ID, w.ChildID, version, in.Title, in.AssigneeID, in.DueAt).Scan(&version)
}
