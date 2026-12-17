package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/TechSolvd/SurveyOS-go/internal/support"
	"github.com/jackc/pgx/v5"
)

type SaveProduction func(context.Context, pgx.Tx, string, production.Record) (string, error)

type writer struct {
	recordEffort   RecordEffort
	saveProduction SaveProduction
	Command
	convert      ConvertLead
	tx           pgx.Tx
	actor        string
	coordinator  bool
	facts        map[string]any
	decisionTime *time.Time
	lockedCrew   []string
	issueOwner   string
}

// Apply validates and runs one authorized office mutation on the caller's
// transaction. The caller supplies the cross-owner conversion policy.
func Apply(ctx context.Context, tx pgx.Tx, hash [32]byte, c Command, convert ConvertLead, recordEffort RecordEffort, saveProduction SaveProduction) (Result, error) {
	digest, err := commandDigest(c)
	if err != nil {
		return Result{}, err
	}
	w := writer{Command: c, tx: tx, facts: make(map[string]any), convert: convert, recordEffort: recordEffort, saveProduction: saveProduction}
	return w.execute(ctx, hash, digest)
}

func (w *writer) authorize(ctx context.Context, hash [32]byte) (string, error) {
	p, err := postgres.New(w.tx).Current(ctx, hash)
	if err != nil {
		return "", err
	}
	if billing.Action(w.Action) {
		if !p.Allows(w.OfficeID, "billing.read") {
			return "", access.ErrForbidden
		}
		return p.StaffID, nil
	}
	if !p.Allows(w.OfficeID, "dashboard.read") {
		return "", access.ErrForbidden
	}
	w.coordinator = false
	if timeAction(w.Action) {
		// Even a coordinator needs an employee grant and current assignment
		// to log their own effort. Never allow recording another person's time.
		for _, g := range p.Grants {
			if g.OfficeID == w.OfficeID && g.Role == "employee" && g.Permission == "dashboard.read" {
				return p.StaffID, nil
			}
		}
		return "", access.ErrForbidden
	}
	for _, g := range p.Grants {
		if g.OfficeID == w.OfficeID && g.Role == "coordinator" && g.Permission == "dashboard.read" {
			w.coordinator = true
			break
		}
	}
	if !w.coordinator && w.Action != "issue.create" && w.Action != "project.view" && !(w.Action == "task.status" && w.Input.Status == "done") {
		return "", access.ErrForbidden
	}
	return p.StaffID, nil
}

// Authorization reads share the office and staff locks with other commands.
// Revocation takes exclusive locks in the same order. Existing and incoming
// assignees participate, and a changed project version rejects stale edits.
func (w *writer) lock(ctx context.Context, hash [32]byte) error {
	actor, err := w.authorize(ctx, hash)
	if err != nil {
		return err
	}
	lock := sha256.Sum256([]byte(actor + "|" + w.Action + "|" + w.Key))
	if _, err = w.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(binary.BigEndian.Uint64(lock[:8]))); err != nil {
		return err
	}
	if _, err = w.tx.Exec(ctx, "SELECT 1 FROM offices WHERE id=$1 FOR SHARE", w.OfficeID); err != nil {
		return err
	}
	staff := []string{actor}
	if w.Action == "issue.assign" || w.Action == "issue.status" {
		w.issueOwner, err = support.Owner(ctx, w.tx, w.OfficeID, w.ID)
		if err != nil {
			return err
		}
		if w.issueOwner != "" {
			staff = append(staff, w.issueOwner)
		}
	}
	if w.Input.OwnerID != "" {
		staff = append(staff, w.Input.OwnerID)
	}
	if w.Input.AssigneeID != "" {
		staff = append(staff, w.Input.AssigneeID)
	}
	for _, a := range w.Input.Assignments {
		staff = append(staff, a.StaffID)
	}
	switch w.Action {
	case "visit.create", "visit.edit", "visit.status":
		rows, queryErr := w.tx.Query(ctx, `SELECT s.id::text FROM staff s JOIN memberships m ON s.id=m.staff_id
          WHERE m.office_id=$1 AND (s.id=ANY($2::text[]::uuid[]) OR s.id IN
            (SELECT a.staff_id FROM event_assignments a JOIN schedule_events e ON e.id=a.event_id
             JOIN projects p ON p.id=e.project_id
             WHERE p.office_id=$1 AND p.id=$3 AND e.id=NULLIF($4,'')::uuid))
          ORDER BY s.id FOR UPDATE OF s`, w.OfficeID, append(staff, w.Input.StaffIDs...), w.ID, w.ChildID)
		if queryErr != nil {
			return queryErr
		}
		w.lockedCrew, err = pgx.CollectRows(rows, pgx.RowTo[string])
	case "time.create", "time.correct", "time.void":
		_, err = w.tx.Exec(ctx, "SELECT id FROM staff WHERE id=$1 FOR UPDATE", actor)
	default:
		_, err = w.tx.Exec(ctx, `SELECT s.id FROM staff s JOIN memberships m ON s.id=m.staff_id
		WHERE m.office_id=$1 AND (s.id=ANY($2::text[]::uuid[]) OR s.id IN
		    (SELECT staff_id FROM project_assignments WHERE office_id=$1 AND project_id=NULLIF($3,'')::uuid))
		ORDER BY s.id FOR SHARE OF s`, w.OfficeID, staff, w.ID)
	}
	if err != nil {
		return err
	}
	if _, err = w.tx.Exec(ctx, "SELECT 1 FROM sessions WHERE token_hash=$1 FOR SHARE", hash[:]); err != nil {
		return err
	}
	w.actor, err = w.authorize(ctx, hash)
	if err != nil {
		return err
	}
	if w.actor != actor {
		return access.ErrRejected
	}
	return nil
}

