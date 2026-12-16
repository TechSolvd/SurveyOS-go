#!/usr/bin/env bash

# Acceptance tests for the E5 job-release rules, per the latest maintainer
# requirements (which override docs/functional.md F05.C, docs/b2-proposal-release.md
# and docs/backlog.md where they differ):
#
#   1. A direct job (bare YY#### number, including a direct lead conversion) is
#      active immediately: it enters the lifecycle at research, never at quote.
#   2. The quote stage is only for proposal-origin jobs (P-YY####).
#   3. Acceptance of a proposal retains YY#### from P-YY#### on the same project
#      UUID, keeps the original P- identifier in the history, and consumes no
#      value from the shared company sequence.
#
# Final scope. Only contracts that already exist are used: the projects,
# project_identifiers, job_allocations, annual_job_counters and leads tables,
# the project_initial_stage trigger (migration 00009), allocate_job_number_at
# and convert_proposal_number(project uuid, expected_version bigint) text, and
# the command decoder
#
#   decodeCommand(action string, body []byte) (work.Command, error)
#
# in package httpapi. No stored procedure name for release is assumed.
#
# Covered: the initial stage of direct and proposal jobs, the shared annual
# sequence, identity retention on acceptance (the conversion primitive and its
# ledgers), permanence of reservations and history, lead conversion, and the
# decoder's explicit proposal boolean. For lead.convert, the existing-client and
# new-client bodies are two valid shapes of the same action; mixed or incomplete
# client shapes are rejected, and only different actions are checked as
# non-interchangeable.
#
# Not covered here: the proposal_revisions table, accept_proposal_number (which
# requires an accepted, evidenced revision) and the proposal.* commands, nor the
# service-level acceptance transaction that moves the job from quote to research.
# See the completion report.
#
# Two modes:
#   release.sh --emit-sql   Print the transactional PostgreSQL cases, and nothing
#                           else, to stdout. Run it as postgres with
#                           psql -X -v ON_ERROR_STOP=1 on an empty, migrated
#                           database. Everything is rolled back. Only pg_temp
#                           helpers are created.
#   release.sh              Offline: sanity checks of the emitted SQL, then the
#                           decoder contract in a temporary copy of go.mod, go.sum
#                           and internal/ with GOPROXY=off. No database, no network.
#
# The database cases follow the final schema: stage has no default, and the
# trigger stores a direct job at research and a P- job at quote. A direct job is
# never stored at quote, whether the stage is given or omitted.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E5 job release acceptance. Run as postgres on an empty migrated database.
BEGIN;

SET LOCAL TimeZone = 'Asia/Tokyo';

-- Test helpers only, in the session's temporary schema.
-- A NULL list of states accepts any error.
CREATE FUNCTION pg_temp.expect_error(label text, stmt text, want text[])
RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    raised boolean := false;
    got text;
BEGIN
    BEGIN
        EXECUTE stmt;
    EXCEPTION WHEN OTHERS THEN
        raised := true;
        got := SQLSTATE;
    END;
    IF NOT raised THEN
        RAISE EXCEPTION '%: statement was accepted', label;
    END IF;
    IF want IS NOT NULL AND got <> ALL (want) THEN
        RAISE EXCEPTION '%: expected SQLSTATE in %, got %', label, want, got;
    END IF;
END
$fn$;

-- Builds an INSERT of one project in the fixture office. A NULL stage or lead
-- omits that column, so the stored default (if any) applies.
CREATE FUNCTION pg_temp.project_sql(id uuid, proposal boolean, stage text, lead uuid, instant timestamptz)
RETURNS text LANGUAGE plpgsql AS $fn$
DECLARE
    cols text := 'id, office_id, client_id, job_number, name, service, site_address';
    vals text := format('%L, %L, %L, allocate_job_number_at(%L::boolean, timestamptz %L), %L, %L, %L',
        id, 'e5000000-0000-4000-8000-00000000000a', 'e5000000-0000-4000-8000-0000000000a3',
        proposal, instant, 'E5 job', 'boundary', 'Fixture');
BEGIN
    IF stage IS NOT NULL THEN
        cols := cols || ', stage';
        vals := vals || format(', %L', stage);
    END IF;
    IF lead IS NOT NULL THEN
        cols := cols || ', lead_id';
        vals := vals || format(', %L', lead);
    END IF;
    RETURN 'INSERT INTO projects (' || cols || ') VALUES (' || vals || ')';
END
$fn$;

-- Runs an INSERT in a subtransaction that is always undone. Returns the stored
-- stage, or ERR:<sqlstate> when the statement is refused.
CREATE FUNCTION pg_temp.try_stage(stmt text, project uuid)
RETURNS text LANGUAGE plpgsql AS $fn$
DECLARE
    outcome text;
BEGIN
    BEGIN
        EXECUTE stmt;
        SELECT p.stage INTO outcome FROM projects AS p WHERE p.id = project;
        RAISE EXCEPTION 'undo the probe' USING ERRCODE = 'E5001';
    EXCEPTION WHEN OTHERS THEN
        IF SQLSTATE <> 'E5001' THEN
            outcome := 'ERR:' || SQLSTATE;
        END IF;
    END;
    RETURN outcome;
END
$fn$;

