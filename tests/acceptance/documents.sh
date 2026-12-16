#!/usr/bin/env bash

# Acceptance tests for E4 private project documents (F09, N05), the A4 storage
# contract (immutable private versions, fail-closed quarantine) and the ADR 0004
# transaction rules that apply to them.
#
# Derived only from docs/functional.md F09, docs/technical.md N04-N06,
# docs/database.md F09, docs/surveyos.dbml and docs/proposals/0005-documents.md.
# A4/ADR 0005 is still "Proposed" in docs/decisions.md; see the completion report
# for the discrepancies. No requirement names S3 or a local path layout, so the
# suite asserts storage-neutral properties only: opaque, unique, non-path keys,
# immutable bytes metadata and no direct access.
#
# Two modes, like numbering.sh:
#   documents.sh --emit-sql   Print the transactional SQL, and nothing else, to
#                             stdout. A disposable PostgreSQL 19 gate runs it as
#                             postgres with psql -X -v ON_ERROR_STOP=1 on a
#                             database migrated with the document migration.
#   documents.sh              Offline checks, no database and no network:
#                             sanity of the emitted SQL, then static contract
#                             checks of the migration, runtime grants, OpenAPI
#                             contract and download header handling.
#
# Before the implementation exists the offline mode is expected to fail at the
# static contract checks (no documents migration, no OpenAPI paths); the
# emitted SQL sanity checks pass.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E4 private document acceptance. Run as postgres on a migrated database.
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

-- Optional office_id column: include it when the schema scopes rows by office.
CREATE FUNCTION pg_temp.office_cols(tbl text, project uuid, OUT cols text, OUT vals text)
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM information_schema.columns
                WHERE table_schema = 'public' AND table_name = tbl AND column_name = 'office_id') THEN
        cols := 'office_id, ';
        vals := format('(SELECT office_id FROM projects WHERE id = %L), ', project);
    ELSE
        cols := '';
        vals := '';
    END IF;
END
$$;

CREATE FUNCTION pg_temp.doc_sql(doc uuid, project uuid, category text) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    o record;
BEGIN
    SELECT * INTO o FROM pg_temp.office_cols('documents', project);
    RETURN format('INSERT INTO documents (%sid, project_id, category, title) VALUES (%s%L, %L, %L, %L)',
                  o.cols, o.vals, doc, project, category, 'Boundary record');
END
$$;

-- One document version. Every argument is a SQL literal expression.
CREATE FUNCTION pg_temp.ver_sql(doc uuid, rev text, key text, size text, digest text,
                                mtype text, st text, scanned text, orig text) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    o record;
BEGIN
    SELECT * INTO o FROM pg_temp.office_cols('document_versions',
        (SELECT project_id FROM documents WHERE id = doc));
    RETURN format('INSERT INTO document_versions (%sid, document_id, revision, uploaded_by, uploaded_at, '
                  'object_key, original_name, size_bytes, sha256, media_type, status, scanned_at) '
                  'VALUES (%sgen_random_uuid(), %L, %s, %L, statement_timestamp(), %s, %s, %s, %s, %s, %s, %s)',
                  o.cols, o.vals, doc, rev, current_setting('e4.staff'),
                  key, orig, size, digest, mtype, st, scanned);
END
$$;

-- Synthetic fixture: two offices, one uploader, one project in each.
DO $$
DECLARE
    u uuid := gen_random_uuid();
    s uuid := gen_random_uuid();
    n uuid := gen_random_uuid();
    m uuid := gen_random_uuid();
    c1 uuid := gen_random_uuid();
    c2 uuid := gen_random_uuid();
    p1 uuid := gen_random_uuid();
    p2 uuid := gen_random_uuid();
BEGIN
    INSERT INTO users (id) VALUES (u);
    INSERT INTO staff (id, user_id, display_name) VALUES (s, u, 'Doc Uploader');
    INSERT INTO offices (id, code, name, time_zone) VALUES (n, 'DN', 'Docs North', 'America/New_York'),
                                                           (m, 'DS', 'Docs South', 'America/New_York');
    INSERT INTO memberships (office_id, staff_id) VALUES (n, s), (m, s);
    INSERT INTO clients (id, office_id, kind, name) VALUES (c1, n, 'person', 'Fixture N'), (c2, m, 'person', 'Fixture S');
    INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address)
    VALUES (p1, n, c1, allocate_job_number(false), 'Doc job N', 'Survey', 'Fixture'),
           (p2, m, c2, allocate_job_number(false), 'Doc job S', 'Survey', 'Fixture');
    PERFORM set_config('e4.staff', s::text, true);
    PERFORM set_config('e4.p1', p1::text, true);
    PERFORM set_config('e4.p2', p2::text, true);
