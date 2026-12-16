-- Run as owner against a separate, dedicated scan worker role.
\set ON_ERROR_STOP on
BEGIN;
GRANT USAGE ON SCHEMA public TO :"scanner";
GRANT SELECT(id,document_id,number,backend_id,object_key,sha256,size,scan_attempts,scan_after,retired_at,state),
    UPDATE(scan_after,scan_attempts,scanned_at,state) ON pending_document_scans TO :"scanner";
-- SELECT FOR UPDATE needs an update grant. The history trigger prevents changing id.
GRANT SELECT(id,office_id),UPDATE(id) ON documents TO :"scanner";
GRANT SELECT(id,kind,endpoint,region,bucket,path_style,credentials,retired_at) ON storage_backends TO :"scanner";
GRANT INSERT ON audit_events TO :"scanner";
COMMIT;
