package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"github.com/jackc/pgx/v5"
)

// Reconcile records expired reservations even if the remote outcome was
// ambiguous. Never infer deletion authority from an absent version.
func (s *Service) Reconcile(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `WITH expired AS (
 DELETE FROM document_uploads WHERE object_key IN (
 SELECT object_key FROM document_uploads WHERE created_at<statement_timestamp()-interval '1 hour'
 ORDER BY created_at LIMIT 100)
 RETURNING backend_id,object_key,created_at
 ), journal AS (
 INSERT INTO storage_orphans(backend_id,object_key,created_at)
 SELECT backend_id,object_key,created_at FROM expired
 )
 INSERT INTO audit_events(request_id,action,target_kind,target_id,outcome)
 SELECT gen_random_uuid(),'storage.reconcile','storage_backend',backend_id,'reserved_object_expired' FROM expired`)
	return err
}

// Inspect reads one due object. A migration clears the lease in its location
// transaction, so a late or duplicated observation cannot taint the new copy.
func (s *Service) Inspect(ctx context.Context) error {
	var id, backend, key, lease string
	var size int64
	var digest []byte
	err := s.Pool.QueryRow(ctx, `WITH due AS (
 SELECT id FROM document_versions WHERE check_after<=statement_timestamp()
 ORDER BY check_after,id LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE document_versions v SET check_after=statement_timestamp()+interval '2 minutes',check_lease=gen_random_uuid()
 FROM due WHERE due.id=v.id RETURNING v.id,v.backend_id,v.object_key,v.check_lease,v.size,v.sha256`).Scan(&id, &backend, &key, &lease, &size, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	result := "unavailable"
	if store, err := s.Open(ctx, backend); err == nil {
		if data, err := store.Get(ctx, key, size); err == nil {
			sum := sha256.Sum256(data)
			result = "corrupt"
			if int64(len(data)) == size && bytes.Equal(sum[:], digest) {
				result = "verified"
			}
		}
	}
	_, err = s.Pool.Exec(ctx, `WITH checked AS (
 UPDATE document_versions SET integrity=$1,check_lease=NULL,check_after=statement_timestamp()+
 CASE WHEN $1='verified' THEN interval '24 hours' ELSE interval '15 minutes' END
 WHERE id=$2 AND check_lease=$3 AND backend_id=$4 AND check_after>clock_timestamp()
 RETURNING id,number)
 INSERT INTO audit_events(request_id,action,target_kind,target_id,target_version,outcome)
 SELECT $3,'storage.inspect','document_version',id,number,$1 FROM checked`, result, id, lease, backend)
	return err
}
