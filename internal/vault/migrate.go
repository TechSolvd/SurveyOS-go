package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const maxMigrationAttempts = 4 // initial attempt and three retries per version

type migration struct {
	id, source, destination, lease string
	version, key                   string
	size                           int64
	digest                         []byte
	attempts                       int
}

// Migrate advances at most one version. The lease spans object I/O, while
// PostgreSQL locks cover only the claim and the fenced publication.
func (s *Service) Migrate(ctx context.Context) error {
	var m migration
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return m.claim(ctx, tx) })
	if err != nil || m.lease == "" {
		return err
	}

	reason := s.transfer(ctx, m)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var owned bool
		err := tx.QueryRow(ctx, `SELECT true FROM storage_jobs
		WHERE id=$1 AND state='running' AND lease=$2 AND due_at>clock_timestamp()
		FOR UPDATE`, m.id, m.lease).Scan(&owned)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // paused, expired or claimed by another worker
		}
		if err != nil {
			return err
		}
		if reason != "" {
			return m.fail(ctx, tx, reason)
		}
		return m.publish(ctx, tx)
	})
}

// While a job is active the source accepts no new uploads or incoming
// migrations. Ordering by immutable ID therefore recovers the same version
// after a crash without a second queue of work items.
func (m *migration) claim(ctx context.Context, tx pgx.Tx) error {
	var expired bool
	err := tx.QueryRow(ctx, `SELECT id,source,destination,attempts,lease IS NOT NULL
		FROM storage_jobs WHERE state='running' AND due_at<=statement_timestamp()
		ORDER BY due_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&m.id, &m.source, &m.destination, &m.attempts, &expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.attempts >= maxMigrationAttempts {
		return m.fail(ctx, tx, "lease_expired")
	}

	err = tx.QueryRow(ctx, `SELECT id,object_key,size,sha256 FROM document_versions
		WHERE backend_id=$1 ORDER BY id LIMIT 1`, m.source).Scan(&m.version, &m.key, &m.size, &m.digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return m.fail(ctx, tx, "inventory_changed")
	}
	if err != nil {
		return err
	}

	// Count before remote I/O so repeated process interruption also exhausts
	// the retry budget. A pause clears this token, even after a quick resume.
	m.lease = uuid.NewString()
	m.attempts++
	_, err = tx.Exec(ctx, `UPDATE storage_jobs SET lease=$2,attempts=$3,
		due_at=statement_timestamp()+interval '2 minutes' WHERE id=$1`, m.id, m.lease, m.attempts)
	if err != nil {
		return err
	}
	reason := ""
	if expired {
		reason = "lease_expired"
	}
	return m.audit(ctx, tx, "started", reason)
}

func (s *Service) transfer(ctx context.Context, m migration) string {
	src, err := s.Open(ctx, m.source)
	if err != nil {
		return "source_unavailable"
	}
	dst, err := s.Open(ctx, m.destination)
	if err != nil {
		return "destination_unavailable"
	}
	return m.copyVerified(ctx, src, dst)
}

func (m migration) matches(data []byte) bool {
	digest := sha256.Sum256(data)
	return int64(len(data)) == m.size && bytes.Equal(digest[:], m.digest)
}

func (m migration) copyVerified(ctx context.Context, src, dst storage.Store) string {
	data, err := src.Get(ctx, m.key, m.size)
	if err != nil {
		return "source_unavailable"
	}
	if !m.matches(data) {
		return "source_integrity"
	}
	// A previous attempt may have written the object and crashed, or its
	// response may have been lost. Never overwrite or delete on a conflict.
	putErr := dst.Put(ctx, m.key, data)
	got, err := dst.Get(ctx, m.key, m.size)
	if err != nil {
		if putErr != nil {
			return "write_failed"
		}
		return "verification_failed"
	}
	if !m.matches(got) {
		return "destination_integrity"
	}
	// Put can also fail before writing when the privacy check fails.
	if putErr != nil && dst.Probe(ctx) != nil {
		return "privacy_check_failed"
	}
	return ""
}

func (m migration) fail(ctx context.Context, tx pgx.Tx, reason string) error {
	state := "running"
	if m.attempts >= maxMigrationAttempts || reason == "inventory_changed" {
		state = "failed"
	}
	_, err := tx.Exec(ctx, `UPDATE storage_jobs SET failure=$2,state=$3,lease=NULL,
		due_at=statement_timestamp()+interval '5 seconds' * (1 << attempts)
		WHERE id=$1`, m.id, reason, state)
	if err != nil {
		return err
	}
	return m.audit(ctx, tx, state, reason)
}

func (m migration) publish(ctx context.Context, tx pgx.Tx) error {
	tag, err := tx.Exec(ctx, `UPDATE document_versions SET backend_id=$1,check_lease=NULL,integrity='verified',check_after=now()+interval '24 hours'
		WHERE id=$2 AND backend_id=$3 AND object_key=$4 AND size=$5 AND sha256=$6`,
		m.destination, m.version, m.source, m.key, m.size, m.digest)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return m.fail(ctx, tx, "inventory_changed")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO storage_retained(backend_id,object_key,job_id)
		VALUES($1,$2,$3)`, m.source, m.key, m.id); err != nil {
		return err
	}
	var state string
	err = tx.QueryRow(ctx, `UPDATE storage_jobs SET lease=NULL,completed=completed+1,
		state=CASE WHEN completed+1=total THEN 'complete' ELSE 'running' END,
		failure='',attempts=0,due_at=statement_timestamp() WHERE id=$1 RETURNING state`, m.id).Scan(&state)
	if err != nil {
		return err
	}
	return m.audit(ctx, tx, state, "")
}

func (m migration) audit(ctx context.Context, tx pgx.Tx, outcome, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(request_id,action,target_kind,target_id,outcome,reason_code,change_facts)
		VALUES(COALESCE(NULLIF($1,'')::uuid,gen_random_uuid()),'storage.migrate','storage_job',$2,$3,NULLIF($4,''),
		jsonb_build_object('version_id',NULLIF($5,''),'attempt',$6::int))`,
		m.lease, m.id, outcome, reason, m.version, m.attempts)
	return err
}
