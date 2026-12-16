package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type writer struct {
	Command
	tx          pgx.Tx
	actor       string
	coordinator bool
	facts       map[string]any
}

// Execute commits a single office-scoped change, its audit and its replay
// receipt together. Never retry an ambiguous commit or a cancelled request.
func (s *Store) Execute(ctx context.Context, hash [32]byte, c Command) (Result, error) {
	digest, err := commandDigest(c)
	if err != nil {
		return Result{}, err
	}
	for attempt := 0; ; attempt++ {
		var result Result
		err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			w := writer{Command: c, tx: tx, facts: make(map[string]any)}
			var e error
			result, e = w.execute(ctx, hash, digest)
			return e
		})
		if err == nil {
			return result, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, access.ErrNotFound
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) {
			return Result{}, err
		}
		switch pg.Code {
		case "23505", "22003":
			return Result{}, access.ErrConflict
		case "40001", "40P01":
			if attempt == 2 || ctx.Err() != nil {
				return Result{}, err
			}
		default:
			return Result{}, err
		}
	}
}

func (w *writer) authorize(ctx context.Context, hash [32]byte) (string, error) {
	p, err := postgres.New(w.tx).Current(ctx, hash)
	if err != nil {
		return "", err
	}
	if !p.Allows(w.OfficeID, "dashboard.read") {
		return "", access.ErrForbidden
	}
	w.coordinator = false
	for _, g := range p.Grants {
		if g.OfficeID == w.OfficeID && g.Role == "coordinator" && g.Permission == "dashboard.read" {
			w.coordinator = true
			break
		}
	}
	if !w.coordinator && w.Action != "project.view" && !(w.Action == "task.status" && w.Input.Status == "done") {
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
	if w.Input.OwnerID != "" {
		staff = append(staff, w.Input.OwnerID)
	}
	if w.Input.AssigneeID != "" {
		staff = append(staff, w.Input.AssigneeID)
	}
	for _, a := range w.Input.Assignments {
		staff = append(staff, a.StaffID)
	}
	_, err = w.tx.Exec(ctx, `SELECT s.id FROM staff s JOIN memberships m ON s.id=m.staff_id
		WHERE m.office_id=$1 AND (s.id=ANY($2::text[]::uuid[]) OR s.id IN
		    (SELECT staff_id FROM project_assignments WHERE office_id=$1 AND project_id=NULLIF($3,'')::uuid))
		ORDER BY s.id FOR SHARE OF s`, w.OfficeID, staff, w.ID)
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
	case "project.view", "project.assign", "task.create", "task.edit", "task.status":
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
	case "client.create", "project.create", "lead.create", "lead.convert":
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
	err = w.tx.QueryRow(ctx, `INSERT INTO audit_events(request_id,actor_id,office_id,action,target_kind,target_id,target_version,outcome,change_facts)
		VALUES($1,$2,$3,$4,$5,$6,$7,'success',$8) RETURNING id::text`,
		w.RequestID, w.actor, w.OfficeID, w.Action, kind, r.ID, r.Version, facts).Scan(&event)
	if err != nil {
		return err
	}
	if kind == "project" && w.Action != "project.view" {
		tag, err := w.tx.Exec(ctx, `INSERT INTO project_history(project_id,version,event_id,stage,held,archived)
			SELECT id,version,$3,stage,held_at IS NOT NULL,archived_at IS NOT NULL
			FROM projects WHERE id=$1 AND version=$2`, r.ID, r.Version, event)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("missing project version for history")
		}
	}
	return nil
}
