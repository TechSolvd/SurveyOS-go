-- +goose Up
-- Register a private key before remote I/O. Only a successful publication
-- removes the reservation. Failed or ambiguous writes remain reconcilable.
CREATE TABLE document_uploads (
    object_key text PRIMARY KEY CHECK (object_key ~ '^[a-zA-Z0-9_-]{1,128}$'),
    backend_id uuid NOT NULL REFERENCES storage_backends (id),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
CREATE INDEX upload_backend ON document_uploads (backend_id,created_at);

CREATE TABLE documents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    office_id uuid NOT NULL,
    project_id uuid NOT NULL,
    category text NOT NULL CHECK (category IN ('operational','proposal','billing')),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200 AND btrim(title) <> ''),
    last_number bigint NOT NULL DEFAULT 1 CHECK (last_number > 0),
    FOREIGN KEY (office_id,project_id) REFERENCES projects (office_id,id),
    UNIQUE (project_id,category,id)
);

CREATE TABLE document_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id uuid NOT NULL REFERENCES documents (id),
    number bigint NOT NULL CHECK (number > 0),
    filename text NOT NULL CHECK (octet_length(filename) BETWEEN 1 AND 255),
    mime text NOT NULL CHECK (mime IN ('application/pdf','image/jpeg','image/png')),
    backend_id uuid NOT NULL REFERENCES storage_backends (id),
    object_key text NOT NULL UNIQUE CHECK (object_key ~ '^[a-zA-Z0-9_-]{1,128}$'),
    sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
    size bigint NOT NULL CHECK (size BETWEEN 1 AND 26214400),
    created_by uuid NOT NULL REFERENCES staff (id),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    state text NOT NULL DEFAULT 'quarantine' CHECK (state IN ('quarantine','ready','rejected')),
    check_after timestamptz NOT NULL DEFAULT statement_timestamp(),
    check_lease uuid,
    integrity text NOT NULL DEFAULT 'unchecked' CHECK (integrity IN ('unchecked','verified','unavailable','corrupt')),
    scan_attempts integer NOT NULL DEFAULT 0 CHECK (scan_attempts >= 0),
    scan_after timestamptz NOT NULL DEFAULT statement_timestamp(),
    scanned_at timestamptz CHECK (isfinite(scanned_at)),
    retired_at timestamptz CHECK (isfinite(retired_at)),
    available boolean GENERATED ALWAYS AS (state = 'ready' AND retired_at IS NULL) STORED,
    CHECK ((state = 'quarantine') = (scanned_at IS NULL)),
    UNIQUE (document_id,number),
    UNIQUE (document_id,id,available)
);
CREATE INDEX versions_backend ON document_versions (backend_id,id);
CREATE INDEX document_check_queue ON document_versions(check_after,id);
CREATE INDEX ready_documents ON document_versions(document_id,number DESC) WHERE available;
CREATE INDEX orphan_inventory ON storage_orphans(backend_id);
CREATE INDEX pending_scans ON document_versions (scan_after,id)
    WHERE state='quarantine' AND retired_at IS NULL;

-- E5 can associate only a ready proposal version in the same project.
-- A concurrent retirement and reference cannot both succeed.
CREATE TABLE document_evidence (
    decision_id uuid PRIMARY KEY,
    project_id uuid NOT NULL,
    document_id uuid NOT NULL,
    version_id uuid NOT NULL,
    category text NOT NULL DEFAULT 'proposal' CHECK (category='proposal'),
    available boolean NOT NULL DEFAULT true CHECK (available),
    FOREIGN KEY (project_id,category,document_id) REFERENCES documents (project_id,category,id),
    CONSTRAINT evidence_requires_ready FOREIGN KEY (document_id,version_id,available)
        REFERENCES document_versions (document_id,id,available)
);
CREATE INDEX evidence_version ON document_evidence (version_id);

REVOKE ALL ON documents, document_uploads, document_versions, document_evidence FROM PUBLIC;
-- +goose StatementBegin
CREATE FUNCTION guard_document_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'document history is permanent';
    ELSIF TG_TABLE_NAME='documents' THEN
        IF (NEW.id,NEW.project_id,NEW.office_id,NEW.category,NEW.title)
            IS DISTINCT FROM (OLD.id,OLD.project_id,OLD.office_id,OLD.category,OLD.title)
            OR NEW.last_number <> OLD.last_number+1 THEN
            RAISE EXCEPTION 'immutable document identity';
        END IF;
    ELSIF (NEW.id,NEW.document_id,NEW.number,NEW.filename,NEW.mime,NEW.object_key,
           NEW.sha256,NEW.size,NEW.created_at,NEW.created_by)
        IS DISTINCT FROM (OLD.id,OLD.document_id,OLD.number,OLD.filename,OLD.mime,OLD.object_key,
           OLD.sha256,OLD.size,OLD.created_at,OLD.created_by)
        OR (OLD.state<>'quarantine' AND (NEW.state,NEW.scanned_at) IS DISTINCT FROM (OLD.state,OLD.scanned_at))
        OR (OLD.retired_at IS NOT NULL AND NEW.retired_at IS DISTINCT FROM OLD.retired_at) THEN
        RAISE EXCEPTION 'immutable version history';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER document_history BEFORE UPDATE OR DELETE ON documents
    FOR EACH ROW EXECUTE FUNCTION guard_document_history();
CREATE TRIGGER version_history BEFORE UPDATE OR DELETE ON document_versions
    FOR EACH ROW EXECUTE FUNCTION guard_document_history();


-- The release worker can only see pending objects. Successful verdicts
-- deliberately move rows out of this automatically updatable view.
CREATE VIEW pending_document_scans WITH (security_barrier=true) AS
SELECT id,document_id,number,backend_id,object_key,sha256,size,scan_attempts,scan_after,retired_at,state,scanned_at
FROM document_versions WHERE state='quarantine' AND retired_at IS NULL;

-- +goose Down
DROP INDEX orphan_inventory;
DROP VIEW pending_document_scans;
DROP TABLE document_evidence, document_versions, documents, document_uploads;
DROP FUNCTION guard_document_history();
