#!/usr/bin/env bash

# Acceptance tests for E4 private project documents (F09, N05), the accepted
# A4 / ADR 0005 storage contract and the ADR 0004 transaction rules that apply
# to them.
#
# Derived from docs/functional.md F09, docs/technical.md N04-N06,
# docs/database.md F09 and docs/adr/0005-documents.md, then bound to the
# committed identifiers: db/migrations (storage_* and document_* tables),
# db/runtime.sql, api/openapi.yaml, api.gen.go and internal/httpapi/server.go.
# docs/surveyos.dbml is conceptual and is not used for SQL identifiers.
# No requirement names a provider or a path layout, so the suite asserts
# storage-neutral properties: opaque, unique, non-path keys, immutable bytes
# metadata, per-version locations and no direct access.
#
# Two modes, like numbering.sh:
#   documents.sh --emit-sql   Print the transactional SQL, and nothing else, to
#                             stdout. A disposable PostgreSQL gate runs it as
#                             postgres with psql -X -v ON_ERROR_STOP=1 on a
#                             database migrated with every migration.
#   documents.sh              Offline checks, no database and no network:
#                             sanity of the emitted SQL, then static contract
#                             checks of the migrations, runtime and scanner
#                             grants, OpenAPI contract, generated server code,
#                             header middleware and storage adapters.
#
# Offline mode statically verifies the scanner grant file, the OpenAPI download
# contract (Content-Disposition, nosniff, no-store), the generated server code,
# the header middleware and the storage adapters against the approved design.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E4 private document and storage acceptance. Run as postgres on a migrated database.
BEGIN;

-- Helpers live in pg_temp and vanish with the rolled-back transaction.
-- Statements that must fail are accepted only for integrity, privilege or
-- explicit RAISE errors, so a typo (undefined column) cannot pass as a denial.
CREATE FUNCTION pg_temp.must_reject(label text, stmt text) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
    BEGIN
        EXECUTE stmt;
    EXCEPTION WHEN integrity_constraint_violation OR insufficient_privilege OR raise_exception THEN
        RETURN;
    END;
    RAISE EXCEPTION 'accepted but must be rejected: %', label;
END
$$;

CREATE FUNCTION pg_temp.h(p_byte text) RETURNS bytea
LANGUAGE sql IMMUTABLE AS $$ SELECT decode(repeat(p_byte, 32), 'hex') $$;

CREATE FUNCTION pg_temp.has_col(p_table text, p_column text) RETURNS boolean
LANGUAGE sql AS $$
    SELECT EXISTS (SELECT FROM information_schema.columns
                    WHERE table_schema = 'public' AND table_name = p_table AND column_name = p_column)
$$;

-- INSERT for a document. The office defaults to the project's office.
CREATE FUNCTION pg_temp.doc(p_id uuid, p_project uuid, p_category text,
                            p_title text DEFAULT 'Boundary record', p_office uuid DEFAULT NULL) RETURNS text
LANGUAGE sql AS $$
    SELECT format('INSERT INTO documents (id, office_id, project_id, category, title) VALUES (%L, %L, %L, %L, %L)',
                  p_id, COALESCE(p_office, (SELECT office_id FROM projects WHERE projects.id = p_project)),
                  p_project, p_category, p_title)
$$;

-- INSERT for a document version. The backend defaults to the first fixture
-- backend and the uploader to the fixture staff member.
CREATE FUNCTION pg_temp.ver(p_doc uuid, p_num bigint, p_key text, p_size bigint, p_sha bytea,
                            p_mime text, p_state text, p_scanned timestamptz, p_name text,
                            p_backend uuid DEFAULT NULL, p_by uuid DEFAULT NULL) RETURNS text
LANGUAGE sql AS $$
    SELECT format('INSERT INTO document_versions (document_id, number, filename, mime, backend_id, object_key, '
                  'sha256, size, created_by, state, scanned_at) VALUES (%L, %L, %L, %L, %L, %L, %L, %L, %L, %L, %L)',
                  p_doc, p_num, p_name, p_mime, COALESCE(p_backend, current_setting('e4.b1')::uuid),
                  p_key, p_sha, p_size, COALESCE(p_by, current_setting('e4.staff')::uuid), p_state, p_scanned)
$$;

-- Synthetic fixture: two offices, two staff, one project in each, two backends.
DO $$
DECLARE
    u uuid := gen_random_uuid();
    u2 uuid := gen_random_uuid();
    s uuid := gen_random_uuid();
    s2 uuid := gen_random_uuid();
    n uuid := gen_random_uuid();
    m uuid := gen_random_uuid();
    c1 uuid := gen_random_uuid();
    c2 uuid := gen_random_uuid();
    p1 uuid := gen_random_uuid();
    p2 uuid := gen_random_uuid();
    b1 uuid := gen_random_uuid();
    b2 uuid := gen_random_uuid();
BEGIN
    INSERT INTO users (id) VALUES (u), (u2);
    INSERT INTO staff (id, user_id, display_name) VALUES (s, u, 'Doc Uploader'), (s2, u2, 'Doc Other');
    INSERT INTO offices (id, code, name, time_zone) VALUES (n, 'DN', 'Docs North', 'America/New_York'),
                                                           (m, 'DS', 'Docs South', 'America/New_York');
    INSERT INTO memberships (office_id, staff_id) VALUES (n, s), (m, s);
    INSERT INTO clients (id, office_id, kind, name) VALUES (c1, n, 'person', 'Fixture N'), (c2, m, 'person', 'Fixture S');
    INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address)
    VALUES (p1, n, c1, allocate_job_number(false), 'Doc job N', 'Survey', 'Fixture'),
           (p2, m, c2, allocate_job_number(false), 'Doc job S', 'Survey', 'Fixture');
    INSERT INTO storage_backends (id, name, kind, bucket, enabled)
    VALUES (b1, 'Fixture A', 'local', 'fx-a', true), (b2, 'Fixture B', 'local', 'fx-b', true);
    PERFORM set_config('e4.staff', s::text, true);
    PERFORM set_config('e4.staff2', s2::text, true);
    PERFORM set_config('e4.office1', n::text, true);
    PERFORM set_config('e4.p1', p1::text, true);
    PERFORM set_config('e4.p2', p2::text, true);
    PERFORM set_config('e4.b1', b1::text, true);
    PERFORM set_config('e4.b2', b2::text, true);
END
$$;