-- Everything the shared sequence and reservations consist of.
CREATE FUNCTION pg_temp.ledger() RETURNS text LANGUAGE sql VOLATILE AS $fn$
SELECT (SELECT count(*) FROM job_allocations)::text || '/' ||
       (SELECT count(*) FROM annual_job_counters)::text || '/' ||
       (SELECT coalesce(sum(last_value), 0) FROM annual_job_counters)::text
$fn$;

-- Fixtures: one office, one staff member, one client, three qualified leads.
INSERT INTO offices (id, code, name, time_zone) VALUES
    ('e5000000-0000-4000-8000-00000000000a', 'E5ACC-A', 'E5 Acceptance A', 'America/New_York');
INSERT INTO users (id) VALUES ('e5000000-0000-4000-8000-0000000000a1');
INSERT INTO staff (id, user_id, display_name) VALUES
    ('e5000000-0000-4000-8000-0000000000a2', 'e5000000-0000-4000-8000-0000000000a1', 'E5 Staff A');
INSERT INTO memberships (office_id, staff_id) VALUES
    ('e5000000-0000-4000-8000-00000000000a', 'e5000000-0000-4000-8000-0000000000a2');
INSERT INTO clients (id, office_id, kind, name) VALUES
    ('e5000000-0000-4000-8000-0000000000a3', 'e5000000-0000-4000-8000-00000000000a', 'organization', 'E5 Client A');
INSERT INTO leads (original_inquiry, id, office_id, prospect_name, email, service, site_address, priority, status) VALUES
    ('{"prospectName":"E5 Lead 1","email":"l1@example.invalid","service":"boundary"}'::jsonb,
     'e5000000-0000-4000-8000-0000000000c1', 'e5000000-0000-4000-8000-00000000000a',
     'E5 Lead 1', 'l1@example.invalid', 'boundary', '1 Fixture Lane', 'normal', 'qualified'),
    ('{"prospectName":"E5 Lead 2","email":"l2@example.invalid","service":"boundary"}'::jsonb,
     'e5000000-0000-4000-8000-0000000000c2', 'e5000000-0000-4000-8000-00000000000a',
     'E5 Lead 2', 'l2@example.invalid', 'boundary', '2 Fixture Lane', 'normal', 'qualified'),
    ('{"prospectName":"E5 Lead 3","email":"l3@example.invalid","service":"boundary"}'::jsonb,
     'e5000000-0000-4000-8000-0000000000c3', 'e5000000-0000-4000-8000-00000000000a',
     'E5 Lead 3', 'l3@example.invalid', 'boundary', '3 Fixture Lane', 'normal', 'qualified');

-- 1. A direct job is stored at research, with one history identifier and one
--    permanent reservation.
DO $t$
BEGIN
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000d1', false, 'research', NULL,
        timestamptz '2043-03-01 12:00:00+00');
END
$t$;

DO $t$
DECLARE
    r projects%ROWTYPE;
BEGIN
    SELECT * INTO r FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d1';
    IF r.stage <> 'research' THEN
        RAISE EXCEPTION 'a direct job must be stored at research, not %', r.stage;
    END IF;
    IF r.job_number !~ '^43[0-9]{4}$' THEN
        RAISE EXCEPTION 'a direct job number must be bare YY####, got %', r.job_number;
    END IF;
    IF r.version <> 1 THEN
        RAISE EXCEPTION 'a new job starts at version 1, not %', r.version;
    END IF;
    IF (SELECT array_agg(i.job_number) FROM project_identifiers AS i WHERE i.project_id = r.id)
       IS DISTINCT FROM ARRAY[r.job_number] THEN
        RAISE EXCEPTION 'a direct job must have exactly its own identifier in history';
    END IF;
    IF NOT EXISTS (SELECT FROM job_allocations AS a WHERE a.digits = r.job_number AND a.job_number = r.job_number) THEN
        RAISE EXCEPTION 'a direct job must hold its permanent reservation';
    END IF;
END
$t$;

-- 2. Quote is for proposals only. A direct job is never stored at quote,
--    whichever way the stage is chosen, and a refused insert leaves no number.
DO $t$
DECLARE
    before text := pg_temp.ledger();
    outcome text;
BEGIN
    PERFORM pg_temp.expect_error('direct job at quote',
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000d9', false, 'quote', NULL,
            timestamptz '2043-03-01 12:00:00+00'),
        ARRAY['23514']);
    IF pg_temp.ledger() <> before THEN
        RAISE EXCEPTION 'a refused direct job at quote consumed a number';
    END IF;

    -- No stage chosen: the final schema has no stage default, and the
    -- project_initial_stage trigger derives it from the allocated number.
    outcome := pg_temp.try_stage(
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000d8', false, NULL, NULL,
            timestamptz '2043-03-01 12:00:00+00'),
        'e5000000-0000-4000-8000-0000000000d8');
    IF outcome IS DISTINCT FROM 'research' THEN
        RAISE EXCEPTION 'a direct job without a chosen stage was stored as %, not research', outcome;
    END IF;

    outcome := pg_temp.try_stage(
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000d7', true, NULL, NULL,
            timestamptz '2043-03-01 12:00:00+00'),
        'e5000000-0000-4000-8000-0000000000d7');
    IF outcome IS DISTINCT FROM 'quote' THEN
        RAISE EXCEPTION 'a proposal without a chosen stage was stored as %, not quote', outcome;
    END IF;
    IF pg_temp.ledger() <> before THEN
        RAISE EXCEPTION 'undone probes changed the ledger';
    END IF;
