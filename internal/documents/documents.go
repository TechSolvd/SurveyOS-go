// Package documents manages project-scoped, immutable private file versions.
package documents

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	Pool *pgxpool.Pool
	Open func(context.Context, string) (storage.Store, error)
}

type Query struct {
	OfficeID, ProjectID, Category, DocumentID, VersionID string
	Title, Filename, RequestID, Key                      string
	Expected                                             int64
}
type Version struct {
	ID           string    `json:"id"`
	DocumentID   string    `json:"documentId"`
	Title        string    `json:"title"`
	Filename     string    `json:"filename"`
	Category     string    `json:"category"`
	State        string    `json:"state"`
	Number       int64     `json:"number"`
	Size         int64     `json:"size"`
	CurrentReady bool      `json:"currentReady"`
	Retired      bool      `json:"retired"`
	CreatedAt    time.Time `json:"createdAt"`
}
type Result struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type scope struct {
	tx      pgx.Tx
	actor   string
	version int64
	closed  bool
}

// grant returns whether the caller also needs a current assignment. Combine
// permissions only within the requested office, separately for each category.
func grant(p access.Principal, office, category string, retire bool) (bool, error) {
	employee := false
	for _, g := range p.Grants {
		if g.OfficeID != office {
			continue
		}
		switch {
		case g.Role == "billing" && g.Permission == "billing.read" && category == "billing":
			return false, nil
		case g.Role == "coordinator" && g.Permission == "dashboard.read" && (category == "operational" || category == "proposal"):
			return false, nil
		case g.Role == "employee" && g.Permission == "dashboard.read" && category == "operational" && !retire:
			employee = true
		}
	}
	if employee {
		return true, nil
	}
	return false, access.ErrForbidden
}

func (q Query) authorize(ctx context.Context, tx pgx.Tx, hash [32]byte, action string) (scope, error) {
	directory := postgres.New(tx)
	p, err := directory.Current(ctx, hash)
	if err != nil {
		return scope{}, err
	}
	if _, err = grant(p, q.OfficeID, q.Category, action == retire); err != nil {
		return scope{}, err
	}
	if action != "" {
		lock := sha256.Sum256([]byte(p.StaffID + "|" + action + "|" + q.Key))
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(binary.BigEndian.Uint64(lock[:8]))); err != nil {
			return scope{}, err
		}
	}
	if _, err = tx.Exec(ctx, "SELECT 1 FROM offices WHERE id=$1 FOR SHARE", q.OfficeID); err != nil {
		return scope{}, err
	}
	if _, err = tx.Exec(ctx, "SELECT 1 FROM staff WHERE id=$1 FOR SHARE", p.StaffID); err != nil {
		return scope{}, err
	}
	actor, err := sqlcgen.New(tx).LockActorSession(ctx, hash[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return scope{}, access.ErrRejected
	}
	if err != nil {
		return scope{}, err
	}
	if actor != p.StaffID {
		return scope{}, access.ErrRejected
	}
	sc := scope{tx: tx, actor: actor}
	lock := " FOR SHARE"
	if action != "" {
		lock = " FOR UPDATE"
	}
	err = tx.QueryRow(ctx, `SELECT version,held_at IS NOT NULL OR stage IN ('complete','cancelled')
 FROM projects WHERE office_id=$1 AND id=$2 AND archived_at IS NULL`+lock, q.OfficeID, q.ProjectID).Scan(&sc.version, &sc.closed)
	if err != nil {
		return scope{}, err
	}
	// Fresh statements after waiting on the project and revocation locks.
	p, err = directory.Current(ctx, hash)
	if err != nil {
		return scope{}, err
	}
	assigned, err := grant(p, q.OfficeID, q.Category, action == retire)
	if err != nil {
		return scope{}, err
	}
	if assigned {
		tag, err := tx.Exec(ctx, "SELECT 1 FROM project_assignments WHERE office_id=$1 AND project_id=$2 AND staff_id=$3", q.OfficeID, q.ProjectID, actor)
		if err != nil {
			return scope{}, err
		}
		if tag.RowsAffected() == 0 {
			return scope{}, access.ErrNotFound
		}
	}
	return sc, nil
}

// All callbacks contain only local database work. Never retry remote I/O
// or an ambiguous commit. Reauthorize on every attempt.
func (s *Store) scoped(ctx context.Context, hash [32]byte, q Query, action string, fn func(scope) error) error {
	for attempt := 0; ; attempt++ {
		err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			sc, err := q.authorize(ctx, tx, hash, action)
			if err != nil {
				return err
			}
			return fn(sc)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return access.ErrNotFound
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) {
			return err
		}
		if pg.ConstraintName == "evidence_requires_ready" || pg.ConstraintName == "recording_requires_ready" {
			return access.ErrConflict
		}
		if attempt == 2 || ctx.Err() != nil || (pg.Code != "40001" && pg.Code != "40P01") {
			return err
		}
	}
}

// LockVersion serializes scan completion with replacement and retirement.
// The caller must still check the exact version, digest and quarantine state.
func LockVersion(ctx context.Context, tx pgx.Tx, versionID string) error {
	var id string
	return tx.QueryRow(ctx, `SELECT d.id::text FROM documents d JOIN pending_document_scans v ON d.id=v.document_id
 WHERE v.id=$1 FOR UPDATE OF d`, versionID).Scan(&id)
}

// TransferActor checks the current grant and assignment before allocating
// buffers. The actual command and delivery authorization recheck this scope.
func (s *Store) TransferActor(ctx context.Context, hash [32]byte, q Query) (string, error) {
	var actor string
	err := s.scoped(ctx, hash, q, "", func(sc scope) error { actor = sc.actor; return nil })
	return actor, err
}