-- Contract: every table exists and is closed to roles without grants (private
-- bytes metadata and encrypted credentials, N02/N05). Retirement is per
-- version; storage backends are system-wide, never office scoped.
DO $$
DECLARE
    denied boolean;
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['documents', 'document_versions', 'document_uploads', 'document_evidence',
                             'storage_backends', 'storage_jobs', 'storage_retained', 'storage_orphans',
                             'storage_administrators', 'storage_settings'] LOOP
        IF to_regclass(t) IS NULL THEN
            RAISE EXCEPTION 'table % does not exist', t;
        END IF;
    END LOOP;
    CREATE ROLE e4_acceptance_probe NOLOGIN;
    FOREACH t IN ARRAY ARRAY['documents', 'document_versions', 'document_uploads', 'document_evidence',
                             'storage_backends', 'storage_jobs', 'storage_retained', 'storage_orphans',
                             'storage_administrators', 'storage_settings'] LOOP
        IF has_table_privilege('e4_acceptance_probe', t, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')
           OR has_any_column_privilege('e4_acceptance_probe', t, 'SELECT, INSERT, UPDATE, REFERENCES') THEN
            RAISE EXCEPTION 'unprivileged role has access to %', t;
        END IF;
    END LOOP;
    FOREACH t IN ARRAY ARRAY['document_versions', 'storage_backends'] LOOP
        EXECUTE 'SET LOCAL ROLE e4_acceptance_probe';
        denied := false;
        BEGIN
            EXECUTE format('SELECT count(*) FROM %I', t);
        EXCEPTION WHEN insufficient_privilege THEN
            denied := true;
        END;
        RESET ROLE;
        IF NOT denied THEN
            RAISE EXCEPTION 'unprivileged role read %', t;
        END IF;
    END LOOP;

    IF NOT pg_temp.has_col('document_versions', 'retired_at') THEN
        RAISE EXCEPTION 'retirement must be recorded per version';
    END IF;
    IF pg_temp.has_col('documents', 'retired_at') THEN
        RAISE EXCEPTION 'a document must not be retired as a whole';
    END IF;
    IF pg_temp.has_col('storage_backends', 'office_id') THEN
        RAISE EXCEPTION 'office scope must not confer storage access';
    END IF;
    IF (SELECT data_type FROM information_schema.columns
         WHERE table_schema = 'public' AND table_name = 'storage_backends' AND column_name = 'credentials') <> 'bytea' THEN
        RAISE EXCEPTION 'backend credentials must be stored encrypted as bytes';
    END IF;
    IF (SELECT is_generated FROM information_schema.columns
         WHERE table_schema = 'public' AND table_name = 'document_versions' AND column_name = 'available') <> 'ALWAYS' THEN
        RAISE EXCEPTION 'availability must be derived by the database';
    END IF;
END
$$;

-- Category: only operational, proposal or billing (never customer-visible).
-- Title, project and office scope are validated on insert.
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    c text;
    t text;
BEGIN
    FOREACH c IN ARRAY ARRAY['operational', 'proposal', 'billing'] LOOP
        EXECUTE pg_temp.doc(gen_random_uuid(), p, c);
    END LOOP;
    FOREACH c IN ARRAY ARRAY['public', 'customer', '', 'Operational', 'billing ', 'evidence'] LOOP
        PERFORM pg_temp.must_reject('category ' || quote_literal(c), pg_temp.doc(gen_random_uuid(), p, c));
    END LOOP;
    PERFORM pg_temp.must_reject('null category',
        format('INSERT INTO documents (id, office_id, project_id, category, title) VALUES (gen_random_uuid(), %L, %L, NULL, ''x'')',
               current_setting('e4.office1'), p));
    PERFORM pg_temp.must_reject('unknown project',
        pg_temp.doc(gen_random_uuid(), gen_random_uuid(), 'operational', 'Boundary record', current_setting('e4.office1')::uuid));
    PERFORM pg_temp.must_reject('project in another office',
        pg_temp.doc(gen_random_uuid(), p, 'operational', 'Boundary record',
                    (SELECT office_id FROM projects WHERE id = current_setting('e4.p2')::uuid)));
    PERFORM pg_temp.must_reject('null office',
        format('INSERT INTO documents (id, office_id, project_id, category, title) VALUES (gen_random_uuid(), NULL, %L, ''operational'', ''x'')', p));

    EXECUTE pg_temp.doc(gen_random_uuid(), p, 'operational', 'x');
    EXECUTE pg_temp.doc(gen_random_uuid(), p, 'operational', repeat('t', 200));
    FOREACH t IN ARRAY ARRAY['', '   ', repeat('t', 201)] LOOP
        PERFORM pg_temp.must_reject('title length ' || length(t), pg_temp.doc(gen_random_uuid(), p, 'operational', t));
    END LOOP;
    PERFORM pg_temp.must_reject('null title',
        format('INSERT INTO documents (id, office_id, project_id, category, title) VALUES (gen_random_uuid(), %L, %L, ''operational'', NULL)',
               current_setting('e4.office1'), p));
    PERFORM pg_temp.must_reject('last number 0',
        format('INSERT INTO documents (office_id, project_id, category, title, last_number) VALUES (%L, %L, ''operational'', ''x'', 0)',
               current_setting('e4.office1'), p));
END
$$;

-- Document identity is immutable and history is permanent. The only change is
-- the append counter, which advances by exactly one so a stale writer cannot
-- overwrite a newer append.
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    d uuid := gen_random_uuid();
    stale bigint;
    rows integer;
BEGIN
    EXECUTE pg_temp.doc(d, p, 'proposal');
    PERFORM pg_temp.must_reject('category change', format('UPDATE documents SET category = ''operational'' WHERE id = %L', d));
    PERFORM pg_temp.must_reject('project change', format('UPDATE documents SET project_id = %L WHERE id = %L', current_setting('e4.p2'), d));
    PERFORM pg_temp.must_reject('office change',
        format('UPDATE documents SET office_id = (SELECT office_id FROM projects WHERE id = %L) WHERE id = %L', current_setting('e4.p2'), d));
    PERFORM pg_temp.must_reject('title change', format('UPDATE documents SET title = ''Other'' WHERE id = %L', d));
    PERFORM pg_temp.must_reject('id change', format('UPDATE documents SET id = gen_random_uuid() WHERE id = %L', d));
    PERFORM pg_temp.must_reject('counter skips ahead', format('UPDATE documents SET last_number = last_number + 2 WHERE id = %L', d));
    PERFORM pg_temp.must_reject('counter blind rewrite', format('UPDATE documents SET last_number = last_number WHERE id = %L', d));
    PERFORM pg_temp.must_reject('counter moves back', format('UPDATE documents SET last_number = 0 WHERE id = %L', d));
    PERFORM pg_temp.must_reject('delete document without versions', format('DELETE FROM documents WHERE id = %L', d));
    IF (SELECT (category, title, last_number) FROM documents WHERE id = d) IS DISTINCT FROM ROW('proposal'::text, 'Boundary record'::text, 1::bigint) THEN
        RAISE EXCEPTION 'a rejected update changed the document';
    END IF;

    SELECT last_number INTO stale FROM documents WHERE id = d;
    UPDATE documents SET last_number = last_number + 1 WHERE id = d AND last_number = stale;
    GET DIAGNOSTICS rows = ROW_COUNT;
    IF rows <> 1 THEN
        RAISE EXCEPTION 'first append did not advance the counter';
    END IF;
    -- A second writer that read the same counter value matches no row, and a
    -- blind write of the stale successor is rejected.
    UPDATE documents SET last_number = last_number + 1 WHERE id = d AND last_number = stale;
    GET DIAGNOSTICS rows = ROW_COUNT;
    IF rows <> 0 THEN
        RAISE EXCEPTION 'stale compare-and-set matched';
    END IF;
    PERFORM pg_temp.must_reject('stale blind append', format('UPDATE documents SET last_number = %s WHERE id = %L', stale + 1, d));
    IF (SELECT last_number FROM documents WHERE id = d) <> stale + 1 THEN
        RAISE EXCEPTION 'counter lost or repeated an append';
    END IF;
END
$$;

-- Version metadata boundaries and valid shapes.
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    d uuid := gen_random_uuid();
    good bytea := pg_temp.h('ab');
    pdf text := 'application/pdf';
    mt text;
    n bigint := 0;
    i integer := 0;
BEGIN
    EXECUTE pg_temp.doc(d, p, 'operational');

    -- Allowed media types: PDF, JPEG, PNG. A new version starts in quarantine.
    FOREACH mt IN ARRAY ARRAY['application/pdf', 'image/jpeg', 'image/png'] LOOP
        n := n + 1;
        EXECUTE pg_temp.ver(d, n, 'valid' || n, 1024, good, mt, 'quarantine', NULL, 'plan.pdf');
    END LOOP;
    -- Size boundaries: one byte and the 25 MiB limit are accepted.
    n := n + 1; EXECUTE pg_temp.ver(d, n, 'valid' || n, 1, good, pdf, 'quarantine', NULL, 'a.pdf');
    n := n + 1; EXECUTE pg_temp.ver(d, n, 'valid' || n, 26214400, good, pdf, 'quarantine', NULL, 'a.pdf');
    -- Filename length is counted in bytes: 255 fits, a multibyte name of 255 bytes fits.
    n := n + 1; EXECUTE pg_temp.ver(d, n, 'valid' || n, 10, good, pdf, 'quarantine', NULL, repeat('a', 251) || '.pdf');
    n := n + 1; EXECUTE pg_temp.ver(d, n, 'valid' || n, 10, good, pdf, 'quarantine', NULL, repeat(E'é', 127) || 'a');
    -- Key length boundary and the whole permitted alphabet.
    n := n + 1; EXECUTE pg_temp.ver(d, n, repeat('k', 128), 10, good, pdf, 'quarantine', NULL, 'a.pdf');
    n := n + 1; EXECUTE pg_temp.ver(d, n, 'Ab_-9', 10, good, pdf, 'quarantine', NULL, 'a.pdf');

    -- Size outside 1 byte..25 MiB.
    PERFORM pg_temp.must_reject('size 0', pg_temp.ver(d, 100, 'rejsize0', 0, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('negative size', pg_temp.ver(d, 100, 'rejsize1', -1, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('null size', pg_temp.ver(d, 100, 'rejsize2', NULL, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('size over 25 MiB', pg_temp.ver(d, 100, 'rejsize3', 26214401, good, pdf, 'quarantine', NULL, 'a.pdf'));
    -- Digest must be exactly 32 bytes.
    PERFORM pg_temp.must_reject('31-byte digest', pg_temp.ver(d, 100, 'rejsha0', 10, decode(repeat('ab', 31), 'hex'), pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('33-byte digest', pg_temp.ver(d, 100, 'rejsha1', 10, decode(repeat('ab', 33), 'hex'), pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('empty digest', pg_temp.ver(d, 100, 'rejsha2', 10, '\x'::bytea, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('null digest', pg_temp.ver(d, 100, 'rejsha3', 10, NULL, pdf, 'quarantine', NULL, 'a.pdf'));
    -- Numbering: positive and unique per document.
    PERFORM pg_temp.must_reject('number 0', pg_temp.ver(d, 0, 'rejnum0', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('negative number', pg_temp.ver(d, -1, 'rejnum1', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('null number', pg_temp.ver(d, NULL, 'rejnum2', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('duplicate number', pg_temp.ver(d, 1, 'rejnum3', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    -- Keys: unique, present, bounded.
    PERFORM pg_temp.must_reject('duplicate object key', pg_temp.ver(d, 100, 'valid1', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('null object key', pg_temp.ver(d, 100, NULL, 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('empty object key', pg_temp.ver(d, 100, '', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('129-character object key', pg_temp.ver(d, 100, repeat('k', 129), 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    -- Parents: document, backend and uploader must exist.
    PERFORM pg_temp.must_reject('unknown document', pg_temp.ver(gen_random_uuid(), 100, 'rejparent0', 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('unknown backend', pg_temp.ver(d, 100, 'rejparent1', 10, good, pdf, 'quarantine', NULL, 'a.pdf', gen_random_uuid()));
    PERFORM pg_temp.must_reject('null backend',
        replace(pg_temp.ver(d, 100, 'rejparent2', 10, good, pdf, 'quarantine', NULL, 'a.pdf'),
                quote_literal(current_setting('e4.b1')), 'NULL'));
    PERFORM pg_temp.must_reject('unknown uploader', pg_temp.ver(d, 100, 'rejparent3', 10, good, pdf, 'quarantine', NULL, 'a.pdf', NULL, gen_random_uuid()));
    -- Display names are 1..255 bytes.
    PERFORM pg_temp.must_reject('empty filename', pg_temp.ver(d, 100, 'rejname0', 10, good, pdf, 'quarantine', NULL, ''));
    PERFORM pg_temp.must_reject('null filename', pg_temp.ver(d, 100, 'rejname1', 10, good, pdf, 'quarantine', NULL, NULL));
    PERFORM pg_temp.must_reject('256-byte filename', pg_temp.ver(d, 100, 'rejname2', 10, good, pdf, 'quarantine', NULL, repeat('a', 252) || '.pdf'));
    PERFORM pg_temp.must_reject('256-byte multibyte filename', pg_temp.ver(d, 100, 'rejname3', 10, good, pdf, 'quarantine', NULL, repeat(E'é', 128)));

    -- Unknown, ambiguous and executable media types never enter the table.
    FOREACH mt IN ARRAY ARRAY['application/zip', 'application/x-msdownload', 'text/html', 'image/svg+xml',
                              'application/octet-stream', 'image/gif', '', 'application/pdf; charset=x',
                              'Application/PDF', 'application/pdf '] LOOP
        i := i + 1;
        PERFORM pg_temp.must_reject('media type ' || quote_literal(mt),
            pg_temp.ver(d, 100, 'rejmime' || i, 10, good, mt, 'quarantine', NULL, 'a.pdf'));
    END LOOP;
    PERFORM pg_temp.must_reject('null media type', pg_temp.ver(d, 100, 'rejmime', 10, good, NULL, 'quarantine', NULL, 'a.pdf'));

    -- State: only quarantine, ready or rejected.
    i := 0;
    FOREACH mt IN ARRAY ARRAY['pending', 'clean', 'Ready', 'released', 'quarantined', ''] LOOP
        i := i + 1;
        PERFORM pg_temp.must_reject('state ' || quote_literal(mt),
            pg_temp.ver(d, 100, 'rejstate' || i, 10, good, pdf, mt, statement_timestamp(), 'a.pdf'));
    END LOOP;
    PERFORM pg_temp.must_reject('null state', pg_temp.ver(d, 100, 'rejstate', 10, good, pdf, NULL, NULL, 'a.pdf'));

    -- Fail closed: a scan timestamp exists exactly when the version has left quarantine.
    PERFORM pg_temp.must_reject('ready without scan time', pg_temp.ver(d, 100, 'rejscan0', 10, good, pdf, 'ready', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('rejected without scan time', pg_temp.ver(d, 100, 'rejscan1', 10, good, pdf, 'rejected', NULL, 'a.pdf'));
    PERFORM pg_temp.must_reject('quarantine with scan time', pg_temp.ver(d, 100, 'rejscan2', 10, good, pdf, 'quarantine', statement_timestamp(), 'a.pdf'));
    PERFORM pg_temp.must_reject('infinite scan time', pg_temp.ver(d, 100, 'rejscan3', 10, good, pdf, 'ready', 'infinity', 'a.pdf'));
    PERFORM pg_temp.must_reject('negative infinite scan time', pg_temp.ver(d, 100, 'rejscan4', 10, good, pdf, 'ready', '-infinity', 'a.pdf'));
    PERFORM pg_temp.must_reject('negative scan attempts',
        format('UPDATE document_versions SET scan_attempts = -1 WHERE document_id = %L AND number = 1', d));

    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> n THEN
        RAISE EXCEPTION 'a rejected insert left a version behind';
    END IF;
    IF EXISTS (SELECT FROM document_versions WHERE document_id = d AND (state <> 'quarantine' OR available)) THEN
        RAISE EXCEPTION 'a new version was released or available before a scan';
    END IF;
END
$$;

-- Object keys are server-generated opaque identifiers, never original names or
-- paths. A hostile display name is stored as text only.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    good bytea := pg_temp.h('cd');
    pdf text := 'application/pdf';
    k text;
    i integer := 0;
BEGIN
    EXECUTE pg_temp.doc(d, current_setting('e4.p1')::uuid, 'billing');
    EXECUTE pg_temp.ver(d, 1, '0c1d2e3f-opaque-key', 10, good, pdf, 'quarantine', NULL, '../../etc/passwd.pdf');
    EXECUTE pg_temp.ver(d, 2, 'opaque2', 10, good, pdf, 'quarantine', NULL, E'line\nbreak "quoted" \\ back.pdf');
    IF (SELECT filename FROM document_versions WHERE document_id = d AND number = 1) <> '../../etc/passwd.pdf' THEN
        RAISE EXCEPTION 'display name was altered or lost';
    END IF;
    IF (SELECT filename FROM document_versions WHERE document_id = d AND number = 2) <> E'line\nbreak "quoted" \\ back.pdf' THEN
        RAISE EXCEPTION 'display name with control characters was altered';
    END IF;
    FOREACH k IN ARRAY ARRAY['../escape', 'a/../b', '/absolute', E'back\\slash', 'a/./b', '..', '.', 'plan.pdf',
                             'a b', ' ', E'abc\n', E'abc\t', '%2e%2e%2f', 'a:b', 'a*b', E'café', E'ключ',
                             'https:' || '//host/key', 'C:escape'] LOOP
        i := i + 1;
        PERFORM pg_temp.must_reject('object key ' || quote_literal(k),
            pg_temp.ver(d, 10 + i, k, 10, good, pdf, 'quarantine', NULL, 'a.pdf'));
    END LOOP;
    -- Reservations (the durable key written before remote I/O) follow the same rules.
    EXECUTE format('INSERT INTO document_uploads (object_key, backend_id) VALUES (%L, %L)', 'reserve1', current_setting('e4.b1'));
    PERFORM pg_temp.must_reject('duplicate reservation',
        format('INSERT INTO document_uploads (object_key, backend_id) VALUES (%L, %L)', 'reserve1', current_setting('e4.b2')));
    PERFORM pg_temp.must_reject('reservation with unknown backend',
        format('INSERT INTO document_uploads (object_key, backend_id) VALUES (%L, %L)', 'reserve2', gen_random_uuid()));
    FOREACH k IN ARRAY ARRAY['', '../x', 'a/b', 'a.b', repeat('k', 129)] LOOP
        PERFORM pg_temp.must_reject('reservation key ' || quote_literal(k),
            format('INSERT INTO document_uploads (object_key, backend_id) VALUES (%L, %L)', k, current_setting('e4.b1')));
    END LOOP;
    -- Publication binds the reserved key, then drops the reservation.
    EXECUTE pg_temp.ver(d, 3, 'reserve1', 10, good, pdf, 'quarantine', NULL, 'a.pdf');
    DELETE FROM document_uploads WHERE object_key = 'reserve1';
    IF EXISTS (SELECT FROM document_uploads WHERE object_key = 'reserve1') THEN
        RAISE EXCEPTION 'reservation survived publication';
    END IF;
    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 3 THEN
        RAISE EXCEPTION 'a rejected key left a version behind';
    END IF;
END
$$;

-- Versions are immutable except for the scan transition, retirement, scan
-- bookkeeping and the per-version backend switch used by migration. Bytes
-- metadata can never be overwritten, repointed or reassigned.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    d2 uuid := gen_random_uuid();
    v uuid;
    col text;
    good bytea := pg_temp.h('ee');
BEGIN
    EXECUTE pg_temp.doc(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.doc(d2, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver(d, 1, 'imm1', 10, good, 'application/pdf', 'quarantine', NULL, 'a.pdf');
    SELECT id INTO v FROM document_versions WHERE document_id = d;
    FOREACH col IN ARRAY ARRAY[
        'object_key = ''immother''', 'size = 11', 'sha256 = decode(repeat(''ff'', 32), ''hex'')',
        'filename = ''b.pdf''', 'mime = ''image/png''', 'number = 2', 'created_at = created_at + interval ''1 day''',
        format('document_id = %L', d2), format('created_by = %L', current_setting('e4.staff2')),
        'id = gen_random_uuid()'] LOOP
        PERFORM pg_temp.must_reject('update ' || col, format('UPDATE document_versions SET %s WHERE id = %L', col, v));
    END LOOP;
    PERFORM pg_temp.must_reject('delete version', format('DELETE FROM document_versions WHERE id = %L', v));
    IF (SELECT state || size || object_key || number FROM document_versions WHERE id = v) <> 'quarantine10imm11' THEN
        RAISE EXCEPTION 'immutable fields changed';
    END IF;

    -- Per-version location: a version may move to another known backend with the
    -- same key and bytes; an unknown backend is refused.
    PERFORM pg_temp.must_reject('switch to unknown backend',
        format('UPDATE document_versions SET backend_id = %L WHERE id = %L', gen_random_uuid(), v));
    PERFORM pg_temp.must_reject('null backend',
        format('UPDATE document_versions SET backend_id = NULL WHERE id = %L', v));
    EXECUTE format('UPDATE document_versions SET backend_id = %L WHERE id = %L', current_setting('e4.b2'), v);
    UPDATE document_versions SET scan_attempts = scan_attempts + 1, scan_after = statement_timestamp() + interval '1 minute' WHERE id = v;
    IF (SELECT backend_id::text || object_key || size || encode(sha256, 'hex') FROM document_versions WHERE id = v)
       <> current_setting('e4.b2') || 'imm110' || encode(good, 'hex') THEN
        RAISE EXCEPTION 'backend switch changed the bytes metadata';
    END IF;
END
$$;

-- Scan transitions: release only on a clean result with a timestamp. Rejected
-- and ready are final for the exact bytes; no version can go back to
-- quarantine or from rejected to ready. A rejected replacement never displaces
-- the earlier ready version.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    good bytea := pg_temp.h('aa');
    pdf text := 'application/pdf';
    v1 uuid;
    v2 uuid;
    v3 uuid;
    stamp timestamptz;
BEGIN
    EXECUTE pg_temp.doc(d, current_setting('e4.p1')::uuid, 'proposal');
    EXECUTE pg_temp.ver(d, 1, 'scan1', 10, good, pdf, 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(d, 2, 'scan2', 10, good, pdf, 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(d, 3, 'scan3', 10, good, pdf, 'quarantine', NULL, 'a.pdf');
    SELECT id INTO v1 FROM document_versions WHERE document_id = d AND number = 1;
    SELECT id INTO v2 FROM document_versions WHERE document_id = d AND number = 2;
    SELECT id INTO v3 FROM document_versions WHERE document_id = d AND number = 3;

    -- Scanner outage or malformed result: nothing changes, quarantine stays intact.
    PERFORM pg_temp.must_reject('ready without a scan timestamp', format('UPDATE document_versions SET state = ''ready'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('rejected without a scan timestamp', format('UPDATE document_versions SET state = ''rejected'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('unknown state', format('UPDATE document_versions SET state = ''clean'', scanned_at = now() WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('infinite scan time',
        format('UPDATE document_versions SET state = ''ready'', scanned_at = ''infinity'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('scan time while quarantined', format('UPDATE document_versions SET scanned_at = now() WHERE id = %L', v1));
    IF (SELECT state FROM document_versions WHERE id = v1) <> 'quarantine' THEN
        RAISE EXCEPTION 'failed release changed state';
    END IF;

    -- Clean result releases version 1. A rejected replacement (version 2) must not displace it.
    UPDATE document_versions SET state = 'ready', scanned_at = statement_timestamp() WHERE id = v1;
    UPDATE document_versions SET state = 'rejected', scanned_at = statement_timestamp() WHERE id = v2;
    IF NOT (SELECT state = 'ready' AND scanned_at IS NOT NULL AND available FROM document_versions WHERE id = v1)
       OR NOT (SELECT state = 'rejected' AND NOT available FROM document_versions WHERE id = v2) THEN
        RAISE EXCEPTION 'rejected replacement displaced the ready version';
    END IF;
    SELECT scanned_at INTO stamp FROM document_versions WHERE id = v1;

    -- A late result cannot reopen or rewrite terminal states.
    PERFORM pg_temp.must_reject('rejected becomes ready',
        format('UPDATE document_versions SET state = ''ready'', scanned_at = now() WHERE id = %L', v2));
    PERFORM pg_temp.must_reject('rejected returns to quarantine',
        format('UPDATE document_versions SET state = ''quarantine'', scanned_at = NULL WHERE id = %L', v2));
    PERFORM pg_temp.must_reject('ready returns to quarantine',
        format('UPDATE document_versions SET state = ''quarantine'', scanned_at = NULL WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('late rejection of a ready version',
        format('UPDATE document_versions SET state = ''rejected'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('ready scan time rewritten',
        format('UPDATE document_versions SET scanned_at = scanned_at + interval ''1 hour'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('rejected scan time rewritten',
        format('UPDATE document_versions SET scanned_at = scanned_at + interval ''1 hour'' WHERE id = %L', v2));
    PERFORM pg_temp.must_reject('ready scan time cleared', format('UPDATE document_versions SET scanned_at = NULL WHERE id = %L', v1));
    IF (SELECT scanned_at FROM document_versions WHERE id = v1) <> stamp THEN
        RAISE EXCEPTION 'ready scan time changed';
    END IF;
    -- Version 3 was never scanned: it stays in quarantine, unreleased and unavailable.
    IF NOT (SELECT state = 'quarantine' AND scanned_at IS NULL AND NOT available FROM document_versions WHERE id = v3) THEN
        RAISE EXCEPTION 'an unscanned version left quarantine';
    END IF;
END
$$;

-- Version history: a later version with the same name keeps the earlier one
-- intact, ready and available while the newer one is still in quarantine.
DO $$
DECLARE
    d uuid := gen_random_uuid();
BEGIN
    EXECUTE pg_temp.doc(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver(d, 1, 'hist1', 100, pg_temp.h('11'), 'application/pdf', 'quarantine', NULL, 'same-name.pdf');
    UPDATE document_versions SET state = 'ready', scanned_at = statement_timestamp() WHERE document_id = d AND number = 1;
    EXECUTE pg_temp.ver(d, 2, 'hist2', 200, pg_temp.h('22'), 'application/pdf', 'quarantine', NULL, 'same-name.pdf');
    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 2
       OR (SELECT size FROM document_versions WHERE document_id = d AND number = 1) <> 100
       OR (SELECT sha256 FROM document_versions WHERE document_id = d AND number = 1) <> pg_temp.h('11')
       OR (SELECT object_key FROM document_versions WHERE document_id = d AND number = 1) <> 'hist1'
       OR NOT (SELECT state = 'ready' AND available FROM document_versions WHERE document_id = d AND number = 1)
       OR (SELECT state FROM document_versions WHERE document_id = d AND number = 2) <> 'quarantine' THEN
        RAISE EXCEPTION 'second version altered the first';
    END IF;
END
$$;

-- Retirement is per version, one-way, and never a delete. It keeps every
-- version and the document, and removes only that version from availability.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    v1 uuid;
    v2 uuid;
    v3 uuid;
    retired timestamptz;
BEGIN
    EXECUTE pg_temp.doc(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver(d, 1, 'ret1', 10, pg_temp.h('44'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(d, 2, 'ret2', 10, pg_temp.h('45'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(d, 3, 'ret3', 10, pg_temp.h('46'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    SELECT id INTO v1 FROM document_versions WHERE document_id = d AND number = 1;
    SELECT id INTO v2 FROM document_versions WHERE document_id = d AND number = 2;
    SELECT id INTO v3 FROM document_versions WHERE document_id = d AND number = 3;
    UPDATE document_versions SET state = 'ready', scanned_at = statement_timestamp() WHERE id IN (v1, v2);

    UPDATE document_versions SET retired_at = statement_timestamp() WHERE id = v1;
    UPDATE document_versions SET retired_at = statement_timestamp() WHERE id = v3;
    SELECT retired_at INTO retired FROM document_versions WHERE id = v1;
    IF NOT (SELECT state = 'ready' AND NOT available AND retired_at IS NOT NULL FROM document_versions WHERE id = v1) THEN
        RAISE EXCEPTION 'a retired version stayed available or lost its history';
    END IF;
    IF NOT (SELECT state = 'ready' AND available AND retired_at IS NULL FROM document_versions WHERE id = v2) THEN
        RAISE EXCEPTION 'retiring one version affected another';
    END IF;
    IF NOT (SELECT state = 'quarantine' AND NOT available FROM document_versions WHERE id = v3) THEN
        RAISE EXCEPTION 'retiring a quarantined version changed its state';
    END IF;

    PERFORM pg_temp.must_reject('un-retire', format('UPDATE document_versions SET retired_at = NULL WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('retirement time rewritten',
        format('UPDATE document_versions SET retired_at = retired_at + interval ''1 hour'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('infinite retirement time', format('UPDATE document_versions SET retired_at = ''infinity'' WHERE id = %L', v2));
    PERFORM pg_temp.must_reject('delete retired version', format('DELETE FROM document_versions WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('delete document with versions', format('DELETE FROM documents WHERE id = %L', d));
    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 3
       OR (SELECT retired_at FROM document_versions WHERE id = v1) <> retired THEN
        RAISE EXCEPTION 'retirement removed or changed history';
    END IF;
END
$$;

-- Evidence (E5 hand-off): only a ready, unretired version of a proposal document
-- in the same project can be referenced, and a referenced version cannot be
-- retired, so a concurrent retirement and reference cannot both succeed.
DO $$
DECLARE
    pr uuid := gen_random_uuid();
    op uuid := gen_random_uuid();
    other uuid := gen_random_uuid();
    ready uuid;
    quarantined uuid;
    rejected uuid;
    retired uuid;
    free uuid;
    foreign_ready uuid;
    decision uuid := gen_random_uuid();
BEGIN
    EXECUTE pg_temp.doc(pr, current_setting('e4.p1')::uuid, 'proposal');
    EXECUTE pg_temp.doc(op, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.doc(other, current_setting('e4.p2')::uuid, 'proposal');
    EXECUTE pg_temp.ver(pr, 1, 'evi1', 10, pg_temp.h('51'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(pr, 2, 'evi2', 10, pg_temp.h('52'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(pr, 3, 'evi3', 10, pg_temp.h('53'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(pr, 4, 'evi4', 10, pg_temp.h('54'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(pr, 5, 'evi5', 10, pg_temp.h('55'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(op, 1, 'evi6', 10, pg_temp.h('56'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    EXECUTE pg_temp.ver(other, 1, 'evi7', 10, pg_temp.h('57'), 'application/pdf', 'quarantine', NULL, 'a.pdf');
    SELECT id INTO ready FROM document_versions WHERE document_id = pr AND number = 1;
    SELECT id INTO quarantined FROM document_versions WHERE document_id = pr AND number = 2;
    SELECT id INTO rejected FROM document_versions WHERE document_id = pr AND number = 3;
    SELECT id INTO retired FROM document_versions WHERE document_id = pr AND number = 4;
    SELECT id INTO free FROM document_versions WHERE document_id = pr AND number = 5;
    SELECT id INTO foreign_ready FROM document_versions WHERE document_id = other;
    UPDATE document_versions SET state = 'ready', scanned_at = statement_timestamp()
     WHERE id IN (ready, retired, free, foreign_ready) OR document_id = op;
    UPDATE document_versions SET state = 'rejected', scanned_at = statement_timestamp() WHERE id = rejected;
    UPDATE document_versions SET retired_at = statement_timestamp() WHERE id = retired;

    PERFORM pg_temp.must_reject('evidence on a quarantined version',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, %L)',
               current_setting('e4.p1'), pr, quarantined));
    PERFORM pg_temp.must_reject('evidence on a rejected version',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, %L)',
               current_setting('e4.p1'), pr, rejected));
    PERFORM pg_temp.must_reject('evidence on a retired version',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, %L)',
               current_setting('e4.p1'), pr, retired));
    PERFORM pg_temp.must_reject('evidence from an operational document',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, (SELECT id FROM document_versions WHERE document_id = %L))',
               current_setting('e4.p1'), op, op));
    PERFORM pg_temp.must_reject('evidence from another project',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, %L)',
               current_setting('e4.p1'), other, foreign_ready));
    PERFORM pg_temp.must_reject('evidence naming a version of another document',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (gen_random_uuid(), %L, %L, %L)',
               current_setting('e4.p1'), pr, foreign_ready));
    PERFORM pg_temp.must_reject('evidence with a non-proposal category',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id, category) VALUES (gen_random_uuid(), %L, %L, %L, ''billing'')',
               current_setting('e4.p1'), pr, ready));
    PERFORM pg_temp.must_reject('evidence marked unavailable',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id, available) VALUES (gen_random_uuid(), %L, %L, %L, false)',
               current_setting('e4.p1'), pr, ready));
    IF EXISTS (SELECT FROM document_evidence WHERE document_id IN (pr, op, other)) THEN
        RAISE EXCEPTION 'a rejected reference left evidence behind';
    END IF;

    EXECUTE format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (%L, %L, %L, %L)',
                   decision, current_setting('e4.p1'), pr, ready);
    PERFORM pg_temp.must_reject('duplicate decision',
        format('INSERT INTO document_evidence (decision_id, project_id, document_id, version_id) VALUES (%L, %L, %L, %L)',
               decision,current_setting('e4.p1'), pr, free));
    PERFORM pg_temp.must_reject('retire a referenced version',
        format('UPDATE document_versions SET retired_at = statement_timestamp() WHERE id = %L', ready));
    IF NOT (SELECT available AND retired_at IS NULL FROM document_versions WHERE id = ready) THEN
        RAISE EXCEPTION 'a rejected retirement changed the referenced version';
    END IF;
    -- An unreferenced ready version of the same document can still be retired.
    UPDATE document_versions SET retired_at = statement_timestamp() WHERE id = free;
    IF (SELECT available FROM document_versions WHERE id = free) THEN
        RAISE EXCEPTION 'retirement did not remove availability';
    END IF;
END
$$;

-- Isolation: a version belongs to exactly one project and office. Identical
-- bytes in two projects are two unrelated objects with distinct keys.
DO $$
DECLARE
    d1 uuid := gen_random_uuid();
    d2 uuid := gen_random_uuid();
    h bytea := pg_temp.h('33');
BEGIN
    EXECUTE pg_temp.doc(d1, current_setting('e4.p1')::uuid, 'billing');
    EXECUTE pg_temp.doc(d2, current_setting('e4.p2')::uuid, 'billing');
    EXECUTE pg_temp.ver(d1, 1, 'iso1', 10, h, 'application/pdf', 'quarantine', NULL, 'inv.pdf');
    EXECUTE pg_temp.ver(d2, 1, 'iso2', 10, h, 'application/pdf', 'quarantine', NULL, 'inv.pdf');
    PERFORM pg_temp.must_reject('same object key across projects',
        pg_temp.ver(d2, 2, 'iso1', 10, h, 'application/pdf', 'quarantine', NULL, 'inv.pdf'));
    PERFORM pg_temp.must_reject('version for a document in another project cannot be moved',
        format('UPDATE document_versions SET document_id = %L WHERE document_id = %L', d2, d1));
    IF (SELECT count(DISTINCT p.office_id)
          FROM document_versions v JOIN documents d ON d.id = v.document_id JOIN projects p ON p.id = d.project_id
         WHERE v.object_key IN ('iso1', 'iso2')) <> 2 THEN
        RAISE EXCEPTION 'office scope was lost';
    END IF;
    IF (SELECT count(*) FROM documents d JOIN projects p ON p.id = d.project_id WHERE d.office_id <> p.office_id) <> 0 THEN
        RAISE EXCEPTION 'a document disagrees with its project office';
    END IF;
END
$$;

-- Storage backends: one location per live backend, one primary, credentials
-- rotated in place, retirement only when disabled and without credentials.
DO $$
DECLARE
    a uuid := gen_random_uuid();
    c uuid := gen_random_uuid();
    l uuid := gen_random_uuid();
    r uuid := gen_random_uuid();
    s3 text := 'INSERT INTO storage_backends (id, name, kind, endpoint, bucket, credentials, enabled) VALUES (%L, ''S3 %s'', ''s3'', %L, %L, ''\x0102'', true)';
    k text;
    i integer := 0;
BEGIN
    UPDATE storage_backends SET is_primary = false WHERE is_primary;
    EXECUTE format(s3, a, 'A', 'objects.example.invalid', 'bkt');
    EXECUTE format(s3, c, 'C', 'objects.example.invalid', 'other');
    EXECUTE format('INSERT INTO storage_backends (id, name, kind, bucket) VALUES (%L, repeat(''n'', 100), ''local'', ''fx-name'')', l);
    -- A rejected row never appears.
    PERFORM pg_temp.must_reject('empty name', 'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), '''', ''local'', ''v-name0'')');
    PERFORM pg_temp.must_reject('101-character name', 'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), repeat(''n'', 101), ''local'', ''v-name1'')');
    PERFORM pg_temp.must_reject('unknown kind', 'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), ''K'', ''gcs'', ''v-kind'')');
    PERFORM pg_temp.must_reject('null kind', 'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), ''K'', NULL, ''v-kind2'')');
    PERFORM pg_temp.must_reject('null bucket', 'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), ''K'', ''local'', NULL)');
    PERFORM pg_temp.must_reject('unknown health', 'INSERT INTO storage_backends (id, name, kind, bucket, health) VALUES (gen_random_uuid(), ''K'', ''local'', ''v-health'', ''ok'')');
    PERFORM pg_temp.must_reject('primary but disabled', 'INSERT INTO storage_backends (id, name, kind, bucket, is_primary) VALUES (gen_random_uuid(), ''K'', ''local'', ''v-primary'', true)');
    PERFORM pg_temp.must_reject('s3 without credentials',
        'INSERT INTO storage_backends (id, name, kind, endpoint, bucket) VALUES (gen_random_uuid(), ''K'', ''s3'', ''objects.example.invalid'', ''v-creds'')');
    -- Duplicate live locations, including case and trailing-slash variants.
    FOREACH k IN ARRAY ARRAY['objects.example.invalid', 'OBJECTS.Example.Invalid', 'objects.example.invalid/', 'objects.example.invalid//'] LOOP
        i := i + 1;
        PERFORM pg_temp.must_reject('duplicate location ' || quote_literal(k), format(s3, gen_random_uuid(), 'dup' || i, k, 'bkt'));
    END LOOP;
    PERFORM pg_temp.must_reject('duplicate local location',
        'INSERT INTO storage_backends (id, name, kind, bucket) VALUES (gen_random_uuid(), ''K'', ''local'', ''fx-a'')');
    EXECUTE format(s3, gen_random_uuid(), 'other host', 'other.example.invalid', 'bkt');

    -- One primary at a time.
    UPDATE storage_backends SET is_primary = true WHERE id = a;
    PERFORM pg_temp.must_reject('second primary', format('UPDATE storage_backends SET is_primary = true WHERE id = %L', c));
    PERFORM pg_temp.must_reject('disable the primary', format('UPDATE storage_backends SET enabled = false WHERE id = %L', a));
    UPDATE storage_backends SET is_primary = false WHERE id = a;
    UPDATE storage_backends SET is_primary = true WHERE id = c;

    -- Credentials rotate in place; the identity and coordinates stay.
    UPDATE storage_backends SET credentials = '\x0304' WHERE id = a;
    IF (SELECT (endpoint, bucket, credentials) FROM storage_backends WHERE id = a) IS DISTINCT FROM ROW('objects.example.invalid'::text, 'bkt'::text, '\x0304'::bytea) THEN
        RAISE EXCEPTION 'rotation changed the location';
    END IF;

    -- Retirement requires a disabled backend without credentials, then frees the location.
    PERFORM pg_temp.must_reject('retire while enabled', format('UPDATE storage_backends SET retired_at = statement_timestamp() WHERE id = %L', a));
    PERFORM pg_temp.must_reject('retire with credentials',
        format('UPDATE storage_backends SET enabled = false, retired_at = statement_timestamp() WHERE id = %L', a));
    UPDATE storage_backends SET enabled = false, credentials = NULL, retired_at = statement_timestamp() WHERE id = a;
    EXECUTE format(s3, r, 'R', 'objects.example.invalid', 'bkt');

    -- A backend that holds a version, job, retained source or orphan cannot be deleted.
    PERFORM pg_temp.must_reject('delete a backend that holds versions', format('DELETE FROM storage_backends WHERE id = %L', current_setting('e4.b1')));
    EXECUTE format('INSERT INTO storage_orphans (backend_id, object_key, created_at) VALUES (%L, ''orphan1'', statement_timestamp())', l);
    PERFORM pg_temp.must_reject('delete a backend that holds orphans', format('DELETE FROM storage_backends WHERE id = %L', l));
    PERFORM pg_temp.must_reject('duplicate orphan',
        format('INSERT INTO storage_orphans (backend_id, object_key, created_at) VALUES (%L, ''orphan1'', statement_timestamp())', c));
    PERFORM pg_temp.must_reject('orphan on unknown backend',
        format('INSERT INTO storage_orphans (backend_id, object_key, created_at) VALUES (%L, ''orphan2'', statement_timestamp())', gen_random_uuid()));
END
$$;

-- Migration jobs: distinct, known endpoints, bounded progress, one unfinished
-- job per source, journalled retained sources.
DO $$
DECLARE
    b1 uuid := current_setting('e4.b1')::uuid;
    b2 uuid := current_setting('e4.b2')::uuid;
    j uuid := gen_random_uuid();
    j2 uuid := gen_random_uuid();
    s text;
BEGIN
    EXECUTE format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (%L, %L, %L, 3)', j, b1, b2);
    IF (SELECT state = 'running' AND completed = 0 AND attempts = 0 FROM storage_jobs WHERE id = j) IS NOT TRUE THEN
        RAISE EXCEPTION 'a new job must start running with no progress';
    END IF;
    IF (SELECT attempts IS NULL FROM storage_jobs WHERE id = j) IS NOT FALSE THEN
        RAISE EXCEPTION 'a new job must not have NULL attempts';
    END IF;
    PERFORM pg_temp.must_reject('source equals destination',
        format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (gen_random_uuid(), %L, %L, 3)', b2, b2));
    PERFORM pg_temp.must_reject('unknown source',
        format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (gen_random_uuid(), %L, %L, 3)', gen_random_uuid(), b2));
    PERFORM pg_temp.must_reject('unknown destination',
        format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (gen_random_uuid(), %L, %L, 3)', b2, gen_random_uuid()));
    PERFORM pg_temp.must_reject('empty job',
        format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (gen_random_uuid(), %L, %L, 0)', b2, b1));
    PERFORM pg_temp.must_reject('unknown job state',
        format('INSERT INTO storage_jobs (id, source, destination, total, state) VALUES (gen_random_uuid(), %L, %L, 3, ''done'')', b2, b1));
    PERFORM pg_temp.must_reject('second unfinished job for one source',
        format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (gen_random_uuid(), %L, %L, 3)', b1, b2));
    PERFORM pg_temp.must_reject('progress beyond total', format('UPDATE storage_jobs SET completed = 4 WHERE id = %L', j));
    PERFORM pg_temp.must_reject('negative progress', format('UPDATE storage_jobs SET completed = -1 WHERE id = %L', j));
    PERFORM pg_temp.must_reject('negative attempts', format('UPDATE storage_jobs SET attempts = -1 WHERE id = %L', j));

    FOREACH s IN ARRAY ARRAY['paused', 'failed', 'running'] LOOP
        EXECUTE format('UPDATE storage_jobs SET state = %L, attempts = attempts + 1, failure = %L WHERE id = %L',
                       s, CASE WHEN s = 'failed' THEN 'verification mismatch' ELSE '' END, j);
    END LOOP;
    -- Retained sources are journalled once per job and object.
    EXECUTE format('INSERT INTO storage_retained (backend_id, object_key, job_id) VALUES (%L, ''ret-a'', %L)', b1, j);
    PERFORM pg_temp.must_reject('duplicate retained source',
        format('INSERT INTO storage_retained (backend_id, object_key, job_id) VALUES (%L, ''ret-a'', %L)', b1, j));
    PERFORM pg_temp.must_reject('retained source for unknown job',
        format('INSERT INTO storage_retained (backend_id, object_key, job_id) VALUES (%L, ''ret-b'', %L)', b1, gen_random_uuid()));
    PERFORM pg_temp.must_reject('retained source on unknown backend',
        format('INSERT INTO storage_retained (backend_id, object_key, job_id) VALUES (%L, ''ret-c'', %L)', gen_random_uuid(), j));
    PERFORM pg_temp.must_reject('delete a job with retained sources', format('DELETE FROM storage_jobs WHERE id = %L', j));
    -- A finished job releases its source for the next run.
    EXECUTE format('UPDATE storage_jobs SET state = ''complete'', completed = total WHERE id = %L', j);
    EXECUTE format('INSERT INTO storage_jobs (id, source, destination, total) VALUES (%L, %L, %L, 1)', j2, b1, b2);
END
$$;

-- Office grants alone confer no storage access. Only an explicit storage
-- administrator row does, and the singleton settings row cannot be duplicated.
DO $$
DECLARE
    admins_before bigint := (SELECT count(*) FROM storage_administrators);
BEGIN
    INSERT INTO role_grants (office_id, staff_id, role_code)
    VALUES (current_setting('e4.office1')::uuid, current_setting('e4.staff')::uuid, 'administrator');
    IF (SELECT count(*) FROM storage_administrators) <> admins_before
       OR EXISTS (SELECT FROM storage_administrators WHERE staff_id = current_setting('e4.staff')::uuid) THEN
        RAISE EXCEPTION 'an office role granted storage administration';
    END IF;
    INSERT INTO storage_administrators (staff_id) VALUES (current_setting('e4.staff2')::uuid);
    PERFORM pg_temp.must_reject('duplicate storage administrator',
        format('INSERT INTO storage_administrators (staff_id) VALUES (%L)', current_setting('e4.staff2')));
    PERFORM pg_temp.must_reject('unknown storage administrator',
        format('INSERT INTO storage_administrators (staff_id) VALUES (%L)', gen_random_uuid()));
    PERFORM pg_temp.must_reject('second settings row', 'INSERT INTO storage_settings (singleton) VALUES (true)');
    PERFORM pg_temp.must_reject('false settings row', 'INSERT INTO storage_settings (singleton) VALUES (false)');
    PERFORM pg_temp.must_reject('settings version 0', 'UPDATE storage_settings SET version = 0');
END
$$;

ROLLBACK;
SQL
}

usage() {
    printf 'usage: %s [--emit-sql]\n' "${0##*/}" >&2
}

case "${1:-}" in
    --emit-sql)
        if (($# != 1)); then
            usage
            exit 2
        fi
        emit_sql
        exit 0
        ;;
    "")
        if (($# != 0)); then
            usage
            exit 2
        fi
        ;;
    *)
        usage
        exit 2
        ;;
esac

fail() {
    printf 'FAIL: %s\n' "$1" >&2
    exit 1
}

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
self="${BASH_SOURCE[0]}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# --- Sanity of the emitted SQL (no database) -------------------------------
bash "$self" --emit-sql >"$work/first.sql" 2>"$work/first.err" || fail '--emit-sql exited with an error'
[[ ! -s "$work/first.err" ]] || fail '--emit-sql wrote to stderr'
[[ -s "$work/first.sql" ]] || fail '--emit-sql produced no SQL'
bash "$self" --emit-sql >"$work/second.sql"
cmp -s "$work/first.sql" "$work/second.sql" || fail '--emit-sql is not deterministic'

grep -Ev '^[[:space:]]*(--.*)?$' "$work/first.sql" >"$work/code.sql" || true
[[ "$(head -n 1 "$work/code.sql")" == 'BEGIN;' ]] || fail 'SQL must start with BEGIN;'
[[ "$(tail -n 1 "$work/code.sql")" == 'ROLLBACK;' ]] || fail 'SQL must end with ROLLBACK;'
count() { grep -E -c "$@" "$work/code.sql" || true; }
[[ "$(count '^BEGIN;$')" == 1 ]] || fail 'expected exactly one BEGIN;'
[[ "$(count '^ROLLBACK;$')" == 1 ]] || fail 'expected exactly one ROLLBACK;'
[[ "$(count -i -e '(^|[^A-Za-z_])(COMMIT|PREPARE TRANSACTION)')" == 0 ]] || fail 'SQL must not commit'
[[ "$(count '^[[:space:]]*[\]')" == 0 ]] || fail 'SQL must not contain psql meta-commands'
dollars="$(grep -o '\$\$' "$work/code.sql" | wc -l)"
((dollars % 2 == 0)) || fail 'unbalanced dollar quotes'
if grep -Eiq 'https?://|\b(dblink|COPY|pg_read_file|lo_import)\b' "$work/code.sql"; then
    fail 'SQL must not reach outside the database'
fi
if bash "$self" --bogus >/dev/null 2>&1; then
    fail 'an unknown option must be rejected'
fi

# --- Static contract checks against the implementation ---------------------
# They read only committed repository files.

# Statement-per-line view of a SQL file with comments removed.
statements() { sed -e 's/--.*$//' "$1" | tr '\n' ' ' | tr ';' '\n'; }

migration_for() {
    local f hit=""
    for f in "$root"/db/migrations/*.sql; do
        if grep -Eqi "CREATE[[:space:]]+TABLE[[:space:]]+(public\\.)?$1([[:space:]]|\\()" "$f"; then
            hit="$f"
        fi
    done
    printf '%s' "$hit"
}
migration_number() {
    local b="${1##*/}"
    [[ "$b" =~ ^([0-9]{5})_.*\.sql$ ]] || fail "migration name $b is not NNNNN_name.sql"
    printf '%d' "$((10#${BASH_REMATCH[1]}))"
}

backends_mig="$(migration_for storage_backends)"
jobs_mig="$(migration_for storage_jobs)"
docs_mig="$(migration_for documents)"
versions_mig="$(migration_for document_versions)"
[[ -n "$backends_mig" ]] || fail 'no db/migrations file creates storage_backends'
[[ -n "$jobs_mig" ]] || fail 'no db/migrations file creates storage_jobs'
[[ -n "$docs_mig" ]] || fail 'no db/migrations file creates documents'
[[ -n "$versions_mig" ]] || fail 'no db/migrations file creates document_versions'
backends_n="$(migration_number "$backends_mig")"
jobs_n="$(migration_number "$jobs_mig")"
docs_n="$(migration_number "$docs_mig")"
versions_n="$(migration_number "$versions_mig")"
((backends_n > 3 && docs_n > 3)) || fail 'storage and document migrations must follow 00003 and not edit earlier migrations'
((backends_n <= jobs_n)) || fail 'storage_jobs must not precede storage_backends'
((backends_n <= versions_n && backends_n <= docs_n)) || fail 'documents must not precede the storage_backends they reference'
((docs_n <= versions_n)) || fail 'document_versions must not precede documents'
dupes="$(for f in "$root"/db/migrations/*.sql; do
    b="${f##*/}"
    printf '%s\n' "${b%%_*}"
done | sort | uniq -d)"
[[ -z "$dupes" ]] || fail "duplicate migration numbers: $dupes"
for f in "$root"/db/migrations/*.sql; do
    grep -q '^-- +goose Up' "$f" || fail "${f##*/} lacks -- +goose Up"
    grep -q '^-- +goose Down' "$f" || fail "${f##*/} lacks -- +goose Down"
done

# Every table and function a migration creates must be removed by its Down, so
# goose reset followed by up works.
: >"$work/up.all"
for mig in "$backends_mig" "$jobs_mig" "$docs_mig" "$versions_mig"; do
    sed -n '/^-- +goose Up/,/^-- +goose Down/p' "$mig" >"$work/up.one"
    sed -n '/^-- +goose Down/,$p' "$mig" >"$work/down.one"
    cat "$work/up.one" >>"$work/up.all"
    statements "$work/down.one" >"$work/down.stmts"
    while IFS= read -r t; do
        [[ -n "$t" ]] || continue
        grep -Ei '^[[:space:]]*DROP[[:space:]]+TABLE' "$work/down.stmts" | grep -Eqi "(^|[^a-z_0-9])${t}([^a-z_0-9]|$)" ||
            fail "${mig##*/} Down does not drop table $t"
    done < <(grep -Eio 'CREATE[[:space:]]+TABLE[[:space:]]+(public\.)?[a-z_0-9]+' "$work/up.one" | awk '{print $NF}' | sed 's/^public\.//')
    while IFS= read -r fn; do
        [[ -n "$fn" ]] || continue
        grep -Ei '^[[:space:]]*DROP[[:space:]]+FUNCTION' "$work/down.stmts" | grep -Eqi "(^|[^a-z_0-9])${fn}([^a-z_0-9]|$)" ||
            fail "${mig##*/} Down does not drop function $fn"
    done < <(grep -Eio 'CREATE[[:space:]]+(OR[[:space:]]+REPLACE[[:space:]]+)?FUNCTION[[:space:]]+[a-z_0-9]+' "$work/up.one" | awk '{print $NF}')
done
up="$(cat "$work/up.all")"

# Data rules from docs/database.md F09 and ADR 0005 must be enforced by the database.
for token in "'operational'" "'proposal'" "'billing'" "'quarantine'" "'ready'" "'rejected'" \
    'application/pdf' 'image/jpeg' 'image/png' "'local'" "'s3'" 'storage_retained' 'storage_orphans' \
    'storage_administrators' 'document_uploads' 'document_evidence'; do
    grep -qF -- "$token" <<<"$up" || fail "migrations lack $token"
done
grep -Eqi 'octet_length\(sha256\)[[:space:]]*=[[:space:]]*32' <<<"$up" || fail 'migration must require a 32-byte sha256'
grep -Eqi 'size[[:space:]]+BETWEEN[[:space:]]+1[[:space:]]+AND[[:space:]]+26214400|size[[:space:]]*>[[:space:]]*0' <<<"$up" || fail 'migration must bound the size'
grep -Eq '26214400' <<<"$up" || fail 'migration must enforce the 25 MiB limit'
grep -Eqi 'object_key[^,]*UNIQUE|UNIQUE[^;]*\(object_key\)|UNIQUE[[:space:]]+INDEX[^;]*\(object_key\)' <<<"$up" || fail 'object_key must be unique'
grep -Eqi 'UNIQUE[^;]*\(document_id,[[:space:]]*number\)|PRIMARY[[:space:]]+KEY[[:space:]]*\(document_id,[[:space:]]*number\)' <<<"$up" || fail '(document_id, number) must be unique'
grep -Eqi 'object_key[[:space:]]*~' <<<"$up" || fail 'object keys must be restricted to an opaque alphabet'
grep -Eqi 'scanned_at' <<<"$up" || fail 'migration lacks scanned_at'
grep -Eqi 'CREATE[[:space:]]+TRIGGER[^;]*ON[[:space:]]+document_versions' <<<"$up" || fail 'immutable version history needs a trigger'
grep -Eqi 'CREATE[[:space:]]+TRIGGER[^;]*ON[[:space:]]+documents' <<<"$up" || fail 'immutable document identity needs a trigger'
grep -Eqi 'UNIQUE[^;]*INDEX[^;]*ON[[:space:]]+storage_backends[^;]*is_primary' <<<"$up" || fail 'exactly one primary backend must be enforced'
grep -Eqi 'UNIQUE[^;]*INDEX[^;]*ON[[:space:]]+storage_jobs[^;]*source' <<<"$up" || fail 'one unfinished migration job per source must be enforced'
grep -Eqi 'REVOKE[[:space:]]+ALL[^;]*(documents|document_versions)[^;]*FROM[[:space:]]+PUBLIC' <<<"$up" || fail 'migration must revoke PUBLIC access to document tables'

# Runtime privileges: runtime never deletes document history, never edits bytes
# metadata or location coordinates and never releases bytes (the scanner and the
# release operation hold separate privileges, N06).
runtime="$root/db/runtime.sql"
[[ -f "$runtime" ]] || fail 'db/runtime.sql is missing'
statements "$runtime" >"$work/runtime.stmts"
grep -Eqi 'document' "$work/runtime.stmts" || fail 'runtime grants nothing on documents'
grep -Eqi 'storage_backends' "$work/runtime.stmts" || fail 'runtime grants nothing on storage_backends'

if grep -Eqi '(^|[^a-z_])(TO[[:space:]]+PUBLIC|WITH[[:space:]]+GRANT[[:space:]]+OPTION|ALL[[:space:]]+(TABLES|FUNCTIONS|SEQUENCES)|ALTER[[:space:]]+DEFAULT[[:space:]]+PRIVILEGES|GRANT[[:space:]]+ALL)([^a-z_]|$)' "$work/runtime.stmts"; then
    fail 'runtime must use explicit grants only'
fi
if grep -Eqi 'GRANT[[:space:]]+EXECUTE[^;]*(release|scan)' "$work/runtime.stmts"; then
    fail 'runtime must not execute a scan or release operation'
fi

priv_part() { sed -E 's/[[:space:]]+ON[[:space:]].*$//I' <<<"$1"; }
target_part() { sed -E 's/^.*[[:space:]]ON[[:space:]]+(TABLE[[:space:]]+)?//I; s/[[:space:]]+TO[[:space:]].*$//I' <<<"$1"; }
has_name() { grep -Eqi "(^|[^a-z_0-9])$2([^a-z_0-9]|\$)" <<<"$1"; }

# Table-level destructive privileges are never held on protected tables.
for table in documents document_versions document_evidence storage_backends storage_jobs storage_settings; do
    while IFS= read -r stmt; do
        grep -Eqi '(^|[^a-z_])GRANT[[:space:]]' <<<"$stmt" || continue
        has_name "$(target_part "$stmt")" "$table" || continue
        if grep -Eqi '(^|[^a-z_])(DELETE|TRUNCATE|REFERENCES|TRIGGER|ALL)([^a-z_]|$)' <<<"$(priv_part "$stmt")"; then
            fail "runtime must not hold destructive privileges on $table: $stmt"
        fi
    done <"$work/runtime.stmts"
done

# Only the operator grants system access: runtime reads storage_administrators.
while IFS= read -r stmt; do
    grep -Eqi '(^|[^a-z_])GRANT[[:space:]]' <<<"$stmt" || continue
    has_name "$(target_part "$stmt")" storage_administrators || continue
    if grep -Eqi '(INSERT|UPDATE|DELETE|TRUNCATE|REFERENCES|TRIGGER|ALL)' <<<"$(priv_part "$stmt")"; then
        fail "runtime may only read storage_administrators: $stmt"
    fi
done <"$work/runtime.stmts"

# Column-scoped grants. $1 table, $2 verb, $3 forbidden column alternation, $4 'required' to demand a grant.
check_columns() {
    local table="$1" verb="$2" bad="$3" need="${4:-}" stmt priv cols found=0
    while IFS= read -r stmt; do
        grep -Eqi '(^|[^a-z_])GRANT[[:space:]]' <<<"$stmt" || continue
        has_name "$(target_part "$stmt")" "$table" || continue
        priv="$(priv_part "$stmt")"
        grep -Eqi "(^|[^a-z_])${verb}([^a-z_]|\$)" <<<"$priv" || continue
        found=1
        cols="$(grep -Eio "${verb}[[:space:]]*\([^)]*\)" <<<"$priv" || true)"
        [[ -n "$cols" ]] || fail "runtime holds table-wide $verb on $table: $stmt"
        if grep -Eqi "(^|[^a-z_0-9])($bad)([^a-z_0-9]|\$)" <<<"${cols#*(}"; then
            fail "runtime may $verb a protected column of $table: $stmt"
        fi
    done <"$work/runtime.stmts"
    if [[ "$need" == required && "$found" == 0 ]]; then
        fail "runtime lacks a column-scoped $verb on $table"
    fi
}
# Bytes metadata, scan results and release state are never writable by runtime.
check_columns document_versions UPDATE 'id|document_id|number|filename|mime|object_key|sha256|size|created_by|created_at|state|scanned_at|available|scan_attempts|scan_after'
check_columns document_versions INSERT 'state|scanned_at|retired_at|available|scan_attempts|scan_after|created_at' required
check_columns documents UPDATE 'id|office_id|project_id|category|title'
# Provider coordinates are immutable; only credentials, health and lifecycle change.
check_columns storage_backends UPDATE 'id|kind|endpoint|region|bucket|path_style'
check_columns storage_jobs UPDATE 'id|source|destination|total'
check_columns storage_settings UPDATE 'singleton'

# Scanner and release privileges live in their own grant file with their own role.
mapfile -t scanner_files < <(find "$root/db" -name '*.sql' ! -path '*/migrations/*' ! -path '*/tests/*' ! -path '*/queries/*' \
    ! -path '*/operator/*' ! -name runtime.sql 2>/dev/null | sort)
scanner=""
for f in "${scanner_files[@]}"; do
    if grep -Eqi 'pending_document_scans' "$f" && grep -Eqi 'GRANT' "$f"; then
        scanner="$f"
    fi
done
[[ -n "$scanner" ]] || fail 'no separate scanner/worker grant file under db/ grants on pending_document_scans'

# The scanner reaches versions only through the pending_document_scans
# security-barrier view, which exposes quarantined, unretired rows only.
view_stmt="$(statements "$work/up.all" | grep -Ei 'CREATE[[:space:]]+(OR[[:space:]]+REPLACE[[:space:]]+)?VIEW[[:space:]]+(public\.)?pending_document_scans([[:space:]]|\()' || true)"
[[ -n "$view_stmt" ]] || fail 'migrations lack the pending_document_scans view'
grep -Eqi 'security_barrier[[:space:]]*=[[:space:]]*(true|on)' <<<"$view_stmt" || fail 'pending_document_scans must be a security_barrier view'
grep -Eqi "FROM[[:space:]]+(public\\.)?document_versions[[:space:]]+WHERE" <<<"$view_stmt" || fail 'pending_document_scans must read document_versions with a filter'
grep -Eqi "state[[:space:]]*=[[:space:]]*'quarantine'" <<<"$view_stmt" || fail 'pending_document_scans must expose only quarantined rows'
grep -Eqi 'retired_at[[:space:]]+IS[[:space:]]+NULL' <<<"$view_stmt" || fail 'pending_document_scans must expose only unretired rows'
if grep -Eqi 'WITH[[:space:]]+(CASCADED[[:space:]]+|LOCAL[[:space:]]+)?CHECK[[:space:]]+OPTION|(OR|UNION|LIMIT)[[:space:]]' <<<"${view_stmt#*WHERE}"; then
    fail 'pending_document_scans filter must be a plain conjunction without check option'
fi
view_cols="$(sed -E 's/^.*[[:space:]]AS[[:space:]]+SELECT//I; s/[[:space:]]FROM[[:space:]].*$//I' <<<"$view_stmt")"
if grep -Eqi '\*|(^|[^a-z_0-9])(filename|mime|created_by|created_at|available|office_id)([^a-z_0-9]|$)' <<<"$view_cols"; then
    fail "pending_document_scans exposes columns a scanner does not need: $view_cols"
fi
# Runtime has no path to the view.
if grep -Eqi 'pending_document_scans' "$work/runtime.stmts"; then
    fail 'runtime must not hold privileges on pending_document_scans'
fi
statements "$scanner" >"$work/scanner.stmts"
if grep -Eq ':"?runtime"?' "$work/scanner.stmts" "$scanner"; then
    fail 'scanner grants must not use the runtime role'
fi
if grep -Eqi '(^|[^a-z_])(TO[[:space:]]+PUBLIC|WITH[[:space:]]+GRANT[[:space:]]+OPTION|ALL[[:space:]]+(TABLES|FUNCTIONS|SEQUENCES)|GRANT[[:space:]]+ALL)([^a-z_]|$)' "$work/scanner.stmts"; then
    fail 'scanner must use explicit grants only'
fi
scan_ok=0
while IFS= read -r stmt; do
    grep -Eqi '(^|[^a-z_])GRANT[[:space:]]' <<<"$stmt" || continue
    priv="$(priv_part "$stmt")"
    tgt="$(target_part "$stmt")"
    if has_name "$tgt" document_versions; then
        fail "scanner must not hold any privilege on the underlying document_versions table: $stmt"
    fi
    if grep -Eqi '(^|[^a-z_])(DELETE|TRUNCATE|REFERENCES|TRIGGER|INSERT)([^a-z_]|$)' <<<"$priv" &&
        grep -Eqi '(^|[^a-z_0-9])(documents|document_versions|pending_document_scans|document_evidence|document_uploads|storage_[a-z]+)([^a-z_0-9]|$)' <<<"$tgt"; then
        fail "scanner must not create or delete document or storage rows: $stmt"
    fi
    if has_name "$tgt" pending_document_scans && grep -Eqi '(^|[^a-z_])UPDATE([^a-z_]|$)' <<<"$priv"; then
        cols="$(grep -Eio 'UPDATE[[:space:]]*\([^)]*\)' <<<"$priv" || true)"
        [[ -n "$cols" ]] || fail "scanner holds table-wide UPDATE on pending_document_scans: $stmt"
        if grep -Eqi '(^|[^a-z_0-9])(id|document_id|number|filename|mime|object_key|sha256|size|created_by|created_at|available|retired_at|backend_id)([^a-z_0-9]|$)' <<<"${cols#*(}"; then
            fail "scanner may edit immutable, retirement or location columns: $stmt"
        fi
        grep -Eqi '(^|[^a-z_0-9])state([^a-z_0-9]|$)' <<<"$cols" && grep -Eqi '(^|[^a-z_0-9])scanned_at([^a-z_0-9]|$)' <<<"$cols" && scan_ok=1
    fi
    if grep -Eqi '(^|[^a-z_])EXECUTE([^a-z_]|$)' <<<"$priv" && grep -Eqi 'release|scan' <<<"$tgt"; then
        scan_ok=1
    fi
done <"$work/scanner.stmts"
((scan_ok == 1)) || fail 'scanner must be able to record state and scanned_at together, or execute a release operation'

# Contract: the documented endpoints exist in the OpenAPI source of truth.
spec="$root/api/openapi.yaml"
[[ -f "$spec" ]] || fail 'api/openapi.yaml is missing'
path_block() {
    awk -v re="$1" '
        /^  \/[^[:space:]]*:[[:space:]]*$/ { on = ($0 ~ re) }
        on { print }
        /^[^[:space:]]/ && !/^paths:/ { on = 0 }
    ' "$spec"
}
schema_block() {
    awk -v name="$1" '
        $0 ~ "^    " name ":[[:space:]]*$" { on = 1; print; next }
        on && (/^    [^ ]/ || /^  [^ ]/ || /^[^ ]/) { on = 0 }
        on { print }
    ' "$spec"
}
prefix='/api/v1/offices/[{]officeId[}]/projects/[{]projectId[}]/documents/[{]category[}]'
version_tail='/[{]documentId[}]/[{]versionId[}]'
listing="$(path_block "^  $prefix:[[:space:]]*\$")"
download="$(path_block "^  $prefix$version_tail:[[:space:]]*\$")"
retire="$(path_block "^  $prefix$version_tail/retire:[[:space:]]*\$")"
storage="$(path_block '^  /api/v1/storage:[[:space:]]*$')"
[[ -n "$listing" ]] || fail 'OpenAPI lacks the category-scoped document path'
[[ -n "$download" ]] || fail 'OpenAPI lacks the per-version download path'
[[ -n "$retire" ]] || fail 'OpenAPI lacks the per-version retire path'
[[ -n "$storage" ]] || fail 'OpenAPI lacks /api/v1/storage'

for block in listing download retire storage; do
    if grep -Eq '^[[:space:]]+security:[[:space:]]*\[[[:space:]]*\]' <<<"${!block}"; then
        fail "$block must not opt out of session authentication"
    fi
done
for p in officeId projectId category; do
    grep -Fq "name: $p, in: path, required: true" <<<"$listing" || fail "document path must require $p"
done
for p in officeId projectId category documentId versionId; do
    grep -Fq "name: $p, in: path, required: true" <<<"$download" || fail "download must require $p"
    grep -Fq "name: $p, in: path, required: true" <<<"$retire" || fail "retire must require $p"
done

# Listing and upload (ADR 0004: CSRF, If-Match, Idempotency-Key on every mutation).
grep -Eq '^    get:' <<<"$listing" || fail 'document history must be GET'
grep -Eq '^    post:' <<<"$listing" || fail 'upload must be POST'
grep -Eq "^        '?200'?:" <<<"$listing" || fail 'document history must answer 200'
# Only the POST operation (up to the next operation key) describes the upload.
upload="$(awk '/^    post:/ { on = 1; print; next } on && /^    [^ ]/ { on = 0 } on { print }' <<<"$listing")"
[[ -n "$upload" ]] || fail 'upload POST operation block is empty'
grep -Eq "^        '?202'?:" <<<"$upload" || fail 'upload must answer 202 (quarantine)'
for code in 400 401 403 404 409 412 413 415 422 428 503; do
    grep -Eq "^        '?$code'?:" <<<"$upload" || fail "upload must document $code"
done
grep -Fq 'multipart/form-data' <<<"$upload" || fail 'upload must be bounded multipart'
if grep -Eq '^    (put|patch|delete):' <<<"$listing"; then
    fail 'document history is append-only: no PUT, PATCH or DELETE'
fi
for hdr in X-CSRF-Token If-Match Idempotency-Key; do
    grep -Fq "name: $hdr, in: header, required: true" <<<"$upload" || fail "upload must require $hdr"
    grep -Fq "name: $hdr, in: header, required: true" <<<"$retire" || fail "retire must require $hdr"
    grep -Fq "name: $hdr, in: header, required: true" <<<"$storage" || fail "storage management must require $hdr"
done
form="$(schema_block UploadForm)"
[[ -n "$form" ]] || fail 'OpenAPI lacks UploadForm'
grep -Eq '^        file:' <<<"$form" || fail 'UploadForm lacks file'
grep -Eq '^        title:' <<<"$form" || fail 'UploadForm lacks title'
if grep -Eqi '^        (category|objectKey|object_key|key|path|backend|backendId|sha256|size|mime|state|projectId|officeId):' <<<"$form"; then
    fail 'UploadForm must not let the client choose category, location, digest, state or scope'
fi
grep -Eq 'additionalProperties:[[:space:]]*false' <<<"$form" || fail 'UploadForm must reject unknown fields'

# Download: authorized attachment only, read-only, safe headers documented.
grep -Eq '^    get:' <<<"$download" || fail 'download must be GET'
grep -Eq "^        '?200'?:" <<<"$download" || fail 'download must answer 200'
for code in 400 401 403 404 409 503; do
    grep -Eq "^        '?$code'?:" <<<"$download" || fail "download must document $code"
done
grep -Eqi 'Content-Disposition' <<<"$download" || fail 'download must document Content-Disposition'
grep -Eqi 'X-Content-Type-Options' <<<"$download" || fail 'download must document nosniff'
grep -Eqi 'Cache-Control' <<<"$download" || fail 'download must document no-store'
grep -Fq 'enum: [nosniff]' <<<"$download" || fail 'download must pin nosniff'
grep -Fq 'enum: [no-store]' <<<"$download" || fail 'download must pin no-store'
grep -Fq 'application/octet-stream' <<<"$download" || fail 'download must be an opaque octet stream'
if grep -Eqi 'text/html|image/svg|application/(pdf|json)' <<<"$download"; then
    fail 'download must not declare an active or negotiated content type'
fi
if grep -Eq '^    (put|patch|delete|post):' <<<"$download"; then
    fail 'document content must be read-only'
fi

# Retirement is a per-version POST; no document-level retire or delete exists.
grep -Eq '^    post:' <<<"$retire" || fail 'retire must be POST'
grep -Eq "^        '?200'?:" <<<"$retire" || fail 'retire must answer 200'
if grep -Eq '^    (put|patch|delete|get):' <<<"$retire"; then
    fail 'retire must be a single POST'
fi
if grep -E '^  /.*(retire|documents)' "$spec" | grep -E 'retire' | grep -Evq "versionId[}]/retire:"; then
    fail 'retirement must be addressed to one version'
fi
if grep -E '^  /.*documents' "$spec" | grep -Eqi 'public|customer|share|link|signed|url'; then
    fail 'no public, customer, signed-link or sharing document path is approved'
fi

# Storage management: system administrators only; secrets are write-only.
grep -Eq '^    get:' <<<"$storage" || fail 'storage status must be GET'
grep -Eq '^    post:' <<<"$storage" || fail 'storage management must be POST'
cmd="$(schema_block StorageCommand)"
[[ -n "$cmd" ]] || fail 'OpenAPI lacks StorageCommand'
[[ "$(grep -Ec 'writeOnly:[[:space:]]*true' <<<"$cmd")" -ge 2 ]] || fail 'access and secret keys must be write-only'
for action in create rotate probe enable disable primary retire migrate pause resume retry; do
    grep -Eq "enum:.*[[ ,]${action}[],]" <<<"$cmd" || fail "StorageCommand lacks action $action"
done
for name in StorageBackend MigrationJob StorageStatus DocumentVersion DocumentHistory DocumentResult; do
    [[ -n "$(schema_block "$name")" ]] || fail "OpenAPI lacks $name"
done
if schema_block StorageBackend | grep -Eqi '^        [a-z]*(accessKey|secret|credential|password|token)[a-z]*:'; then
    fail 'StorageBackend must not expose secrets'
fi
if schema_block DocumentVersion | grep -Eqi '^        (objectKey|object_key|key|backend|backendId|bucket|endpoint|location|path|url|href|sha256):'; then
    fail 'DocumentVersion must not expose storage identifiers'
fi
grep -Eq '^        storageAdmin:' "$spec" || fail 'Employee must expose the explicit storageAdmin flag'

# The generated server interface is in step with the contract.
gen="$root/internal/httpapi/api.gen.go"
[[ -f "$gen" ]] || fail 'internal/httpapi/api.gen.go is missing'
for op in listDocuments uploadDocument downloadDocument retireDocument getStorage manageStorage; do
    grep -Fq "operationId: $op" "$spec" || fail "OpenAPI lacks operation $op"
    cap="${op^}"
    grep -Fq "$cap" "$gen" || fail "generated server lacks $cap: regenerate from api/openapi.yaml"
done

# Server code: no direct static serving, headers are set once by the middleware
# in server.go before any response, and the download handler uses attachment.
mapfile -t go_files < <(find "$root/internal" "$root/cmd" -name '*.go' ! -name '*_test.go' ! -name '*.gen.go' 2>/dev/null | sort)
((${#go_files[@]} > 0)) || fail 'no Go sources found'
if grep -Eln 'http\.(FileServer|ServeFile|Dir)\(' "${go_files[@]}" >"$work/static.out" 2>/dev/null && [[ -s "$work/static.out" ]]; then
    fail "direct file serving is forbidden: $(tr '\n' ' ' <"$work/static.out")"
fi

server="$root/internal/httpapi/server.go"
[[ -f "$server" ]] || fail 'internal/httpapi/server.go is missing'
awk '
    /func \(s \*server\) ServeHTTP/ { on = 1 }
    on && /"Cache-Control"[[:space:]]*,[[:space:]]*"no-store"/ { c = NR }
    on && /"X-Content-Type-Options"[[:space:]]*,[[:space:]]*"nosniff"/ { n = NR }
    on && /fail\(/ && !f { f = NR }
    END { exit !(c && n && f && c < f && n < f) }
' "$server" || fail 'server.go ServeHTTP must set no-store and nosniff before any response'
# internal/employee serves compiled public web assets with its own cache policy;
# the no-store rule covers API middleware and handlers only.
api_go=()
for f in "${go_files[@]}"; do
    [[ "$f" == "$root/internal/employee/"* ]] || api_go+=("$f")
done
((${#api_go[@]} > 0)) || fail 'no API Go sources found'
if grep -En 'Cache-Control' "${api_go[@]}" | grep -Evq 'no-store'; then
    fail 'a handler sets a Cache-Control value other than no-store'
fi
if grep -Eq '\.Del\("(Cache-Control|X-Content-Type-Options)"' "${api_go[@]}"; then
    fail 'a handler removes a protective header'
fi
if grep -Eq 'X-Content-Type-Options"[[:space:]]*,[[:space:]]*"[^n]' "${api_go[@]}"; then
    fail 'a handler weakens X-Content-Type-Options'
fi
mapfile -t disposition < <(grep -l 'Content-Disposition' "${go_files[@]}" || true)
((${#disposition[@]} > 0)) || fail 'no download handler sets Content-Disposition'
for f in "${disposition[@]}"; do
    grep -qi 'attachment' "$f" || fail "${f#"$root"/} lacks the attachment disposition"
    if grep -Eqi 'inline' "$f"; then
        fail "${f#"$root"/} must not serve inline"
    fi
    grep -Eq 'FormatMediaType|filename\*' "$f" || fail "${f#"$root"/} must encode the filename safely"
    grep -Fq 'application/octet-stream' "$f" || fail "${f#"$root"/} must serve an opaque content type"
done

# Storage adapters: AWS SDK for Go v2 only, exclusive writes, confined
# filesystem, dial-time address validation and no redirects (ADR 0005).
mapfile -t mods < <(find "$root" -maxdepth 2 -name go.mod ! -path '*/node_modules/*' 2>/dev/null)
((${#mods[@]} > 0)) || fail 'no go.mod found'
grep -Fq 'github.com/aws/aws-sdk-go-v2' "${mods[@]}" || fail 'S3 adapter must use the AWS SDK for Go v2'
if grep -Eq 'github.com/aws/aws-sdk-go[[:space:]]' "${mods[@]}"; then
    fail 'the legacy AWS SDK for Go v1 is not approved'
fi
mapfile -t storage_go < <(find "$root/internal/storage" -name '*.go' ! -name '*_test.go' 2>/dev/null | sort)
((${#storage_go[@]} > 0)) || fail 'no internal/storage sources found'
grep -Eq 'CheckRedirect' "${storage_go[@]}" || fail 'storage client must refuse redirects'
grep -Eq 'ErrUseLastResponse' "${storage_go[@]}" || fail 'storage client must not follow redirects'
grep -Eq 'DialContext|Control:' "${storage_go[@]}" || fail 'storage client must validate resolved addresses at dial time'
grep -Eq 'O_EXCL' "${storage_go[@]}" || fail 'filesystem writes must create exclusive files'
grep -Eq 'IfNoneMatch' "${storage_go[@]}" || fail 'S3 writes must never overwrite an object'

printf 'documents acceptance checks passed\n'