func (w *writer) replay(ctx context.Context, digest [32]byte) (Result, bool, error) {
	args := []any{w.actor, w.Action, w.Key}
	_, err := w.tx.Exec(ctx, `DELETE FROM command_receipts WHERE staff_id=$1 AND operation=$2
		AND request_key=$3 AND expires_at<=statement_timestamp()`, args...)
	if err != nil {
		return Result{}, false, err
	}
	var prior []byte
	var r Result
	err = w.tx.QueryRow(ctx, `SELECT request_hash,resource_id::text,result_version FROM command_receipts
		WHERE staff_id=$1 AND operation=$2 AND request_key=$3`, args...).Scan(&prior, &r.ID, &r.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	if !bytes.Equal(digest[:], prior) {
		return Result{}, false, access.ErrConflict
	}
	return r, true, nil
}

func (w *writer) execute(ctx context.Context, hash, digest [32]byte) (Result, error) {
	if err := w.lock(ctx, hash); err != nil {
		return Result{}, err
	}
	r, replay, err := w.replay(ctx, digest)
	if err != nil {
		return Result{}, err
	}

	// On replay, recheck project and employee task scope before disclosing
	// the original result. Replaying never reapplies the old precondition.
	switch w.Action {
	case "issue.create", "issue.assign", "issue.status":
		r, err = w.changeIssue(ctx, r, replay)
		if replay {
			return r, err
		}
	case "project.hold", "project.resume", "project.archive", "project.restore":
		r, err = w.lifecycle(ctx, r, replay)
		if replay {
			return r, err
		}
	case "time.create", "time.correct", "time.void", "project.points", "project.view", "project.assign", "task.create", "task.edit", "task.status",
		"visit.create", "visit.edit", "visit.status", "project.production", "project.stage", "proposal.draft", "proposal.send", "proposal.decide":
		if replay {
			_, err = w.lockProject(ctx, true)
			return r, err
		}
		r, err = w.changeProject(ctx)
	default:
		if replay {
			return r, nil
		}
		switch w.Action {
		case "invoice.create", "invoice.send", "invoice.void", "payment.record", "payment.reverse":
			r, err = w.changeInvoice(ctx)
		case "project.create":
			if err = w.lockClient(ctx, w.Input.ClientID); err != nil {
				return Result{}, err
			}
			r, err = w.createProject(ctx, "")
		case "lead.create", "lead.edit", "lead.followup", "lead.status", "lead.archive", "lead.convert":
			r, err = w.changeLead(ctx)
		default:
			r, err = w.changeClient(ctx)
		}
	}
	if err != nil {
		return Result{}, err
	}
	return r, w.record(ctx, r, digest)
}

func (w *writer) record(ctx context.Context, r Result, digest [32]byte) error {
	kind := "project"
	switch w.Action {
	case "invoice.create", "invoice.send", "invoice.void", "payment.record", "payment.reverse":
		kind = "invoice"
	case "issue.create", "issue.assign", "issue.status":
		kind = "issue"
	case "client.create", "client.edit", "client.archive", "contact.create", "contact.edit", "contact.primary", "contact.retire":
		kind = "client"
	case "lead.create", "lead.edit", "lead.followup", "lead.status", "lead.archive", "lead.convert":
		kind = "lead"
	}
	// Conversion has already audited each root. Only the owning command
	// receives a receipt, referring to the resulting project.
	if w.Action != "lead.convert" {
		if err := w.audit(ctx, kind, r); err != nil {
			return err
		}
	}
	status := 200
	switch w.Action {
	case "issue.create", "client.create", "project.create", "lead.create", "lead.convert", "invoice.create", "payment.record":
		status = 201
	}
	_, err := w.tx.Exec(ctx, `INSERT INTO command_receipts(staff_id,operation,request_key,request_hash,resource_id,result_version,status_code)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, w.actor, w.Action, w.Key, digest[:], r.ID, r.Version, status)
	return err
}

func (w *writer) audit(ctx context.Context, kind string, r Result) error {
	facts, err := json.Marshal(w.facts)
	if err != nil {
		return err
	}
	var event string
	err = w.tx.QueryRow(ctx, `INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,target_id,target_version,outcome,change_facts,occurred_at)
        VALUES($1,$2,$3,$4,$5,$6,$7,'success',$8,COALESCE($9::timestamptz,statement_timestamp())) RETURNING id::text`,
		w.RequestID, w.actor, w.OfficeID, w.Action, kind, r.ID, r.Version, facts, w.decisionTime).Scan(&event)
	if err != nil {
		return err
	}
	if kind == "issue" {
		return support.Record(ctx, w.tx, r.ID, r.Version, event)
	}
	if kind == "project" && w.Action != "project.view" {
		// Keep employee correction notes only on the private time entry.
		var reason string
		switch w.Action {
		case "project.stage", "project.hold", "project.restore":
			reason = w.Input.Reason
		}
		tag, err := w.tx.Exec(ctx, `INSERT INTO project_history(project_id,version,event_id,stage,held,archived,reason)
            SELECT id,version,$3,stage,held_at IS NOT NULL,archived_at IS NOT NULL,NULLIF($4,'')
			FROM projects WHERE id=$1 AND version=$2`, r.ID, r.Version, event, reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("missing project version for history")
		}
	}
	return nil
}
