package postgres

import (
	"context"
	"errors"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Sessions combines directory reads with the transactional employee session lifecycle.
type Sessions struct {
	*Store
	pool *pgxpool.Pool
}

// NewSessions uses the same pool for directory reads and transaction boundaries.
func NewSessions(pool *pgxpool.Pool) *Sessions {
	return &Sessions{Store: New(pool), pool: pool}
}

// Open rechecks the verified identity against current access. Grant changes
// and operator actions must lock the same staff row before modifying access.
func (s *Sessions) Open(ctx context.Context, id access.Identity, p access.Principal, digest, previous [32]byte, requestID string) error {
	if !id.MFA || digest == previous || p.StaffID == "" || p.UserID == "" {
		return access.ErrRejected
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `SELECT 1 FROM staff WHERE id=$1::text::uuid FOR SHARE`, p.StaffID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return access.ErrRejected
		}

		// Read after acquiring the lock so a committed revocation wins even
		// when it completed while this login was waiting.
		bindings, err := New(tx).Lookup(ctx, id.Issuer, id.Subject)
		if err != nil {
			return err
		}
		current, err := access.Resolve(id, bindings)
		if err != nil || current.StaffID != p.StaffID || current.UserID != p.UserID {
			return access.ErrRejected
		}

		// The previous browser session can belong to a different employee.
		// Record its owner as the target, without storing a session identifier.
		if _, err = tx.Exec(ctx, `WITH prior AS (
			UPDATE sessions SET revoked_at=statement_timestamp()
			WHERE token_hash=$1 AND revoked_at IS NULL RETURNING staff_id
		)
		INSERT INTO audit_events(request_id,actor_id,action,target_kind,target_id,outcome)
		SELECT $2::text::uuid,$3::text::uuid,'session.rotate','staff',staff_id,'success' FROM prior`,
			previous[:], requestID, current.StaffID); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `INSERT INTO sessions
			(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
			SELECT DISTINCT $1::bytea,identity_id,staff_id,staff_version,
				statement_timestamp(),statement_timestamp(),statement_timestamp()+interval '8 hours'
			FROM employee_scope
			WHERE issuer=$2 AND subject=$3 AND staff_id=$4::text::uuid AND user_id=$5::text::uuid`,
			digest[:], id.Issuer, id.Subject, current.StaffID, current.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return access.ErrRejected
		}
		return sessionAudit(ctx, tx, requestID, current.StaffID, "session.open")
	})
}

// Current validates the previous idle deadline under a row lock. Never
// extend revoked, expired or unauthorized sessions by touching them first.
func (s *Sessions) Current(ctx context.Context, digest [32]byte) (access.Principal, error) {
	var p access.Principal
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `SELECT 1 FROM sessions WHERE token_hash=$1 AND revoked_at IS NULL FOR UPDATE`, digest[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return access.ErrRejected
		}
		p, err = New(tx).Current(ctx, digest)
		if err != nil {
			return err
		}
		// Record arrival time, not the time spent waiting for the lock.
		// A concurrent request may have already recorded a later arrival.
		_, err = tx.Exec(ctx, `UPDATE sessions SET last_used_at=GREATEST(last_used_at,transaction_timestamp())
			WHERE token_hash=$1`, digest[:])
		return err
	})
	if err != nil {
		return access.Principal{}, err
	}
	return p, nil
}

// Revoke terminates a session once. Repeating a logout has no further effect.
func (s *Sessions) Revoke(ctx context.Context, digest [32]byte, requestID string) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Match the grant writer's staff-before-session order. The audit
		// foreign key also needs the staff row.
		_, err := tx.Exec(ctx, `SELECT 1 FROM staff s JOIN sessions t ON t.staff_id=s.id
			WHERE t.token_hash=$1 AND t.revoked_at IS NULL FOR SHARE OF s`, digest[:])
		if err != nil {
			return err
		}
		var actor string
		err = tx.QueryRow(ctx, `UPDATE sessions SET revoked_at=statement_timestamp()
			WHERE token_hash=$1 AND revoked_at IS NULL RETURNING staff_id::text`, digest[:]).Scan(&actor)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return sessionAudit(ctx, tx, requestID, actor, "session.revoke")
	})
}

func sessionAudit(ctx context.Context, tx pgx.Tx, requestID, actor, action string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(request_id,actor_id,action,target_kind,target_id,outcome)
		VALUES ($1::text::uuid,$2::text::uuid,$3,'staff',$2::text::uuid,'success')`, requestID, actor, action)
	return err
}