END
$t$;

-- 3. Proposals start at quote. Proposal and direct allocation share one
--    sequence in the company year: consecutive digits, same prefix, any order.
DO $t$
BEGIN
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000b1', true, 'quote', NULL,
        timestamptz '2043-03-01 12:00:00+00');
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000b2', true, 'quote', NULL,
        timestamptz '2043-03-01 12:00:00+00');
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000d2', false, 'research', NULL,
        timestamptz '2043-03-01 12:00:00+00');
END
$t$;

DO $t$
DECLARE
    d1 integer; p1 integer; p2 integer; d2 integer;
BEGIN
    SELECT right(job_number, 6)::integer INTO d1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d1';
    SELECT right(job_number, 6)::integer INTO p1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b1';
    SELECT right(job_number, 6)::integer INTO p2 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b2';
    SELECT right(job_number, 6)::integer INTO d2 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d2';
    IF p1 <> d1 + 1 OR p2 <> d1 + 2 OR d2 <> d1 + 3 THEN
        RAISE EXCEPTION 'proposals and direct jobs must share one sequence: % % % %', d1, p1, p2, d2;
    END IF;
    IF (SELECT count(*) FROM projects
         WHERE id IN ('e5000000-0000-4000-8000-0000000000b1', 'e5000000-0000-4000-8000-0000000000b2')
           AND stage = 'quote' AND job_number ~ '^P-43[0-9]{4}$') <> 2 THEN
        RAISE EXCEPTION 'a proposal must be stored at quote with a P- number';
    END IF;
    -- A direct job already at research cannot be sent back to quote.
    PERFORM pg_temp.expect_error('research back to quote for a direct job',
        $q$UPDATE projects SET stage = 'quote', version = version + 1 WHERE id = 'e5000000-0000-4000-8000-0000000000d2'$q$,
        ARRAY['23514']);
END
$t$;

-- 4. Acceptance retains YY#### from P-YY#### on the same project, consumes no
--    sequence value (even when a later year is already in use) and keeps both
--    identifiers.
DO $t$
DECLARE
    p1_old text;
    p1_ver bigint;
    got text;
    before text;
    p2_old text;
    p2_ver bigint;
