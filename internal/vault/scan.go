package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"github.com/TechSolvd/SurveyOS-go/internal/documents"
	"github.com/TechSolvd/SurveyOS-go/internal/screening"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/jackc/pgx/v5"
)

type scanJob struct {
	id, backend, key string
	digest           []byte
	size             int64
	attempt          int32
}

type scanVerdict struct {
	state, outcome, reason string
}

// Scan leases at most one quarantined version. The database clock controls
// recovery after a crash. No transaction spans either remote operation.
func (s *Service) Scan(ctx context.Context) error {
	var job scanJob
	err := s.Pool.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id FROM pending_document_scans
			WHERE state='quarantine' AND retired_at IS NULL AND scan_after <= statement_timestamp()
			ORDER BY scan_after,id LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE pending_document_scans v
		SET scan_attempts=v.scan_attempts+1, scan_after=statement_timestamp()+interval '90 seconds'
		FROM candidate c WHERE v.id=c.id
		RETURNING v.id::text,v.backend_id::text,v.object_key,v.sha256,v.size,v.scan_attempts`).
		Scan(&job.id, &job.backend, &job.key, &job.digest, &job.size, &job.attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	verdict := scanVerdict{"quarantine", "failed", "storage_unavailable"}
	if source, err := s.Open(ctx, job.backend); err == nil {
		verdict = job.examine(ctx, source, screening.Scan)
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		return job.finish(ctx, tx, verdict)
	})
}

func (j scanJob) examine(ctx context.Context, source storage.Store, scan func(context.Context, []byte) error) scanVerdict {
	data, err := source.Get(ctx, j.key, j.size)
	if err != nil {
		return scanVerdict{"quarantine", "failed", "storage_unavailable"}
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != j.size || !bytes.Equal(j.digest, digest[:]) {
		return scanVerdict{"quarantine", "failed", "integrity_failure"}
	}
	switch err := scan(ctx, data); {
	case err == nil:
		return scanVerdict{"ready", "success", "clean"}
	case errors.Is(err, screening.ErrInfected):
		return scanVerdict{"rejected", "rejected", "malware"}
	default:
		return scanVerdict{"quarantine", "failed", "scanner_unavailable"}
	}
}

func scanDelay(attempt int32) int {
	return min(300, 5<<min(attempt-1, 6))
}

// Fence old workers by attempt and lease expiry. A migration or retirement
// during I/O also invalidates this verdict. Nothing is published without its
// audit record. The scanner acts as a system process, never as the uploader.
func (j scanJob) finish(ctx context.Context, tx pgx.Tx, v scanVerdict) error {
	if err := documents.LockVersion(ctx, tx, j.id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	_, err := tx.Exec(ctx, `
		WITH verdict AS (
			UPDATE pending_document_scans
			SET state=$1,
			    scanned_at=CASE WHEN $1='quarantine' THEN NULL ELSE statement_timestamp() END,
			    scan_after=statement_timestamp()+$2::integer*interval '1 second'
			WHERE id=$3 AND state='quarantine' AND retired_at IS NULL
			  AND scan_attempts=$4 AND scan_after>clock_timestamp()
			  AND backend_id=$5 AND object_key=$6 AND sha256=$7 AND size=$8
			RETURNING id,document_id,number
		)
		INSERT INTO audit_events (request_id,office_id,action,target_kind,target_id,target_version,outcome,reason_code)
		SELECT gen_random_uuid(),d.office_id,'document.scan','document_version',v.id,v.number,$9,$10
		FROM verdict v JOIN documents d ON d.id=v.document_id`, v.state, scanDelay(j.attempt), j.id, j.attempt,
		j.backend, j.key, j.digest, j.size, v.outcome, v.reason)
	return err
}