END
$$;

-- Contract: the tables exist, are closed to roles without grants and the
-- runtime role cannot be PUBLIC-readable (private bytes metadata, N02/N05).
DO $$
DECLARE
    denied boolean;
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['documents', 'document_versions'] LOOP
        IF to_regclass(t) IS NULL THEN
            RAISE EXCEPTION 'table % does not exist', t;
        END IF;
    END LOOP;
    CREATE ROLE e4_acceptance_probe NOLOGIN;
    FOREACH t IN ARRAY ARRAY['documents', 'document_versions'] LOOP
        IF has_table_privilege('e4_acceptance_probe', t, 'SELECT, INSERT, UPDATE, DELETE') THEN
            RAISE EXCEPTION 'unprivileged role has access to %', t;
        END IF;
    END LOOP;
    SET LOCAL ROLE e4_acceptance_probe;
    denied := false;
    BEGIN
        PERFORM count(*) FROM document_versions;
    EXCEPTION WHEN insufficient_privilege THEN
        denied := true;
    END;
    RESET ROLE;
    IF NOT denied THEN
        RAISE EXCEPTION 'unprivileged role read document_versions';
    END IF;
END
$$;

-- Category: only operational, proposal or billing (never customer-visible).
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    c text;
BEGIN
    FOREACH c IN ARRAY ARRAY['operational', 'proposal', 'billing'] LOOP
        EXECUTE pg_temp.doc_sql(gen_random_uuid(), p, c);
    END LOOP;
    FOREACH c IN ARRAY ARRAY['public', 'customer', '', 'Operational', 'billing ', 'evidence'] LOOP
        PERFORM pg_temp.must_reject('category ' || quote_literal(c), pg_temp.doc_sql(gen_random_uuid(), p, c));
    END LOOP;
    PERFORM pg_temp.must_reject('null category',
        format('INSERT INTO documents (id, project_id, category, title) VALUES (gen_random_uuid(), %L, NULL, ''x'')', p));
    PERFORM pg_temp.must_reject('unknown project',
        pg_temp.doc_sql(gen_random_uuid(), gen_random_uuid(), 'operational'));
END
$$;

-- Category is immutable once the document exists.
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    d uuid := gen_random_uuid();
BEGIN
    EXECUTE pg_temp.doc_sql(d, p, 'proposal');
    PERFORM pg_temp.must_reject('category change',
        format('UPDATE documents SET category = ''operational'' WHERE id = %L', d));
    PERFORM pg_temp.must_reject('project change',
        format('UPDATE documents SET project_id = %L WHERE id = %L', current_setting('e4.p2'), d));
    IF (SELECT category FROM documents WHERE id = d) <> 'proposal' THEN
        RAISE EXCEPTION 'category changed';
    END IF;
END
$$;

-- Version metadata boundaries and valid shapes.
DO $$
DECLARE
    p uuid := current_setting('e4.p1')::uuid;
    d uuid := gen_random_uuid();
    good text := 'decode(repeat(''ab'', 32), ''hex'')';
    mt text;
    i integer := 0;