BEGIN
    SELECT job_number, version INTO p1_old, p1_ver FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b1';
    before := pg_temp.ledger();
    got := convert_proposal_number('e5000000-0000-4000-8000-0000000000b1', p1_ver);
    IF got IS DISTINCT FROM right(p1_old, 6) THEN
        RAISE EXCEPTION 'conversion returned %, expected the digits of %', got, p1_old;
    END IF;
    IF (SELECT job_number FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b1') <> got THEN
        RAISE EXCEPTION 'the project must now carry the bare digits';
    END IF;
    IF (SELECT count(*) FROM projects WHERE right(job_number, 6) = got) <> 1 THEN
        RAISE EXCEPTION 'the digits must belong to one project';
    END IF;
    IF (SELECT count(*) FROM project_identifiers WHERE project_id = 'e5000000-0000-4000-8000-0000000000b1') <> 2
       OR NOT EXISTS (SELECT FROM project_identifiers WHERE project_id = 'e5000000-0000-4000-8000-0000000000b1' AND job_number = p1_old)
       OR NOT EXISTS (SELECT FROM project_identifiers WHERE project_id = 'e5000000-0000-4000-8000-0000000000b1' AND job_number = got) THEN
        RAISE EXCEPTION 'history must keep both % and %', p1_old, got;
    END IF;
    IF pg_temp.ledger() <> before THEN
        RAISE EXCEPTION 'conversion changed the shared sequence or reservations';
    END IF;

    -- The next allocation continues the shared sequence: no reuse, no gap-fill.
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000b3', true, 'quote', NULL,
        timestamptz '2043-03-01 12:00:00+00');
    IF (SELECT right(job_number, 6)::integer FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b3')
       <> (SELECT right(job_number, 6)::integer FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d2') + 1 THEN
        RAISE EXCEPTION 'allocation after a conversion must continue the sequence';
    END IF;

    -- A later year is in use before the second conversion: still no allocation.
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000b4', true, 'quote', NULL,
        timestamptz '2044-03-01 12:00:00+00');
    IF (SELECT job_number FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b4') !~ '^P-44[0-9]{4}$' THEN
        RAISE EXCEPTION 'the next company year must use its own prefix';
    END IF;
    SELECT job_number, version INTO p2_old, p2_ver FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b2';
    before := pg_temp.ledger();
    got := convert_proposal_number('e5000000-0000-4000-8000-0000000000b2', p2_ver);
    IF got IS DISTINCT FROM right(p2_old, 6) OR got !~ '^43[0-9]{4}$' THEN
        RAISE EXCEPTION 'a later conversion must keep the original year digits, got %', got;
    END IF;
    IF pg_temp.ledger() <> before THEN
        RAISE EXCEPTION 'conversion in a later year consumed a number';
    END IF;
END
$t$;

-- 5. A second conversion, a stale version, a direct job and a missing project
--    all fail without changing identity or the ledgers.
DO $t$
DECLARE
    before text := pg_temp.ledger();
    ident bigint := (SELECT count(*) FROM project_identifiers);
    b1 projects%ROWTYPE;
    b3 projects%ROWTYPE;
    d1 projects%ROWTYPE;
BEGIN
    SELECT * INTO b1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b1';
    SELECT * INTO b3 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b3';
    SELECT * INTO d1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d1';

    PERFORM pg_temp.expect_error('second conversion of one proposal',
        format('SELECT convert_proposal_number(%L, %s)', b1.id, b1.version), NULL);
    PERFORM pg_temp.expect_error('conversion at a stale version',
        format('SELECT convert_proposal_number(%L, %s)', b3.id, b3.version + 1), NULL);
    PERFORM pg_temp.expect_error('conversion of a direct job',
        format('SELECT convert_proposal_number(%L, %s)', d1.id, d1.version), NULL);
    PERFORM pg_temp.expect_error('conversion of a missing project',
        format('SELECT convert_proposal_number(%L, 1)', 'e5000000-0000-4000-8000-0000000000ff'), NULL);

    IF pg_temp.ledger() <> before OR (SELECT count(*) FROM project_identifiers) <> ident THEN
        RAISE EXCEPTION 'a refused conversion changed the ledgers or identifier history';
    END IF;
    IF (SELECT job_number FROM projects WHERE id = b3.id) IS DISTINCT FROM b3.job_number
       OR (SELECT job_number FROM projects WHERE id = d1.id) IS DISTINCT FROM d1.job_number
       OR (SELECT job_number FROM projects WHERE id = b1.id) IS DISTINCT FROM b1.job_number THEN
        RAISE EXCEPTION 'a refused conversion changed a job number';
    END IF;
END
$t$;

-- 6. Reservations and identifier history are permanent. A number, in either
--    form, is never reissued.
DO $t$
DECLARE
    b1 projects%ROWTYPE;
    b3 projects%ROWTYPE;
    old text;
BEGIN
    SELECT * INTO b1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b1';
    SELECT * INTO b3 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b3';
    old := 'P-' || b1.job_number;

    PERFORM pg_temp.expect_error('reuse the retained bare digits',
        format($q$INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address)
                  VALUES (%L, 'e5000000-0000-4000-8000-00000000000a', 'e5000000-0000-4000-8000-0000000000a3',
                          %L, 'Reuse', 'boundary', 'Fixture')$q$,
               'e5000000-0000-4000-8000-0000000000e1', b1.job_number),
        ARRAY['23514', '23505']);
    PERFORM pg_temp.expect_error('reuse the original proposal number',
        format($q$INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address)
                  VALUES (%L, 'e5000000-0000-4000-8000-00000000000a', 'e5000000-0000-4000-8000-0000000000a3',
                          %L, 'Reuse', 'boundary', 'Fixture')$q$,
               'e5000000-0000-4000-8000-0000000000e2', old),
        ARRAY['23514', '23505']);
    PERFORM pg_temp.expect_error('bare digits of an open proposal',
        format($q$INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address, stage)
                  VALUES (%L, 'e5000000-0000-4000-8000-00000000000a', 'e5000000-0000-4000-8000-0000000000a3',
                          %L, 'Reuse', 'boundary', 'Fixture', 'research')$q$,
               'e5000000-0000-4000-8000-0000000000e3', right(b3.job_number, 6)),
        ARRAY['23514', '23505']);
    PERFORM pg_temp.expect_error('rewrite identifier history',
        $q$UPDATE project_identifiers SET job_number = job_number$q$, ARRAY['42501']);
    PERFORM pg_temp.expect_error('delete identifier history',
        $q$DELETE FROM project_identifiers$q$, ARRAY['42501']);
    PERFORM pg_temp.expect_error('delete a reservation',
        $q$DELETE FROM job_allocations$q$, ARRAY['42501']);
END
$t$;

-- 7. Direct lead conversion is active at research with its lead link; the
--    lead converts once; the proposal path still starts at quote.
DO $t$
DECLARE
    before text;
