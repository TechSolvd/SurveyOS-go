-- +goose Up
-- Only a deployment operator can grant system access. Revocation and
-- commands serialize on the singleton configuration row.
CREATE TABLE storage_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0)
);
INSERT INTO storage_settings DEFAULT VALUES;
CREATE TABLE storage_administrators (staff_id uuid PRIMARY KEY REFERENCES staff(id));
-- +goose StatementBegin
CREATE FUNCTION lock_storage_settings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM storage_settings FOR UPDATE;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER storage_grant_lock BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON storage_administrators
    FOR EACH STATEMENT EXECUTE FUNCTION lock_storage_settings();

CREATE TABLE storage_backends (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    kind text NOT NULL CHECK (kind IN ('local','s3')),
    endpoint text NOT NULL DEFAULT '',
    region text NOT NULL DEFAULT '',
    bucket text NOT NULL,
    path_style boolean NOT NULL DEFAULT false,
    credentials bytea,
    health text NOT NULL DEFAULT 'unknown' CHECK (health IN ('unknown','healthy','failed')),
    enabled boolean NOT NULL DEFAULT false,
    is_primary boolean NOT NULL DEFAULT false CHECK (NOT is_primary OR enabled),
    retired_at timestamptz CHECK (retired_at IS NULL OR (NOT enabled AND credentials IS NULL)),
    CHECK (kind <> 's3' OR retired_at IS NOT NULL OR credentials IS NOT NULL)
);
CREATE UNIQUE INDEX primary_backend ON storage_backends(is_primary) WHERE is_primary;
CREATE UNIQUE INDEX backend_location ON storage_backends(regexp_replace(lower(rtrim(endpoint,'/')),':0*443$',''),bucket) WHERE retired_at IS NULL;

CREATE TABLE storage_jobs (
    id uuid PRIMARY KEY,
    source uuid NOT NULL REFERENCES storage_backends(id),
    destination uuid NOT NULL REFERENCES storage_backends(id) CHECK (source <> destination),
    state text NOT NULL DEFAULT 'running' CHECK (state IN ('running','paused','failed','complete')),
    total bigint NOT NULL CHECK (total > 0),
    completed bigint NOT NULL DEFAULT 0 CHECK (completed BETWEEN 0 AND total),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    failure text NOT NULL DEFAULT '',
    lease uuid,
    due_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
CREATE INDEX migration_queue ON storage_jobs(due_at,id) WHERE state='running';
CREATE UNIQUE INDEX migrating_source ON storage_jobs(source) WHERE state <> 'complete';
CREATE TABLE storage_retained (
    backend_id uuid NOT NULL REFERENCES storage_backends(id),
    object_key text NOT NULL,
    job_id uuid NOT NULL REFERENCES storage_jobs(id),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY(backend_id,object_key,job_id)
);
CREATE TABLE storage_orphans (
    backend_id uuid NOT NULL REFERENCES storage_backends(id),
    object_key text PRIMARY KEY,
    created_at timestamptz NOT NULL
);
-- +goose Down
DROP TABLE storage_orphans, storage_retained, storage_jobs, storage_backends, storage_administrators, storage_settings;
DROP FUNCTION lock_storage_settings();