BEGIN
    EXECUTE pg_temp.doc_sql(d, p, 'operational');

    -- Allowed media types: PDF, JPEG, PNG. A new document starts in quarantine.
    FOREACH mt IN ARRAY ARRAY['application/pdf', 'image/jpeg', 'image/png'] LOOP
        i := i + 1;
        EXECUTE pg_temp.ver_sql(d, i::text, quote_literal('k-valid-' || i), '1024', good,
                                quote_literal(mt), '''quarantine''', 'NULL', '''plan.pdf''');
    END LOOP;
    -- Size boundaries: one byte and the 25 MiB limit are accepted.
    EXECUTE pg_temp.ver_sql(d, '4', '''k-size-min''', '1', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    EXECUTE pg_temp.ver_sql(d, '5', '''k-size-max''', '26214400', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');

    -- Rejected shapes. Each must leave nothing behind.
    PERFORM pg_temp.must_reject('size 0', pg_temp.ver_sql(d, '10', '''k-b1''', '0', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('negative size', pg_temp.ver_sql(d, '10', '''k-b2''', '-1', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('null size', pg_temp.ver_sql(d, '10', '''k-b3''', 'NULL', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('31-byte digest', pg_temp.ver_sql(d, '10', '''k-b4''', '10', 'decode(repeat(''ab'', 31), ''hex'')', '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('33-byte digest', pg_temp.ver_sql(d, '10', '''k-b5''', '10', 'decode(repeat(''ab'', 33), ''hex'')', '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('null digest', pg_temp.ver_sql(d, '10', '''k-b6''', '10', 'NULL', '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('revision 0', pg_temp.ver_sql(d, '0', '''k-b7''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('duplicate revision', pg_temp.ver_sql(d, '1', '''k-b8''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('duplicate object key', pg_temp.ver_sql(d, '11', '''k-valid-1''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('null object key', pg_temp.ver_sql(d, '11', 'NULL', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('empty object key', pg_temp.ver_sql(d, '11', '''''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    PERFORM pg_temp.must_reject('unknown document', pg_temp.ver_sql(gen_random_uuid(), '11', '''k-b9''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));

    -- Unknown, ambiguous and executable media types never enter the table.
    FOREACH mt IN ARRAY ARRAY['application/zip', 'application/x-msdownload', 'text/html', 'image/svg+xml',
                              'application/octet-stream', 'image/gif', '', 'application/pdf; charset=x'] LOOP
        PERFORM pg_temp.must_reject('media type ' || quote_literal(mt),
            pg_temp.ver_sql(d, '12', quote_literal('k-mt-' || mt), '10', good, quote_literal(mt), '''quarantine''', 'NULL', '''a.pdf'''));
    END LOOP;
    PERFORM pg_temp.must_reject('null media type', pg_temp.ver_sql(d, '12', '''k-mt-null''', '10', good, 'NULL', '''quarantine''', 'NULL', '''a.pdf'''));

    -- Status: only quarantine, ready or rejected.
    FOREACH mt IN ARRAY ARRAY['pending', 'clean', 'Ready', 'released', ''] LOOP
        PERFORM pg_temp.must_reject('status ' || quote_literal(mt),
            pg_temp.ver_sql(d, '13', quote_literal('k-st-' || mt), '10', good, '''application/pdf''', quote_literal(mt), 'NULL', '''a.pdf'''));
    END LOOP;
    PERFORM pg_temp.must_reject('null status', pg_temp.ver_sql(d, '13', '''k-st-null''', '10', good, '''application/pdf''', 'NULL', 'NULL', '''a.pdf'''));

    -- Fail closed: ready needs a scan timestamp, and cannot be inserted unscanned.
    PERFORM pg_temp.must_reject('ready without scan time',
        pg_temp.ver_sql(d, '14', '''k-rdy-1''', '10', good, '''application/pdf''', '''ready''', 'NULL', '''a.pdf'''));

    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 5 THEN
        RAISE EXCEPTION 'a rejected insert left a version behind';
    END IF;
END
$$;

-- Object keys are server-generated opaque identifiers, never original names or
-- paths. A hostile display name is stored as text only.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    good text := 'decode(repeat(''cd'', 32), ''hex'')';
    k text;
    i integer := 0;
BEGIN
    EXECUTE pg_temp.doc_sql(d, current_setting('e4.p1')::uuid, 'billing');
    EXECUTE pg_temp.ver_sql(d, '1', '''0c1d2e3f-opaque-key''', '10', good, '''application/pdf''', '''quarantine''', 'NULL',
                            quote_literal('../../etc/passwd.pdf'));
    IF (SELECT original_name FROM document_versions WHERE document_id = d) <> '../../etc/passwd.pdf' THEN
        RAISE EXCEPTION 'display name was altered or lost';
    END IF;
    FOREACH k IN ARRAY ARRAY['../escape', 'a/../b', '/absolute', E'back\\slash', 'a/./b'] LOOP
        i := i + 1;
        PERFORM pg_temp.must_reject('object key ' || quote_literal(k),
            pg_temp.ver_sql(d, (10 + i)::text, quote_literal(k), '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf'''));
    END LOOP;
    PERFORM pg_temp.must_reject('object key equals original name',
        pg_temp.ver_sql(d, '20', '''same.pdf''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''same.pdf'''));
END
$$;

-- Versions are immutable except for the scan transition. Bytes metadata can
-- never be overwritten, repointed or reassigned.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    d2 uuid := gen_random_uuid();
    v uuid;
    col text;
    good text := 'decode(repeat(''ee'', 32), ''hex'')';
BEGIN
    EXECUTE pg_temp.doc_sql(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.doc_sql(d2, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver_sql(d, '1', '''k-imm-1''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    SELECT id INTO v FROM document_versions WHERE document_id = d;
    FOREACH col IN ARRAY ARRAY[
        'object_key = ''k-imm-other''', 'size_bytes = 11', 'sha256 = decode(repeat(''ff'', 32), ''hex'')',
        'original_name = ''b.pdf''', 'media_type = ''image/png''', 'revision = 2', 'uploaded_at = now() + interval ''1 day''',
        format('document_id = %L', d2), format('uploaded_by = %L', gen_random_uuid())] LOOP
        PERFORM pg_temp.must_reject('update ' || col, format('UPDATE document_versions SET %s WHERE id = %L', col, v));
    END LOOP;
    PERFORM pg_temp.must_reject('delete version', format('DELETE FROM document_versions WHERE id = %L', v));
    IF (SELECT status || size_bytes || object_key FROM document_versions WHERE id = v) <> 'quarantine10k-imm-1' THEN
        RAISE EXCEPTION 'immutable fields changed';
    END IF;
END
$$;

-- Scan transitions: release only on a clean result with a timestamp.
-- Rejected and ready are final for the exact bytes; no version can go back to
-- quarantine or from rejected to ready.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    good text := 'decode(repeat(''aa'', 32), ''hex'')';
    v1 uuid;
    v2 uuid;
    v3 uuid;
BEGIN
    EXECUTE pg_temp.doc_sql(d, current_setting('e4.p1')::uuid, 'proposal');
    EXECUTE pg_temp.ver_sql(d, '1', '''k-scan-1''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    EXECUTE pg_temp.ver_sql(d, '2', '''k-scan-2''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    EXECUTE pg_temp.ver_sql(d, '3', '''k-scan-3''', '10', good, '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    SELECT id INTO v1 FROM document_versions WHERE document_id = d AND revision = 1;
    SELECT id INTO v2 FROM document_versions WHERE document_id = d AND revision = 2;
    SELECT id INTO v3 FROM document_versions WHERE document_id = d AND revision = 3;

    -- Scanner outage: nothing changes, quarantine stays intact (no timestamp, no release).
    PERFORM pg_temp.must_reject('ready without a scan timestamp',
        format('UPDATE document_versions SET status = ''ready'' WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('unknown status',
        format('UPDATE document_versions SET status = ''clean'', scanned_at = now() WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('infinite scan time',
        format('UPDATE document_versions SET status = ''ready'', scanned_at = ''infinity'' WHERE id = %L', v1));
    IF (SELECT status FROM document_versions WHERE id = v1) <> 'quarantine' THEN
        RAISE EXCEPTION 'failed release changed status';
    END IF;

    -- Clean result releases revision 1. A rejected replacement (revision 2) must not
    -- displace it.
    UPDATE document_versions SET status = 'ready', scanned_at = statement_timestamp() WHERE id = v1;
    UPDATE document_versions SET status = 'rejected' WHERE id = v2;
    IF (SELECT status FROM document_versions WHERE id = v1) <> 'ready'
       OR (SELECT scanned_at FROM document_versions WHERE id = v1) IS NULL
       OR (SELECT status FROM document_versions WHERE id = v2) <> 'rejected' THEN
        RAISE EXCEPTION 'rejected replacement displaced the ready version';
    END IF;

    -- A late result for an older revision cannot reopen terminal states.
    PERFORM pg_temp.must_reject('rejected becomes ready',
        format('UPDATE document_versions SET status = ''ready'', scanned_at = now() WHERE id = %L', v2));
    PERFORM pg_temp.must_reject('ready returns to quarantine',
        format('UPDATE document_versions SET status = ''quarantine'', scanned_at = NULL WHERE id = %L', v1));
    PERFORM pg_temp.must_reject('ready scan time rewritten',
        format('UPDATE document_versions SET scanned_at = scanned_at + interval ''1 hour'' WHERE id = %L', v1));
    -- Revision 3 was never scanned: it stays in quarantine and unreleased.
    IF (SELECT status FROM document_versions WHERE id = v3) <> 'quarantine'
       OR (SELECT scanned_at FROM document_versions WHERE id = v3) IS NOT NULL THEN
        RAISE EXCEPTION 'an unscanned version left quarantine';
    END IF;
END
$$;

-- Version history: a second version with the same name keeps the first intact.
DO $$
DECLARE
    d uuid := gen_random_uuid();
    h1 text := 'decode(repeat(''11'', 32), ''hex'')';
    h2 text := 'decode(repeat(''22'', 32), ''hex'')';
BEGIN
    EXECUTE pg_temp.doc_sql(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver_sql(d, '1', '''k-hist-1''', '100', h1, '''application/pdf''', '''quarantine''', 'NULL', '''same-name.pdf''');
    UPDATE document_versions SET status = 'ready', scanned_at = statement_timestamp() WHERE document_id = d AND revision = 1;
    EXECUTE pg_temp.ver_sql(d, '2', '''k-hist-2''', '200', h2, '''application/pdf''', '''quarantine''', 'NULL', '''same-name.pdf''');
    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 2
       OR (SELECT size_bytes FROM document_versions WHERE document_id = d AND revision = 1) <> 100
       OR (SELECT sha256 FROM document_versions WHERE document_id = d AND revision = 1) <> decode(repeat('11', 32), 'hex')
       OR (SELECT status FROM document_versions WHERE document_id = d AND revision = 1) <> 'ready'
       OR (SELECT status FROM document_versions WHERE document_id = d AND revision = 2) <> 'quarantine' THEN
        RAISE EXCEPTION 'second version altered the first';
    END IF;
END
$$;

-- Isolation: a version belongs to exactly one project and office. Documents of
-- two offices stay distinguishable, and identical bytes in two projects are two
-- unrelated objects with distinct keys.
DO $$
DECLARE
    d1 uuid := gen_random_uuid();
    d2 uuid := gen_random_uuid();
    h text := 'decode(repeat(''33'', 32), ''hex'')';
BEGIN
    EXECUTE pg_temp.doc_sql(d1, current_setting('e4.p1')::uuid, 'billing');
    EXECUTE pg_temp.doc_sql(d2, current_setting('e4.p2')::uuid, 'billing');
    EXECUTE pg_temp.ver_sql(d1, '1', '''k-iso-1''', '10', h, '''application/pdf''', '''quarantine''', 'NULL', '''inv.pdf''');
    EXECUTE pg_temp.ver_sql(d2, '1', '''k-iso-2''', '10', h, '''application/pdf''', '''quarantine''', 'NULL', '''inv.pdf''');
    PERFORM pg_temp.must_reject('same object key across projects',
        pg_temp.ver_sql(d2, '2', '''k-iso-1''', '10', h, '''application/pdf''', '''quarantine''', 'NULL', '''inv.pdf'''));
    IF (SELECT count(DISTINCT p.office_id)
          FROM document_versions v JOIN documents d ON d.id = v.document_id JOIN projects p ON p.id = d.project_id
         WHERE v.object_key IN ('k-iso-1', 'k-iso-2')) <> 2 THEN
        RAISE EXCEPTION 'office scope was lost';
    END IF;
END
$$;

-- Retirement is a state change, never a delete, and keeps every version.
DO $$
DECLARE
    d uuid := gen_random_uuid();
BEGIN
    EXECUTE pg_temp.doc_sql(d, current_setting('e4.p1')::uuid, 'operational');
    EXECUTE pg_temp.ver_sql(d, '1', '''k-ret-1''', '10', 'decode(repeat(''44'', 32), ''hex'')',
                            '''application/pdf''', '''quarantine''', 'NULL', '''a.pdf''');
    UPDATE documents SET retired_at = statement_timestamp(), version = version + 1 WHERE id = d;
    PERFORM pg_temp.must_reject('delete document with versions', format('DELETE FROM documents WHERE id = %L', d));
    IF (SELECT count(*) FROM document_versions WHERE document_id = d) <> 1 THEN
        RAISE EXCEPTION 'retirement removed a version';
    END IF;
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
# Expected to fail until E4 lands: they read only committed repository files.

# Statement-per-line view of a SQL file with comments removed.
statements() { sed -e 's/--.*$//' "$1" | tr '\n' ' ' | tr ';' '\n'; }

# Migration: a new, uniquely numbered goose migration creates both tables.
migration=""
for f in "$root"/db/migrations/*.sql; do
    if grep -Eqi 'CREATE[[:space:]]+TABLE[[:space:]]+(public\.)?document_versions' "$f"; then
        migration="$f"
    fi
done
[[ -n "$migration" ]] || fail 'no db/migrations file creates document_versions'
base="${migration##*/}"
[[ "$base" =~ ^([0-9]{5})_.*\.sql$ ]] || fail "migration name $base is not NNNNN_name.sql"
number="${BASH_REMATCH[1]}"
((10#$number > 3)) || fail 'documents migration must follow 00003 and not edit earlier migrations'
dupes="$(for f in "$root"/db/migrations/*.sql; do b="${f##*/}"; printf '%s\n' "${b%%_*}"; done | sort | uniq -d)"
[[ -z "$dupes" ]] || fail "duplicate migration numbers: $dupes"
for f in "$root"/db/migrations/*.sql; do
    grep -q '^-- +goose Up' "$f" || fail "${f##*/} lacks -- +goose Up"
    grep -q '^-- +goose Down' "$f" || fail "${f##*/} lacks -- +goose Down"
done

up="$(sed -n '/^-- +goose Up/,/^-- +goose Down/p' "$migration")"
down="$(sed -n '/^-- +goose Down/,$p' "$migration")"
grep -Eqi 'CREATE[[:space:]]+TABLE[[:space:]]+(public\.)?documents[[:space:]]*\(' <<<"$up" || fail 'migration Up lacks documents'
grep -Eqi 'DROP[[:space:]]+TABLE[^;]*document_versions' <<<"$down" || fail 'migration Down must drop document_versions'
grep -Eqi 'DROP[[:space:]]+TABLE[^;]*[[:space:],]documents|DROP[[:space:]]+TABLE[[:space:]]+documents' <<<"$down" || fail 'migration Down must drop documents'

# Data rules from docs/database.md F09 must be enforced by the database.
for token in "'operational'" "'proposal'" "'billing'" "'quarantine'" "'ready'" "'rejected'" \
    'application/pdf' 'image/jpeg' 'image/png'; do
    grep -qF -- "$token" <<<"$up" || fail "migration lacks $token"
done
grep -Eqi 'octet_length\(sha256\)[[:space:]]*=[[:space:]]*32' <<<"$up" || fail 'migration must require a 32-byte sha256'
grep -Eqi 'size_bytes[[:space:]]*>[[:space:]]*0' <<<"$up" || fail 'migration must require positive size'
grep -Eqi 'object_key[^,]*UNIQUE|UNIQUE[^;]*\(object_key\)|UNIQUE[[:space:]]+INDEX[^;]*\(object_key\)' <<<"$up" || fail 'object_key must be unique'
grep -Eqi 'UNIQUE[^;]*\(document_id,[[:space:]]*revision\)|PRIMARY[[:space:]]+KEY[[:space:]]*\(document_id,[[:space:]]*revision\)' <<<"$up" || fail '(document_id, revision) must be unique'
grep -Eqi 'scanned_at' <<<"$up" || fail 'migration lacks scanned_at'
grep -Eqi 'TRIGGER' <<<"$up" || fail 'immutable version history needs a trigger'
grep -Eqi 'REVOKE[[:space:]]+ALL[^;]*(documents|document_versions)[^;]*FROM[[:space:]]+PUBLIC' <<<"$up" || fail 'migration must revoke PUBLIC access to document tables'

# Runtime privileges: runtime never deletes, never edits bytes metadata and never
# releases bytes (scanner and release operation are separate privileges, N06).
runtime="$root/db/runtime.sql"
[[ -f "$runtime" ]] || fail 'db/runtime.sql is missing'
statements "$runtime" >"$work/runtime.stmts"
grep -Eqi 'document' "$work/runtime.stmts" || fail 'runtime grants nothing on documents'
while IFS= read -r stmt; do
    grep -Eqi 'GRANT' <<<"$stmt" || continue
    grep -Eqi '(^|[^a-z_])(documents|document_versions)([^a-z_]|$)' <<<"$stmt" || continue
    if grep -Eqi '(DELETE|TRUNCATE|REFERENCES|TRIGGER|ALL[[:space:]]+(PRIVILEGES[[:space:]]+)?ON)' <<<"$stmt"; then
        fail "runtime must not hold destructive privileges on document tables: $stmt"
    fi
    if grep -Eqi 'document_versions' <<<"$stmt" && grep -Eqi 'UPDATE' <<<"$stmt"; then
        cols="$(grep -Eio 'UPDATE[[:space:]]*\([^)]*\)' <<<"$stmt" || true)"
        [[ -n "$cols" ]] || fail "runtime holds table-wide UPDATE on document_versions: $stmt"
        if grep -Eqi '(object_key|sha256|size_bytes|original_name|media_type|revision|document_id|uploaded_by|uploaded_at|status|scanned_at)' <<<"$cols"; then
            fail "runtime may edit immutable or release columns of document_versions: $stmt"
        fi
    fi
done <"$work/runtime.stmts"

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
upload="$(path_block '^  /api/v1/projects/\{[A-Za-z]+\}/documents:')"
[[ -n "$upload" ]] || fail 'OpenAPI lacks POST /projects/{id}/documents'
download="$(path_block '^  /api/v1/documents/\{[A-Za-z]+\}/versions/\{[A-Za-z]+\}/content:')"
[[ -n "$download" ]] || fail 'OpenAPI lacks GET /documents/{id}/versions/{versionId}/content'
grep -Eq '^    post:' <<<"$upload" || fail 'upload must be POST'
grep -Eq "^        '?202'?:" <<<"$upload" || fail 'upload must answer 202 (quarantine)'
for code in 400 401 403 404 409 413 428 503; do
    grep -Eq "^        '?$code'?:" <<<"$upload" || fail "upload must document $code"
done
grep -Fq 'multipart/form-data' <<<"$upload" || fail 'upload must be bounded multipart'
grep -Eqi 'Idempotency-Key' <<<"$upload" || fail 'upload needs the ADR 0004 Idempotency-Key'
grep -Eq '^    get:' <<<"$download" || fail 'download must be GET'
grep -Eq "^        '?200'?:" <<<"$download" || fail 'download must answer 200'
for code in 401 403 404; do
    grep -Eq "^        '?$code'?:" <<<"$download" || fail "download must document $code"
done
grep -Eqi 'Content-Disposition' <<<"$download" || fail 'download must document Content-Disposition'
grep -Eqi 'X-Content-Type-Options' <<<"$download" || fail 'download must document nosniff'
grep -Eqi 'Cache-Control' <<<"$download" || fail 'download must document no-store'
if grep -Eq '^    (put|patch|delete):' <<<"$download"; then
    fail 'document content must be read-only'
fi

# Server code: no public static serving of storage, and the download handler sets
# attachment, nosniff and no-store headers.
mapfile -t go_files < <(find "$root/internal" "$root/cmd" -name '*.go' ! -name '*_test.go' ! -name '*.gen.go' 2>/dev/null | sort)
((${#go_files[@]} > 0)) || fail 'no Go sources found'
if grep -Eln 'http\.(FileServer|ServeFile|Dir)\(' "${go_files[@]}" >"$work/static.out" 2>/dev/null && [[ -s "$work/static.out" ]]; then
    fail "direct file serving is forbidden: $(tr '\n' ' ' <"$work/static.out")"
fi
handler="$(grep -El 'versions' "${go_files[@]}" | xargs -r grep -El 'nosniff' || true)"
[[ -n "$handler" ]] || fail 'no download handler sets X-Content-Type-Options: nosniff'
for f in $handler; do
    grep -qi 'no-store' "$f" || continue
    grep -qi 'attachment' "$f" || continue
    found=1
done
[[ "${found:-0}" == 1 ]] || fail 'download handler lacks attachment disposition or Cache-Control: no-store'

printf 'documents acceptance checks passed\n'