BEGIN
    -- Lead 1: direct conversion.
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f1', false, 'research',
        'e5000000-0000-4000-8000-0000000000c1', timestamptz '2043-03-01 12:00:00+00');
    UPDATE leads SET status = 'converted', next_followup_at = NULL, version = version + 1
     WHERE id = 'e5000000-0000-4000-8000-0000000000c1';
    IF NOT EXISTS (SELECT FROM projects
                    WHERE id = 'e5000000-0000-4000-8000-0000000000f1'
                      AND lead_id = 'e5000000-0000-4000-8000-0000000000c1'
                      AND stage = 'research' AND job_number ~ '^43[0-9]{4}$') THEN
        RAISE EXCEPTION 'a direct lead conversion must be a linked bare-number job at research';
    END IF;

    -- A second conversion, direct or proposal, creates nothing and consumes nothing.
    before := pg_temp.ledger();
    PERFORM pg_temp.expect_error('second direct conversion of one lead',
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f2', false, 'research',
            'e5000000-0000-4000-8000-0000000000c1', timestamptz '2043-03-01 12:00:00+00'),
        ARRAY['23505']);
    PERFORM pg_temp.expect_error('second proposal conversion of one lead',
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f3', true, 'quote',
            'e5000000-0000-4000-8000-0000000000c1', timestamptz '2043-03-01 12:00:00+00'),
        ARRAY['23505']);
    IF pg_temp.ledger() <> before OR (SELECT count(*) FROM projects
        WHERE lead_id = 'e5000000-0000-4000-8000-0000000000c1') <> 1 THEN
        RAISE EXCEPTION 'a losing second conversion left a project or consumed a number';
    END IF;

    -- Lead 2: proposal conversion starts at quote, then acceptance retains the digits.
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f4', true, 'quote',
        'e5000000-0000-4000-8000-0000000000c2', timestamptz '2043-03-01 12:00:00+00');
    UPDATE leads SET status = 'converted', next_followup_at = NULL, version = version + 1
     WHERE id = 'e5000000-0000-4000-8000-0000000000c2';
    IF NOT EXISTS (SELECT FROM projects
                    WHERE id = 'e5000000-0000-4000-8000-0000000000f4'
                      AND lead_id = 'e5000000-0000-4000-8000-0000000000c2'
                      AND stage = 'quote' AND job_number ~ '^P-43[0-9]{4}$') THEN
        RAISE EXCEPTION 'a proposal lead conversion must be a linked P- job at quote';
    END IF;
    before := pg_temp.ledger();
    PERFORM convert_proposal_number('e5000000-0000-4000-8000-0000000000f4',
        (SELECT version FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000f4'));
    IF pg_temp.ledger() <> before
       OR (SELECT lead_id FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000f4')
          IS DISTINCT FROM 'e5000000-0000-4000-8000-0000000000c2'::uuid
       OR (SELECT count(*) FROM project_identifiers WHERE project_id = 'e5000000-0000-4000-8000-0000000000f4') <> 2 THEN
        RAISE EXCEPTION 'accepting a converted proposal must keep the lead link and both identifiers';
    END IF;

    -- Lead 3: even a linked direct job cannot be stored at quote.
    PERFORM pg_temp.expect_error('direct lead conversion at quote',
        pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f5', false, 'quote',
            'e5000000-0000-4000-8000-0000000000c3', timestamptz '2043-03-01 12:00:00+00'),
        ARRAY['23514']);
    IF EXISTS (SELECT FROM projects WHERE lead_id = 'e5000000-0000-4000-8000-0000000000c3') THEN
        RAISE EXCEPTION 'a refused conversion left a linked project';
    END IF;
END
$t$;

-- 8. Cancellation keeps the number reserved and the allocation continues past it.
DO $t$
DECLARE
    d1 projects%ROWTYPE;
    b4 projects%ROWTYPE;
    top integer;
BEGIN
    UPDATE projects SET stage = 'cancelled', version = version + 1
     WHERE id IN ('e5000000-0000-4000-8000-0000000000d1', 'e5000000-0000-4000-8000-0000000000b4');
    SELECT * INTO d1 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000d1';
    SELECT * INTO b4 FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000b4';
    IF NOT EXISTS (SELECT FROM job_allocations WHERE digits = right(d1.job_number, 6) AND job_number = d1.job_number)
       OR NOT EXISTS (SELECT FROM job_allocations WHERE digits = right(b4.job_number, 6) AND job_number = b4.job_number) THEN
        RAISE EXCEPTION 'cancellation must not release a reservation';
    END IF;
    SELECT max(right(job_number, 6)::integer) INTO top FROM projects
     WHERE job_number ~ '^(P-)?43[0-9]{4}$';
    EXECUTE pg_temp.project_sql('e5000000-0000-4000-8000-0000000000f6', false, 'research', NULL,
        timestamptz '2043-03-01 12:00:00+00');
    IF (SELECT right(job_number, 6)::integer FROM projects WHERE id = 'e5000000-0000-4000-8000-0000000000f6') <= top THEN
        RAISE EXCEPTION 'a number was reused after cancellation';
    END IF;
END
$t$;

-- 9. Final invariant. The conversion primitive only preserves identity, so the
--    surrounding acceptance moves each accepted job from quote to research in
--    the same transaction. Model that step, then require that in the fixture
--    office every quote-stage job is a proposal.
DO $t$
BEGIN
    UPDATE projects SET stage = 'research', stage_entered_at = statement_timestamp(), version = version + 1
     WHERE office_id = 'e5000000-0000-4000-8000-00000000000a'
       AND stage = 'quote' AND job_number !~ '^P-';
    IF EXISTS (SELECT FROM projects
                WHERE office_id = 'e5000000-0000-4000-8000-00000000000a'
                  AND stage = 'quote' AND job_number !~ '^P-') THEN
        RAISE EXCEPTION 'a job without a proposal number is at quote';
    END IF;
END
$t$;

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

self="${BASH_SOURCE[0]}"
root="$(cd "$(dirname "$self")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Offline sanity checks of the emitted SQL.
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
[[ "$(count -i -e '(^|[^A-Za-z_])(COMMIT|SAVEPOINT|PREPARE TRANSACTION)')" == 0 ]] || fail 'SQL must not end the transaction early'
[[ "$(count '^[[:space:]]*[\]')" == 0 ]] || fail 'SQL must not contain psql meta-commands'
[[ "$(count '^DO [$][a-z]*[$]$')" -ge 5 ]] || fail 'expected DO blocks'

while read -r tag; do
    occurrences="$(grep -o -F -- "$tag" "$work/code.sql" | wc -l)"
    ((occurrences % 2 == 0)) || fail "unbalanced dollar quote $tag"
done < <(grep -o '[$][a-z]*[$]' "$work/code.sql" | sort -u)

# Only temporary helpers may be created: release behavior is not in the test.
while read -r created; do
    [[ "$created" == *pg_temp.* ]] || fail "SQL may create only pg_temp helpers: $created"
done < <(grep -E -i '^[[:space:]]*CREATE[[:space:]]+(OR[[:space:]]+REPLACE[[:space:]]+)?(FUNCTION|PROCEDURE|TRIGGER|TABLE|VIEW)' "$work/code.sql" || true)

for literal in \
    allocate_job_number_at convert_proposal_number project_identifiers job_allocations \
    annual_job_counters "'research'" "'quote'" "'23514'" "'23505'" "'42501'" 'RAISE EXCEPTION'; do
    grep -qF -- "$literal" "$work/code.sql" || fail "SQL lacks expected content: $literal"
done

if grep -Eiq 'https?://|\b(dblink|COPY|pg_read_file|lo_import)\b' "$work/code.sql"; then
    fail 'SQL must not reach outside the database'
fi

if bash "$self" --bogus >/dev/null 2>&1; then
    fail 'an unknown option must be rejected'
fi

printf 'release SQL sanity checks passed\n'

# Offline decoder contract.
if ! command -v go >/dev/null 2>&1; then
    fail 'go toolchain not found on PATH'
fi

module="$work/module"
mkdir -p "$module"
cp -Rp "$root/go.mod" "$root/go.sum" "$root/internal" "$module/"

# Independence: remove every pre-existing test file from the copied package.
find "$module/internal/httpapi" -maxdepth 1 -name '*_test.go' -delete

test_file="$module/internal/httpapi/release_contract_test.go"

cat >"$test_file" <<'GO'
package httpapi

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
)

const (
	rcLead   = "3c1f5a7e-9b2d-4e6f-8a10-b2c3d4e5f607"
	rcClient = "a4b5c6d7-e8f9-4a0b-8c1d-2e3f4a5b6c7d"
)

// rcShape is one request body that chooses between a proposal and a direct job
// through the explicit proposal boolean: opening a job, and converting a lead
// with an existing or a new client.
type rcShape struct {
	name, action, id string
	members          []string // raw `"key":value` members, without proposal
}

func rcShapes() []rcShape {
	return []rcShape{
		{"project.create", "project.create", "", []string{
			`"clientId":"` + rcClient + `"`, `"name":"Lot 7 Survey"`, `"service":"boundary"`, `"siteAddress":"12 Fixture Road, Albany, NY"`,
		}},
		{"lead.convert existing client", "lead.convert", rcLead, []string{
			`"name":"Lot 7 Survey"`, `"clientId":"` + rcClient + `"`,
		}},
		{"lead.convert new client", "lead.convert", rcLead, []string{
			`"name":"Lot 7 Survey"`, `"kind":"person"`, `"clientName":"Pat Prospect"`, `"billingAddress":"1 Fixture Way, Albany, NY"`,
		}},
	}
}

// body builds the command with extra raw members appended to input.
func (s rcShape) body(extra ...string) string {
	members := append(append([]string(nil), s.members...), extra...)
	in := "{" + strings.Join(members, ",") + "}"
	if s.id == "" {
		return `{"input":` + in + `}`
	}
	return `{"id":"` + s.id + `","input":` + in + `}`
}

// envelope builds a valid command with one extra raw member beside input.
func (s rcShape) envelope(extra string) string {
	b := s.body(`"proposal":true`)
	return strings.TrimSuffix(b, "}") + "," + extra + "}"
}

func rcEscape(key string) string { return fmt.Sprintf(`\u%04x%s`, key[0], key[1:]) }

func rcTitle(key string) string { return strings.ToUpper(key[:1]) + key[1:] }

func rcRejects(t *testing.T, action, body string) {
	t.Helper()
	cmd, err := decodeCommand(action, []byte(body))
	if err == nil {
		t.Fatalf("%s accepted %q as %+v", action, body, cmd)
	}
	if !reflect.DeepEqual(cmd, work.Command{}) {
		t.Fatalf("%s returned a partial command on error: %+v", action, cmd)
	}
}

func rcAccepts(t *testing.T, s rcShape, body string) work.Command {
	t.Helper()
	cmd, err := decodeCommand(s.action, []byte(body))
	if err != nil {
		t.Fatalf("%s rejected %s: %v", s.name, body, err)
	}
	if cmd.ID != s.id || cmd.ChildID != "" {
		t.Fatalf("%s decoded ID %q ChildID %q, want %q and empty", s.name, cmd.ID, cmd.ChildID, s.id)
	}
	if cmd.OfficeID != "" || cmd.Key != "" || cmd.RequestID != "" || cmd.Version != 0 {
		t.Fatalf("%s set transport-owned fields: %+v", s.name, cmd)
	}
	if cmd.Input.Name != "Lot 7 Survey" {
		t.Fatalf("%s decoded job name %q", s.name, cmd.Input.Name)
	}
	return cmd
}

// Both kinds of job decode on every path that can create one, including the
// direct lead conversion. The caller states the kind; nothing else does.
func TestReleaseContractKindIsTheCallersExplicitBoolean(t *testing.T) {
	for _, s := range rcShapes() {
		t.Run(s.name, func(t *testing.T) {
			for _, want := range []bool{true, false} {
				for _, first := range []bool{false, true} {
					member := fmt.Sprintf(`"proposal":%t`, want)
					body := s.body(member)
					if first {
						// The boolean leads the input object.
						in := "{" + member + "," + strings.Join(s.members, ",") + "}"
						body = `{"input":` + in + `}`
						if s.id != "" {
							body = `{"id":"` + s.id + `","input":` + in + `}`
						}
					}
					cmd := rcAccepts(t, s, body)
					if cmd.Input.Proposal != want {
						t.Fatalf("proposal %t decoded as %t from %s", want, cmd.Input.Proposal, body)
					}
				}
			}
		})
	}
	// The two paths decode to the same command except for the boolean.
	for _, s := range rcShapes() {
		direct := rcAccepts(t, s, s.body(`"proposal":false`))
		proposal := rcAccepts(t, s, s.body(`"proposal":true`))
		proposal.Input.Proposal = false
		if !reflect.DeepEqual(direct, proposal) {
			t.Fatalf("%s: the kind changed more than the boolean:\n%+v\n%+v", s.name, direct, proposal)
		}
	}
}

// The boolean has no default and cannot be inferred, so a request cannot become
// a direct (active) job, or a proposal, by omission or by a malformed value.
func TestReleaseContractKindHasNoDefaultAndNoAmbiguity(t *testing.T) {
	esc := rcEscape("proposal")
	for _, s := range rcShapes() {
		t.Run(s.name, func(t *testing.T) {
			rcRejects(t, s.action, s.body())
			for _, v := range []string{
				`null`, `"true"`, `"false"`, `"yes"`, `""`, `"research"`, `"quote"`, `"direct"`, `"proposal"`,
				`1`, `0`, `-1`, `1.0`, `[]`, `{}`, `[true]`, `[false]`, `{"proposal":false}`,
			} {
				rcRejects(t, s.action, s.body(`"proposal":`+v))
			}
			rcRejects(t, s.action, s.body(`"Proposal":true`))
			rcRejects(t, s.action, s.body(`"PROPOSAL":false`))
			rcRejects(t, s.action, s.body(`"direct":true`))
			rcRejects(t, s.action, s.body(`"direct":false`))
			rcRejects(t, s.action, s.body(`"isProposal":true`))
			rcRejects(t, s.action, s.body(`"proposal":true`, `"Proposal":false`))
			// The boolean belongs inside input only.
			rcRejects(t, s.action, s.envelope(`"proposal":false`))
			for _, a := range []string{`true`, `false`} {
				for _, b := range []string{`true`, `false`, `null`, `"true"`} {
					rcRejects(t, s.action, s.body(`"proposal":`+a, `"proposal":`+b))
					for _, wire := range []string{
						s.body(`"proposal":`+a, `"`+esc+`":`+b),
						s.body(`"`+esc+`":`+b, `"proposal":`+a),
						s.body(`"`+esc+`":`+a, `"`+esc+`":`+b),
					} {
						if !strings.Contains(wire, esc) {
							t.Fatalf("test bug: %q lacks the escape", wire)
						}
						rcRejects(t, s.action, wire)
					}
				}
			}
		})
	}
}

// Neither the stage, the release, the activation nor any number is the
// caller's to choose: a direct job's research stage and a proposal's quote
// stage come from the service, never from the request.
func TestReleaseContractCallerCannotChooseStageOrNumber(t *testing.T) {
	keys := []string{
		"stage", "status", "state", "stageEnteredAt", "enteredAt", "release", "released", "releasedAt", "activate", "active",
		"activeAt", "start", "started", "research", "researchAt", "quote", "quoteStage", "accepted", "acceptedAt", "acceptance",
		"approve", "approved", "evidence", "evidenceVersionId", "decision", "decisionId", "decisionBy", "recordedBy",
		"jobNumber", "jobNo", "number", "projectNumber", "proposalNumber", "quoteNumber", "digits", "identifier", "identifiers",
		"actor", "actorId", "officeId", "version", "key", "requestId", "leadId", "projectId", "id", "childId",
	}
	values := []string{`"research"`, `"quote"`, `"260001"`, `"P-260001"`, `true`, `false`, `null`, `1`, `{}`}
	for _, s := range rcShapes() {
		t.Run(s.name, func(t *testing.T) {
			for _, kind := range []string{`"proposal":true`, `"proposal":false`} {
				for _, k := range keys {
					for _, name := range []string{k, rcTitle(k), strings.ToUpper(k), rcEscape(k)} {
						for _, v := range values {
							extra := `"` + name + `":` + v
							rcRejects(t, s.action, s.body(kind, extra))
							rcRejects(t, s.action, s.body(extra, kind))
							rcRejects(t, s.action, s.envelope(extra))
						}
					}
				}
			}
		})
	}
}

// A command for one action is not valid for another: a lead conversion cannot
// be replayed as a direct creation, nor the reverse, to change the kind of job.
// The existing-client and new-client conversions are two bodies of the SAME
// lead.convert action, so they are not compared here: each is valid for it.
func TestReleaseContractActionsDoNotCrossOver(t *testing.T) {
	shapes := rcShapes()
	for _, from := range shapes {
		for _, to := range shapes {
			if from.action == to.action {
				continue
			}
			for _, v := range []string{`true`, `false`} {
				t.Run(from.name+" as "+to.name+" "+v, func(t *testing.T) {
					rcRejects(t, to.action, from.body(`"proposal":`+v))
				})
			}
		}
	}
}

// lead.convert takes exactly one complete client shape: an existing clientId
// alone, or a complete new client (kind, clientName, billingAddress). The two
// valid shapes share the action, so each decodes and keeps only its own fields.
func TestReleaseContractConversionAcceptsEitherClientShape(t *testing.T) {
	shapes := rcShapes()
	existing, fresh := shapes[1], shapes[2]
	if existing.action != "lead.convert" || fresh.action != "lead.convert" {
		t.Fatal("test bug: expected both client shapes to use lead.convert")
	}
	for _, v := range []bool{true, false} {
		body := fmt.Sprintf(`"proposal":%t`, v)
		e := rcAccepts(t, existing, existing.body(body))
		if e.Input.ClientID != rcClient || e.Input.Kind != "" || e.Input.ClientName != "" || e.Input.BillingAddress != "" {
			t.Fatalf("existing client decoded as %+v", e.Input)
		}
		n := rcAccepts(t, fresh, fresh.body(body))
		if n.Input.ClientID != "" || n.Input.Kind != "person" || n.Input.ClientName != "Pat Prospect" || n.Input.BillingAddress == "" {
			t.Fatalf("new client decoded as %+v", n.Input)
		}
	}
}

// Mixing the existing-client and new-client shapes in one conversion is
// rejected, whichever kind of job is requested: any new-client field beside
// clientId, and any incomplete new client without one.
func TestReleaseContractConversionRejectsMixedOrIncompleteClient(t *testing.T) {
	const action = "lead.convert"
	fresh := []string{
		`"kind":"person"`, `"clientName":"Pat Prospect"`, `"billingAddress":"1 Fixture Way, Albany, NY"`,
	}
	empty := []string{`"kind":""`, `"clientName":""`, `"billingAddress":""`}
	build := func(proposal string, members ...string) string {
		all := append([]string{`"name":"Lot 7 Survey"`, `"proposal":` + proposal}, members...)
		return `{"id":"` + rcLead + `","input":{` + strings.Join(all, ",") + `}}`
	}
	existing := `"clientId":"` + rcClient + `"`
	for _, proposal := range []string{`true`, `false`} {
		// Sanity: the two valid shapes are accepted by the same builder.
		for _, ok := range [][]string{{existing}, fresh} {
			if _, err := decodeCommand(action, []byte(build(proposal, ok...))); err != nil {
				t.Fatalf("valid client shape rejected: %v", err)
			}
		}
		for mask := 1; mask < 8; mask++ {
			var subset, blanks []string
			for i := range fresh {
				if mask&(1<<i) != 0 {
					subset = append(subset, fresh[i])
					blanks = append(blanks, empty[i])
				}
			}
			// An existing client plus any new-client field, real or blank.
			rcRejects(t, action, build(proposal, append([]string{existing}, subset...)...))
			rcRejects(t, action, build(proposal, append(subset, existing)...))
			rcRejects(t, action, build(proposal, append([]string{existing}, blanks...)...))
			// An incomplete new client has no clientId to complete it.
			if len(subset) < len(fresh) {
				rcRejects(t, action, build(proposal, subset...))
			}
		}
		// No client at all.
		rcRejects(t, action, build(proposal))
	}
}

func TestReleaseContractRepeatable(t *testing.T) {
	for _, s := range rcShapes() {
		for _, v := range []bool{true, false} {
			body := s.body(fmt.Sprintf(`"proposal":%t`, v))
			raw := []byte(body)
			first, err := decodeCommand(s.action, raw)
			if err != nil {
				t.Fatalf("%s: %v", s.name, err)
			}
			for i := range raw {
				raw[i] = 'x'
			}
			second, err := decodeCommand(s.action, []byte(body))
			if err != nil || !reflect.DeepEqual(first, second) {
				t.Fatalf("%s: second decode changed: %+v vs %+v, %v", s.name, first, second, err)
			}
		}
	}
}
GO

expected_tests="$(grep -c '^func TestReleaseContract' "$test_file")"
if ((expected_tests < 1)); then
    fail 'no release contract tests were generated'
fi

status=0
output="$(
    GOPROXY=off GOFLAGS=-mod=readonly GOWORK=off \
        go -C "$module" test -count=1 -v ./internal/httpapi -run '^TestReleaseContract' 2>&1
)" || status=$?

passed="$(grep -c '^--- PASS: TestReleaseContract' <<<"$output" || true)"

if ((status != 0)); then
    printf '%s\n' "$output" >&2
    fail "release contract tests exited with status $status"
fi

if ((passed < expected_tests)); then
    printf '%s\n' "$output" >&2
    fail "$passed top-level tests passed, expected $expected_tests"
fi

printf '%d release contract tests passed\n' "$passed"
