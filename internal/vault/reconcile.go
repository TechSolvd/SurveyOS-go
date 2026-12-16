package vault

import "context"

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
