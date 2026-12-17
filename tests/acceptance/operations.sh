#!/usr/bin/env bash

# Independent acceptance tests for the employee operations delivered in E6 to
# E11, derived from docs/functional.md:
#
#   F07 schedule and crew          (E6)
#   F08 time and corrections       (E7)
#   F10 billing and performance    (E8)
#   F02/F05 lifecycle              (E9: hold, resume, cancel, archive, restore,
#                                   stage graph, tasks, duties)
#   F11 internal survey records    (E10)
#   F12 support and training       (E11)
#
# Only contracts that already exist are used. Nothing here assumes a name that
# the current code does not define:
#
#   httpapi:  decodeCommand(action string, body []byte) (work.Command, error)
#   work:     commandDigest(Command) ([32]byte, error), validStageChange and
#             Input.interval (the pure validation behind work.Apply)
#   support:  transition(from, to string) bool
#   billing:  Change.Valid, Action        production: Record.Valid
#
# and the tables, views, constraints and triggers of migrations 00003 and
# 00011 to 00016 (schedule_events, event_assignments, event_history,
# time_entries, invoices, payments, invoice_balances, research_items,
# recording_references, adjoiners, adjoiner_references, control_points,
# project_notes, legend_entries, area_limits, area_items, area_totals, issues,
# issue_changes, tasks and the project hold and archive constraints).
#
# Two modes, like release.sh:
#   operations.sh --emit-sql   Print the transactional PostgreSQL cases, and
#                              nothing else, to stdout. Run it as postgres with
#                              psql -X -v ON_ERROR_STOP=1 on an empty, migrated
#                              database. Everything is rolled back. Only pg_temp
#                              helpers are created.
#   operations.sh              Offline: sanity checks of the emitted SQL, then the
#                              contract tests in a temporary copy of go.mod,
#                              go.sum and internal/ with GOPROXY=off. No
#                              database, no network.
#
# Not covered here, because they need a running service on a database:
# authorization by role, staff and project assignment; replay, stale versions
# and receipts; the cross-job and cross-office overlap check itself (the
# database has no exclusion constraint, only the service enforces it); the
# office-local wall-clock round trip for nonexistent times; blocking
# advancement, production activity and decisions while held; the
# open-work check before closing; archive blockers (open tasks, visits, draft
# invoices, balances); the future-work check against the clock; the overdue
# flag and office-wide performance rollups (they are queries inside the
# service); audit and history rows; and true concurrency. See the report.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E6 to E11 operations acceptance. Run as postgres on an empty migrated database.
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

CREATE FUNCTION pg_temp.u(n integer) RETURNS uuid LANGUAGE sql IMMUTABLE AS $fn$
SELECT ('e6000000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid
$fn$;

-- Null-safe view probes. A plain <> comparison yields NULL, and an IF treats
-- NULL as false, so a NULL column or a missing row would pass silently. These
-- helpers compare with IS DISTINCT FROM and require exactly one row (INTO STRICT).
-- A NULL expectation means the column must be NULL.
CREATE FUNCTION pg_temp.expect_balance(label text, p_id uuid, p_collected numeric, p_balance numeric)
RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    b record;
BEGIN
    BEGIN
        SELECT collected, balance INTO STRICT b FROM invoice_balances WHERE id = p_id;
    EXCEPTION
        WHEN no_data_found THEN RAISE EXCEPTION '%: invoice_balances has no row', label;
        WHEN too_many_rows THEN RAISE EXCEPTION '%: invoice_balances has several rows for one invoice', label;
    END;
    IF (b.collected, b.balance) IS DISTINCT FROM (p_collected, p_balance) THEN
        RAISE EXCEPTION '%: collected % balance %, expected % and %', label, b.collected, b.balance, p_collected, p_balance;
    END IF;
END
$fn$;

CREATE FUNCTION pg_temp.expect_area(label text, p_project uuid, p_used numeric, p_allowance numeric,
    p_remaining numeric, p_usage numeric, p_lot numeric)
RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    a record;
BEGIN
    BEGIN
        SELECT used_sqft, allowance, remaining_sqft, usage_percent, lot_percent INTO STRICT a
          FROM area_totals WHERE project_id = p_project;
    EXCEPTION
        WHEN no_data_found THEN RAISE EXCEPTION '%: area_totals has no row', label;
        WHEN too_many_rows THEN RAISE EXCEPTION '%: area_totals has several rows for one job', label;
    END;
    IF (a.used_sqft, a.allowance, a.remaining_sqft, a.usage_percent, a.lot_percent)
       IS DISTINCT FROM (p_used, p_allowance, p_remaining, p_usage, p_lot) THEN
        RAISE EXCEPTION '%: used % allowance % remaining % usage % lot %, expected % % % % %', label,
            a.used_sqft, a.allowance, a.remaining_sqft, a.usage_percent, a.lot_percent,
            p_used, p_allowance, p_remaining, p_usage, p_lot;
    END IF;
END
$fn$;

-- The history guard must refuse with its own error, not merely with some error
-- that also carries SQLSTATE 42501 (such as a missing privilege).
CREATE FUNCTION pg_temp.expect_append_only(label text, stmt text)
RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    raised boolean := false;
    got text;
    msg text;
BEGIN
    BEGIN
        EXECUTE stmt;
    EXCEPTION WHEN OTHERS THEN
        raised := true;
        got := SQLSTATE;
        msg := SQLERRM;
    END;
    IF NOT raised THEN
        RAISE EXCEPTION '%: statement was accepted', label;
    END IF;
    IF got IS DISTINCT FROM '42501' OR msg IS DISTINCT FROM 'Audit history is append-only' THEN
        RAISE EXCEPTION '%: expected the append-only guard (42501), got % %', label, got, msg;
    END IF;
END
$fn$;

-- A direct job, active at research, in the given office.
CREATE FUNCTION pg_temp.job(p_id uuid, p_office uuid, p_client uuid)
RETURNS void LANGUAGE plpgsql AS $fn$
BEGIN
    INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address, stage)
    VALUES (p_id, p_office, p_client,
            allocate_job_number_at(false, timestamptz '2043-03-01 12:00:00+00'),
            'E6 job', 'boundary', 'Fixture', 'research');
END
$fn$;

CREATE FUNCTION pg_temp.entry_sql(p_staff uuid, p_office uuid, p_project uuid, p_activity text,
    p_start timestamptz, p_end timestamptz, p_replaces uuid DEFAULT NULL, p_id uuid DEFAULT gen_random_uuid())
RETURNS text LANGUAGE sql STABLE AS $fn$
SELECT format($q$INSERT INTO time_entries (id, office_id, project_id, staff_id, activity, started_at, ended_at, billable, replaces_id)
    VALUES (%L, %L, %L, %L, %L, %L, %L, true, %L)$q$,
    p_id, p_office, p_project, p_staff, p_activity, p_start, p_end, p_replaces)
$fn$;

CREATE FUNCTION pg_temp.make_version(project uuid, cat text, ver_state text, OUT doc uuid, OUT ver uuid)
LANGUAGE plpgsql AS $fn$
BEGIN
    doc := gen_random_uuid();
    ver := gen_random_uuid();
    INSERT INTO documents (id, office_id, project_id, category, title)
    VALUES (doc, pg_temp.u(10), project, cat, 'E6 record');
    INSERT INTO document_versions (id, document_id, number, filename, mime, backend_id, object_key,
        sha256, size, created_by, state, scanned_at)
    VALUES (ver, doc, 1, 'record.pdf', 'application/pdf', pg_temp.u(90),
        'k' || replace(ver::text, '-', ''), decode(repeat('ab', 32), 'hex'), 10,
        pg_temp.u(31), ver_state,
        CASE WHEN ver_state = 'quarantine' THEN NULL ELSE statement_timestamp() END);
END
$fn$;

-- Fixtures. Two offices in different zones. Ada (31) works only in office A;
-- the second Ada (32) has the same display name and works in both offices.
INSERT INTO offices (id, code, name, time_zone) VALUES
    (pg_temp.u(10), 'E6ACC-A', 'E6 Acceptance A', 'America/New_York'),
    (pg_temp.u(11), 'E6ACC-B', 'E6 Acceptance B', 'Asia/Tokyo');
INSERT INTO users (id) VALUES (pg_temp.u(21)), (pg_temp.u(22));
INSERT INTO staff (id, user_id, display_name) VALUES
    (pg_temp.u(31), pg_temp.u(21), 'E6 Ada'),
    (pg_temp.u(32), pg_temp.u(22), 'E6 Ada');
INSERT INTO memberships (office_id, staff_id) VALUES
    (pg_temp.u(10), pg_temp.u(31)),
    (pg_temp.u(10), pg_temp.u(32)),
    (pg_temp.u(11), pg_temp.u(32));
INSERT INTO clients (id, office_id, kind, name) VALUES
    (pg_temp.u(41), pg_temp.u(10), 'organization', 'E6 Client A'),
    (pg_temp.u(42), pg_temp.u(11), 'organization', 'E6 Client B');

DO $t$
BEGIN
    PERFORM pg_temp.job(pg_temp.u(51), pg_temp.u(10), pg_temp.u(41));
    PERFORM pg_temp.job(pg_temp.u(52), pg_temp.u(10), pg_temp.u(41));
    PERFORM pg_temp.job(pg_temp.u(53), pg_temp.u(11), pg_temp.u(42));
    PERFORM pg_temp.job(pg_temp.u(54), pg_temp.u(10), pg_temp.u(41));
    IF (SELECT count(*) FROM projects WHERE stage = 'research' AND job_number ~ '^43[0-9]{4}$') <> 4 THEN
        RAISE EXCEPTION 'fixture: direct jobs must start at research with bare numbers';
    END IF;
END
$t$;

-- F07 Schedule. Positive intervals, the eight visit kinds, adjacent visits for
-- one worker, one crew row per worker, and all-day work across 23 and 25 hour
-- local days.
DO $t$
DECLARE
    v record;
BEGIN
    INSERT INTO schedule_events (id, project_id, title, kind, starts_at, ends_at, all_day) VALUES
        (pg_temp.u(61), pg_temp.u(51), 'First', 'field', timestamptz '2043-03-02 14:00:00+00', timestamptz '2043-03-02 15:00:00+00', false),
        (pg_temp.u(62), pg_temp.u(51), 'Second', 'drafting', timestamptz '2043-03-02 15:00:00+00', timestamptz '2043-03-02 16:00:00+00', false);
    -- 09:00-10:00 and 10:00-11:00 coexist for one worker, who is also in another office.
    INSERT INTO event_assignments (event_id, staff_id) VALUES
        (pg_temp.u(61), pg_temp.u(32)), (pg_temp.u(62), pg_temp.u(32));
    IF (SELECT count(*) FROM event_assignments WHERE staff_id = pg_temp.u(32)) <> 2 THEN
        RAISE EXCEPTION 'adjacent visits must coexist for one worker';
    END IF;
    SELECT * INTO v FROM schedule_events WHERE id = pg_temp.u(61);
    IF v.status <> 'planned' OR v.version <> 1 THEN
        RAISE EXCEPTION 'a new visit is planned at version 1, got % %', v.status, v.version;
    END IF;

    FOR i IN 1..8 LOOP
        INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
        VALUES (pg_temp.u(51), 'Kind ' || i,
                (ARRAY['field','research','drafting','review','meeting','delivery','travel','other'])[i],
                timestamptz '2043-03-03 14:00:00+00', timestamptz '2043-03-03 15:00:00+00', false);
    END LOOP;

    PERFORM pg_temp.expect_error('zero-length visit',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(51), 'Zero', 'field', timestamptz '2043-03-02 14:00:00+00', timestamptz '2043-03-02 14:00:00+00', false)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative visit',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(51), 'Back', 'field', timestamptz '2043-03-02 15:00:00+00', timestamptz '2043-03-02 14:00:00+00', false)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unbounded visit',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(51), 'Open', 'field', timestamptz '2043-03-02 14:00:00+00', 'infinity', false)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank visit title',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(51), '   ', 'field', timestamptz '2043-03-02 14:00:00+00', timestamptz '2043-03-02 15:00:00+00', false)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('time-only activity as a visit kind',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(51), 'Rework', 'rework', timestamptz '2043-03-02 14:00:00+00', timestamptz '2043-03-02 15:00:00+00', false)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unknown visit status',
        $q$UPDATE schedule_events SET status = 'done' WHERE id = pg_temp.u(61)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('visit for a missing project',
        $q$INSERT INTO schedule_events (project_id, title, kind, starts_at, ends_at, all_day)
           VALUES (pg_temp.u(999), 'Orphan', 'field', timestamptz '2043-03-02 14:00:00+00', timestamptz '2043-03-02 15:00:00+00', false)$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('the same worker twice on one visit',
        $q$INSERT INTO event_assignments (event_id, staff_id) VALUES (pg_temp.u(61), pg_temp.u(32))$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('crew member who is not staff',
        $q$INSERT INTO event_assignments (event_id, staff_id) VALUES (pg_temp.u(61), pg_temp.u(999))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('crew on a missing visit',
        $q$INSERT INTO event_assignments (event_id, staff_id) VALUES (pg_temp.u(999), pg_temp.u(32))$q$, ARRAY['23503']);

    -- Completed and cancelled visits remain rows.
    UPDATE schedule_events SET status = 'completed', version = version + 1 WHERE id = pg_temp.u(61);
    UPDATE schedule_events SET status = 'cancelled', version = version + 1 WHERE id = pg_temp.u(62);
    IF (SELECT count(*) FROM schedule_events WHERE id IN (pg_temp.u(61), pg_temp.u(62))
         AND status IN ('completed', 'cancelled')) <> 2 THEN
        RAISE EXCEPTION 'completed and cancelled visits stay in history';
    END IF;

    -- All-day work spans consecutive local midnights, 23 and 25 hours long.
    INSERT INTO schedule_events (id, project_id, title, kind, starts_at, ends_at, all_day) VALUES
        (pg_temp.u(63), pg_temp.u(51), 'Spring', 'field',
         timestamptz '2025-03-09 00:00:00 America/New_York', timestamptz '2025-03-10 00:00:00 America/New_York', true),
        (pg_temp.u(64), pg_temp.u(51), 'Fall', 'field',
         timestamptz '2025-11-02 00:00:00 America/New_York', timestamptz '2025-11-03 00:00:00 America/New_York', true);
    IF (SELECT extract(epoch FROM ends_at - starts_at) FROM schedule_events WHERE id = pg_temp.u(63)) <> 82800
       OR (SELECT extract(epoch FROM ends_at - starts_at) FROM schedule_events WHERE id = pg_temp.u(64)) <> 90000 THEN
        RAISE EXCEPTION 'all-day work must span 23 and 25 elapsed hours on the transition days';
    END IF;
    IF EXISTS (SELECT FROM schedule_events WHERE id IN (pg_temp.u(63), pg_temp.u(64))
                AND ((starts_at AT TIME ZONE 'America/New_York')::time <> time '00:00'
                     OR (ends_at AT TIME ZONE 'America/New_York')::time <> time '00:00')) THEN
        RAISE EXCEPTION 'all-day work must end on a local midnight';
    END IF;

    -- Snapshots of earlier revisions can never be rewritten or removed.
    PERFORM pg_temp.expect_error('rewrite visit history',
        $q$UPDATE event_history SET title = title$q$, ARRAY['42501']);
    PERFORM pg_temp.expect_error('delete visit history',
        $q$DELETE FROM event_history$q$, ARRAY['42501']);
END
$t$;

-- F08 Time. Own actual work with minute precision, positive and past, nine
-- activities, immutable corrections: one void plus one linked replacement.
DO $t$
DECLARE
    base timestamptz := date_trunc('minute', statement_timestamp()) - interval '3 days';
    soon timestamptz := date_trunc('minute', statement_timestamp()) + interval '1 hour';
    s1 uuid := pg_temp.u(31);
    s2 uuid := pg_temp.u(32);
    o uuid := pg_temp.u(10);
    p uuid := pg_temp.u(51);
BEGIN
    FOR i IN 1..9 LOOP
        INSERT INTO time_entries (office_id, project_id, staff_id, activity, started_at, ended_at, billable)
        VALUES (o, p, s1,
                (ARRAY['field','travel','research','drafting','review','administration','client_contact','rework','other'])[i],
                base + i * interval '2 hours', base + i * interval '2 hours' + interval '45 minutes', i % 2 = 0);
    END LOOP;
    IF (SELECT count(*) FROM time_entries WHERE staff_id = s1 AND project_id = p) <> 9 THEN
        RAISE EXCEPTION 'every one of the nine activities must be recordable';
    END IF;

    PERFORM pg_temp.expect_error('future work', pg_temp.entry_sql(s1, o, p, 'field', soon - interval '45 minutes', soon), ARRAY['23514']);
    PERFORM pg_temp.expect_error('zero elapsed time', pg_temp.entry_sql(s1, o, p, 'field', base, base), ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative elapsed time', pg_temp.entry_sql(s1, o, p, 'field', base + interval '1 hour', base), ARRAY['23514']);
    PERFORM pg_temp.expect_error('start with seconds', pg_temp.entry_sql(s1, o, p, 'field', base + interval '30 seconds', base + interval '1 hour'), ARRAY['23514']);
    PERFORM pg_temp.expect_error('end with seconds', pg_temp.entry_sql(s1, o, p, 'field', base, base + interval '1 hour 15 seconds'), ARRAY['23514']);
    PERFORM pg_temp.expect_error('unbounded end', pg_temp.entry_sql(s1, o, p, 'field', base, 'infinity'), ARRAY['23514']);
    PERFORM pg_temp.expect_error('visit-only activity as effort', pg_temp.entry_sql(s1, o, p, 'meeting', base, base + interval '1 hour'), ARRAY['23514']);
    PERFORM pg_temp.expect_error('delivery as effort', pg_temp.entry_sql(s1, o, p, 'delivery', base, base + interval '1 hour'), ARRAY['23514']);
    PERFORM pg_temp.expect_error('unknown activity casing', pg_temp.entry_sql(s1, o, p, 'Field', base, base + interval '1 hour'), ARRAY['23514']);
    -- Without membership in that office, or with a job of another office.
    PERFORM pg_temp.expect_error('worker outside the office', pg_temp.entry_sql(s1, pg_temp.u(11), pg_temp.u(53), 'field', base, base + interval '1 hour'), ARRAY['23503']);
    PERFORM pg_temp.expect_error('job of another office', pg_temp.entry_sql(s2, o, pg_temp.u(53), 'field', base, base + interval '1 hour'), ARRAY['23503']);
    -- The same worker is valid in the second office on that office's job.
    EXECUTE pg_temp.entry_sql(s2, pg_temp.u(11), pg_temp.u(53), 'field', base, base + interval '1 hour');
END
$t$;

DO $t$
DECLARE
    base timestamptz := date_trunc('minute', statement_timestamp()) - interval '5 days';
    s1 uuid := pg_temp.u(31);
    s2 uuid := pg_temp.u(32);
    o uuid := pg_temp.u(10);
    p uuid := pg_temp.u(52);
    orig uuid := pg_temp.u(71);
    repl uuid := pg_temp.u(72);
BEGIN
    EXECUTE pg_temp.entry_sql(s1, o, p, 'field', base, base + interval '1 hour', NULL, orig);

    -- A correction is one reasoned void plus one linked replacement.
    PERFORM pg_temp.expect_error('void without a reason',
        format('UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = staff_id WHERE id = %L', orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('void with a blank reason',
        format($q$UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = staff_id, void_reason = '  ' WHERE id = %L$q$, orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('void on behalf of another worker',
        format($q$UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = %L, void_reason = 'Wrong' WHERE id = %L$q$, s2, orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('changing billability alone',
        format('UPDATE time_entries SET billable = NOT billable WHERE id = %L', orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('rewriting the interval',
        format($q$UPDATE time_entries SET ended_at = ended_at + interval '1 minute' WHERE id = %L$q$, orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('rewriting the activity',
        format($q$UPDATE time_entries SET activity = 'travel' WHERE id = %L$q$, orig), ARRAY['23514']);

    UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = staff_id, void_reason = 'Wrong duration'
     WHERE id = orig;
    EXECUTE pg_temp.entry_sql(s1, o, p, 'field', base, base + interval '30 minutes', orig, repl);

    -- Both versions are preserved, and the corrected time counts once.
    IF (SELECT count(*) FROM time_entries WHERE project_id = p AND staff_id = s1) <> 2
       OR (SELECT count(*) FROM time_entries WHERE project_id = p AND staff_id = s1 AND voided_at IS NULL) <> 1
       OR (SELECT sum(extract(epoch FROM ended_at - started_at) / 60) FROM time_entries
            WHERE project_id = p AND staff_id = s1 AND voided_at IS NULL) <> 30
       OR NOT EXISTS (SELECT FROM time_entries WHERE id = orig AND void_reason = 'Wrong duration'
                       AND ended_at - started_at = interval '1 hour') THEN
        RAISE EXCEPTION 'a correction keeps both versions and contributes the replacement once';
    END IF;

    -- A duplicate correction cannot take effect twice, and a void is final.
    PERFORM pg_temp.expect_error('second replacement of one entry',
        pg_temp.entry_sql(s1, o, p, 'field', base + interval '2 hours', base + interval '3 hours', orig), ARRAY['23505']);
    PERFORM pg_temp.expect_error('void an entry twice',
        format($q$UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = staff_id, void_reason = 'Again' WHERE id = %L$q$, orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('rewrite the void reason',
        format($q$UPDATE time_entries SET void_reason = 'Other' WHERE id = %L$q$, orig), ARRAY['23514']);
    PERFORM pg_temp.expect_error('replace another worker''s entry',
        pg_temp.entry_sql(s2, o, p, 'field', base + interval '4 hours', base + interval '5 hours', repl), ARRAY['23503']);
    PERFORM pg_temp.expect_error('replace an entry of another job',
        pg_temp.entry_sql(s1, o, pg_temp.u(54), 'field', base + interval '4 hours', base + interval '5 hours', repl), ARRAY['23503']);
    PERFORM pg_temp.expect_error('an entry that replaces itself',
        pg_temp.entry_sql(s1, o, p, 'field', base + interval '4 hours', base + interval '5 hours', pg_temp.u(73), pg_temp.u(73)), ARRAY['23514']);
END
$t$;

-- F08.C With 60 billable field, 30 nonbillable field, 20 billable travel and 15
-- void field minutes: 110 worked, 80 billable, 90 field, 60 billable field and
-- 20 travel minutes. Project 54 is used by no other case.
DO $t$
DECLARE
    base timestamptz := date_trunc('minute', statement_timestamp()) - interval '9 days';
    s2 uuid := pg_temp.u(32);
    o uuid := pg_temp.u(10);
    p uuid := pg_temp.u(54);
    v_worked bigint; v_billable bigint; v_field bigint; v_billable_field bigint; v_travel bigint;
BEGIN
    INSERT INTO time_entries (office_id, project_id, staff_id, activity, started_at, ended_at, billable) VALUES
        (o, p, s2, 'field',  base,                        base + interval '60 minutes', true),
        (o, p, s2, 'field',  base + interval '2 hours',   base + interval '2 hours 30 minutes', false),
        (o, p, s2, 'travel', base + interval '4 hours',   base + interval '4 hours 20 minutes', true);
    INSERT INTO time_entries (id, office_id, project_id, staff_id, activity, started_at, ended_at, billable)
    VALUES (pg_temp.u(74), o, p, s2, 'field', base + interval '6 hours', base + interval '6 hours 15 minutes', true);
    UPDATE time_entries SET voided_at = statement_timestamp(), voided_by = staff_id, void_reason = 'Entered twice'
     WHERE id = pg_temp.u(74);

    SELECT sum(m), sum(m) FILTER (WHERE b), sum(m) FILTER (WHERE a = 'field'),
           sum(m) FILTER (WHERE b AND a = 'field'), sum(m) FILTER (WHERE a = 'travel')
      INTO v_worked, v_billable, v_field, v_billable_field, v_travel
      FROM (SELECT e.activity AS a, e.billable AS b, (extract(epoch FROM e.ended_at - e.started_at) / 60)::bigint AS m
              FROM time_entries AS e WHERE e.project_id = pg_temp.u(54) AND e.voided_at IS NULL) AS x;
    IF (v_worked, v_billable, v_field, v_billable_field, v_travel)
       IS DISTINCT FROM (110::bigint, 80::bigint, 90::bigint, 60::bigint, 20::bigint) THEN
        RAISE EXCEPTION 'effort totals: % % % % %', v_worked, v_billable, v_field, v_billable_field, v_travel;
    END IF;
END
$t$;

-- F10 Billing. Invoice and receipt constraints, frozen terms, one reversal,
-- and the balances behind the 500.00 example.
DO $t$
DECLARE
    s1 uuid := pg_temp.u(31);
    b record;
BEGIN
    INSERT INTO invoices (id, office_id, project_id, invoice_number, amount, billing_recipient) VALUES
        (pg_temp.u(81), pg_temp.u(10), pg_temp.u(51), 'INV-500', 500, 'Pat Prospect'),
        (pg_temp.u(82), pg_temp.u(10), pg_temp.u(51), 'INV-600', 600, 'Pat Prospect'),
        (pg_temp.u(83), pg_temp.u(10), pg_temp.u(51), 'INV-400', 400, 'Pat Prospect'),
        (pg_temp.u(84), pg_temp.u(11), pg_temp.u(53), 'INV-500', 500, 'Pat Prospect');
    IF (SELECT status FROM invoices WHERE id = pg_temp.u(81)) <> 'draft' THEN
        RAISE EXCEPTION 'a new invoice is a draft';
    END IF;
    INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient)
    VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-MAX', 999999999999.99, 'Pat Prospect');

    PERFORM pg_temp.expect_error('invoice number reused in one office',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient)
           VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-500', 1, 'Pat')$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('zero amount',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-Z', 0, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative amount',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-N', -1, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('amount with fractional cents',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-F', 10.001, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('amount above the maximum',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-BIG', 1000000000000, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('lower-case invoice number',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'inv-l', 1, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('padded invoice number',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), ' INV-P', 1, 'Pat')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank recipient',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(52), 'INV-R', 1, '  ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('invoice for a job of another office',
        $q$INSERT INTO invoices (office_id, project_id, invoice_number, amount, billing_recipient) VALUES (pg_temp.u(10), pg_temp.u(53), 'INV-X', 1, 'Pat')$q$, ARRAY['23503']);

    -- Sending needs an issue date and a due date, in order.
    PERFORM pg_temp.expect_error('send without dates',
        $q$UPDATE invoices SET status = 'sent' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('send with only an issue date',
        $q$UPDATE invoices SET status = 'sent', issued_on = date '2043-03-01' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('due before issue',
        $q$UPDATE invoices SET status = 'sent', issued_on = date '2043-03-31', due_on = date '2043-03-01' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('dates on a draft',
        $q$UPDATE invoices SET issued_on = date '2043-03-01', due_on = date '2043-03-31' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    UPDATE invoices SET status = 'sent', issued_on = date '2043-03-01', due_on = date '2043-03-31', version = version + 1
     WHERE id = pg_temp.u(81);

    -- Sent terms are frozen.
    PERFORM pg_temp.expect_error('change a sent amount', $q$UPDATE invoices SET amount = 1 WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('change a sent recipient', $q$UPDATE invoices SET billing_recipient = 'Other' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('change a sent number', $q$UPDATE invoices SET invoice_number = 'INV-X' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('change a sent note', $q$UPDATE invoices SET notes = 'Other' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('change a sent due date', $q$UPDATE invoices SET due_on = date '2043-04-30' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('return a sent invoice to draft', $q$UPDATE invoices SET status = 'draft' WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('delete an invoice', $q$DELETE FROM invoices WHERE id = pg_temp.u(81)$q$, ARRAY['23514']);

    -- Void only with a reason, and a void is final.
    PERFORM pg_temp.expect_error('void without a reason', $q$UPDATE invoices SET status = 'void' WHERE id = pg_temp.u(83)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('void with a blank reason', $q$UPDATE invoices SET status = 'void', void_reason = ' ' WHERE id = pg_temp.u(83)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('reason without a void', $q$UPDATE invoices SET void_reason = 'Entered in error' WHERE id = pg_temp.u(83)$q$, ARRAY['23514']);
    UPDATE invoices SET status = 'void', void_reason = 'Entered in error', version = version + 1 WHERE id = pg_temp.u(83);
    PERFORM pg_temp.expect_error('revive a void invoice', $q$UPDATE invoices SET status = 'draft', void_reason = NULL WHERE id = pg_temp.u(83)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('rewrite a void reason', $q$UPDATE invoices SET void_reason = 'Other' WHERE id = pg_temp.u(83)$q$, ARRAY['23514']);

    -- Receipt constraints.
    INSERT INTO payments (id, invoice_id, amount, paid_on, reference, recorded_by)
    VALUES (pg_temp.u(91), pg_temp.u(81), 200, date '2043-03-10', 'R-1', s1);
    PERFORM pg_temp.expect_error('duplicate posting of one reference',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 200, date '2043-03-10', 'R-1', pg_temp.u(31))$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('zero receipt',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 0, date '2043-03-10', 'R-Z', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative receipt',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), -5, date '2043-03-10', 'R-N', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('receipt with fractional cents',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 1.005, date '2043-03-10', 'R-F', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('padded reference',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 1, date '2043-03-10', ' R-P', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unbounded receipt date',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 1, 'infinity', 'R-I', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('receipt for a missing invoice',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(999), 1, date '2043-03-10', 'R-M', pg_temp.u(31))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('receipt recorded by a stranger',
        $q$INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES (pg_temp.u(81), 1, date '2043-03-10', 'R-S', pg_temp.u(999))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('rewrite a receipt amount', $q$UPDATE payments SET amount = 1 WHERE id = pg_temp.u(91)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('reverse without a reason',
        $q$UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = pg_temp.u(31) WHERE id = pg_temp.u(91)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('reverse with a blank reason',
        $q$UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = pg_temp.u(31), reversal_reason = ' ' WHERE id = pg_temp.u(91)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('delete a receipt', $q$DELETE FROM payments WHERE id = pg_temp.u(91)$q$, ARRAY['23514']);

    -- 500.00 invoice: 200.00 received leaves 300.00 open; another 300.00 pays it;
    -- reversing that restores 300.00.
    PERFORM pg_temp.expect_balance('after 200.00 the balance is 300.00', pg_temp.u(81), 200, 300);
    INSERT INTO payments (id, invoice_id, amount, paid_on, reference, recorded_by)
    VALUES (pg_temp.u(92), pg_temp.u(81), 300, date '2043-03-20', 'R-2', s1);
    PERFORM pg_temp.expect_balance('a full settlement leaves no balance', pg_temp.u(81), 500, 0);
    UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = s1, reversal_reason = 'Returned by bank'
     WHERE id = pg_temp.u(92);
    PERFORM pg_temp.expect_balance('reversing the second receipt restores 300.00', pg_temp.u(81), 200, 300);
    IF NOT EXISTS (SELECT FROM payments WHERE id = pg_temp.u(92) AND amount = 300 AND reference = 'R-2'
                    AND reversed_by = s1 AND reversal_reason = 'Returned by bank') THEN
        RAISE EXCEPTION 'a reversal keeps the original receipt and records who and why';
    END IF;
    PERFORM pg_temp.expect_error('reverse a receipt twice',
        $q$UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = pg_temp.u(31), reversal_reason = 'Again' WHERE id = pg_temp.u(92)$q$, ARRAY['23514']);

    -- A draft of 600.00 and a void of 400.00 contribute nothing to what is owed,
    -- and each invoice is one row however many receipts it has.
    PERFORM pg_temp.expect_balance('a draft owes nothing', pg_temp.u(82), 0, 0);
    PERFORM pg_temp.expect_balance('a void owes nothing', pg_temp.u(83), 0, 0);
    PERFORM pg_temp.expect_balance('a draft of another office owes nothing', pg_temp.u(84), 0, 0);
    IF (SELECT sum(balance) FROM invoice_balances WHERE office_id = pg_temp.u(10)) IS DISTINCT FROM 300
       OR (SELECT count(*) FROM invoice_balances WHERE office_id = pg_temp.u(10)) IS DISTINCT FROM 4 THEN
        RAISE EXCEPTION 'drafts and voids owe nothing; each invoice is one row; offices are separate';
    END IF;
END
$t$;

-- F10 balances for every state of an invoice and its receipts, including the
-- invoices with no receipt row at all (the aggregate over no rows is NULL and
-- must read as zero collected, not as a missing or NULL balance).
DO $t$
DECLARE
    s1 uuid := pg_temp.u(31);
BEGIN
    INSERT INTO invoices (id, office_id, project_id, invoice_number, amount, billing_recipient) VALUES
        (pg_temp.u(181), pg_temp.u(10), pg_temp.u(51), 'INV-S0', 250.50, 'Pat Prospect'),
        (pg_temp.u(182), pg_temp.u(10), pg_temp.u(51), 'INV-S1', 100, 'Pat Prospect'),
        (pg_temp.u(183), pg_temp.u(10), pg_temp.u(51), 'INV-S2', 100, 'Pat Prospect'),
        (pg_temp.u(184), pg_temp.u(10), pg_temp.u(51), 'INV-S3', 100, 'Pat Prospect');
    UPDATE invoices SET status = 'sent', issued_on = date '2043-04-01', due_on = date '2043-04-30', version = version + 1
     WHERE id IN (pg_temp.u(181), pg_temp.u(182), pg_temp.u(183), pg_temp.u(184));

    -- Sent with no receipt: all of it is owed.
    PERFORM pg_temp.expect_balance('sent, no receipt', pg_temp.u(181), 0, 250.50);

    -- Sent and paid in full: nothing owed.
    INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by)
    VALUES (pg_temp.u(182), 100, date '2043-04-02', 'F-1', s1);
    PERFORM pg_temp.expect_balance('sent, paid in full', pg_temp.u(182), 100, 0);

    -- Sent with two partial receipts: one row, the sum collected.
    INSERT INTO payments (id, invoice_id, amount, paid_on, reference, recorded_by) VALUES
        (pg_temp.u(191), pg_temp.u(183), 30.25, date '2043-04-02', 'P-1', s1),
        (pg_temp.u(192), pg_temp.u(183), 20.00, date '2043-04-03', 'P-2', s1);
    PERFORM pg_temp.expect_balance('sent, two partial receipts', pg_temp.u(183), 50.25, 49.75);
    UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = s1, reversal_reason = 'Returned by bank'
     WHERE id = pg_temp.u(191);
    PERFORM pg_temp.expect_balance('sent, one of two receipts reversed', pg_temp.u(183), 20, 80);

    -- Sent whose only receipt was reversed: collected is zero, not NULL.
    INSERT INTO payments (id, invoice_id, amount, paid_on, reference, recorded_by)
    VALUES (pg_temp.u(193), pg_temp.u(184), 100, date '2043-04-02', 'X-1', s1);
    UPDATE payments SET reversed_at = statement_timestamp(), reversed_by = s1, reversal_reason = 'Returned by bank'
     WHERE id = pg_temp.u(193);
    PERFORM pg_temp.expect_balance('sent, only receipt reversed', pg_temp.u(184), 0, 100);

    -- A receipt on a draft or a void invoice never makes anything owed.
    INSERT INTO payments (invoice_id, amount, paid_on, reference, recorded_by) VALUES
        (pg_temp.u(82), 200, date '2043-04-02', 'D-1', s1),
        (pg_temp.u(83), 100, date '2043-04-02', 'V-1', s1);
    PERFORM pg_temp.expect_balance('draft with a receipt', pg_temp.u(82), 200, 0);
    PERFORM pg_temp.expect_balance('void with a receipt', pg_temp.u(83), 100, 0);

    -- The view neither drops nor duplicates an invoice, and no balance is NULL.
    IF (SELECT count(*) FROM invoice_balances WHERE office_id = pg_temp.u(10)) IS DISTINCT FROM 8
       OR (SELECT count(*) FROM invoices WHERE office_id = pg_temp.u(10)) IS DISTINCT FROM 8
       OR EXISTS (SELECT FROM invoice_balances WHERE collected IS NULL OR balance IS NULL)
       OR (SELECT sum(balance) FROM invoice_balances WHERE office_id = pg_temp.u(10)) IS DISTINCT FROM 730.50 THEN
        RAISE EXCEPTION 'one balance row per invoice, never NULL, owing only what is sent and unpaid';
    END IF;
END
$t$;

-- F05 lifecycle at the data layer: hold with a reason and resume to the same
-- stage, cancellation during a hold, archive only terminal, restore keeps the
-- terminal stage. Tasks follow their own constraints.
DO $t$
BEGIN
    PERFORM pg_temp.expect_error('hold without a reason',
        $q$UPDATE projects SET held_at = statement_timestamp(), version = version + 1 WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('hold with a blank reason',
        $q$UPDATE projects SET held_at = statement_timestamp(), hold_reason = ' ', version = version + 1 WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('a reason without a hold',
        $q$UPDATE projects SET hold_reason = 'Client request' WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('archive an active job',
        $q$UPDATE projects SET archived_at = statement_timestamp(), version = version + 1 WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);

    UPDATE projects SET held_at = statement_timestamp(), hold_reason = 'Client request', version = version + 1
     WHERE id = pg_temp.u(52);
    UPDATE projects SET held_at = NULL, hold_reason = NULL, version = version + 1 WHERE id = pg_temp.u(52);
    IF (SELECT stage FROM projects WHERE id = pg_temp.u(52)) <> 'research'
       OR EXISTS (SELECT FROM projects WHERE id = pg_temp.u(52) AND (held_at IS NOT NULL OR hold_reason IS NOT NULL)) THEN
        RAISE EXCEPTION 'resume returns to the same stage with no hold left';
    END IF;

    -- Cancellation during a hold is permitted, but the stored job cannot remain
    -- both held and cancelled: the write must lift the hold with the stage.
    UPDATE projects SET held_at = statement_timestamp(), hold_reason = 'Client request', version = version + 1
     WHERE id = pg_temp.u(52);
    PERFORM pg_temp.expect_error('cancelled and still held',
        $q$UPDATE projects SET stage = 'cancelled', version = version + 1 WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);
    UPDATE projects SET stage = 'cancelled', stage_entered_at = statement_timestamp(), held_at = NULL, hold_reason = NULL,
                        version = version + 1
     WHERE id = pg_temp.u(52);
    PERFORM pg_temp.expect_error('hold a cancelled job',
        $q$UPDATE projects SET held_at = statement_timestamp(), hold_reason = 'Late', version = version + 1 WHERE id = pg_temp.u(52)$q$, ARRAY['23514']);

    -- Archive only a terminal job, and restore it still terminal.
    UPDATE projects SET archived_at = statement_timestamp(), version = version + 1 WHERE id = pg_temp.u(52);
    UPDATE projects SET archived_at = NULL, version = version + 1 WHERE id = pg_temp.u(52);
    IF (SELECT stage FROM projects WHERE id = pg_temp.u(52)) <> 'cancelled'
       OR (SELECT job_number FROM projects WHERE id = pg_temp.u(52)) !~ '^43[0-9]{4}$' THEN
        RAISE EXCEPTION 'restore keeps the terminal stage and the number';
    END IF;
    IF (SELECT count(*) FROM job_allocations) < 4 THEN
        RAISE EXCEPTION 'cancellation must not release a number';
    END IF;

    -- Tasks.
    INSERT INTO tasks (id, office_id, project_id, title, assignee_id, due_at) VALUES
        (pg_temp.u(95), pg_temp.u(10), pg_temp.u(51), 'Order title search', pg_temp.u(32), timestamptz '2043-03-05 17:00:00+00');
    IF (SELECT status FROM tasks WHERE id = pg_temp.u(95)) <> 'open' OR (SELECT version FROM tasks WHERE id = pg_temp.u(95)) <> 1 THEN
        RAISE EXCEPTION 'a task starts open at version 1';
    END IF;
    UPDATE tasks SET status = 'in_progress', version = version + 1 WHERE id = pg_temp.u(95);
    UPDATE tasks SET status = 'done', version = version + 1 WHERE id = pg_temp.u(95);
    PERFORM pg_temp.expect_error('blank task title',
        $q$INSERT INTO tasks (office_id, project_id, title) VALUES (pg_temp.u(10), pg_temp.u(51), '  ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unknown task status',
        $q$UPDATE tasks SET status = 'completed' WHERE id = pg_temp.u(95)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unbounded task deadline',
        $q$INSERT INTO tasks (office_id, project_id, title, due_at) VALUES (pg_temp.u(10), pg_temp.u(51), 'Never', 'infinity')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('task assigned outside the office',
        $q$INSERT INTO tasks (office_id, project_id, title, assignee_id) VALUES (pg_temp.u(11), pg_temp.u(53), 'Foreign', pg_temp.u(31))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('task on a job of another office',
        $q$INSERT INTO tasks (office_id, project_id, title) VALUES (pg_temp.u(10), pg_temp.u(53), 'Foreign')$q$, ARRAY['23503']);

    -- Duties.
    PERFORM pg_temp.expect_error('unknown duty',
        $q$INSERT INTO project_assignments (office_id, project_id, staff_id, duty) VALUES (pg_temp.u(10), pg_temp.u(51), pg_temp.u(31), 'surveyor')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('duty for staff outside the office',
        $q$INSERT INTO project_assignments (office_id, project_id, staff_id, duty) VALUES (pg_temp.u(11), pg_temp.u(53), pg_temp.u(31), 'crew')$q$, ARRAY['23503']);
    INSERT INTO project_assignments (office_id, project_id, staff_id, duty) VALUES
        (pg_temp.u(10), pg_temp.u(51), pg_temp.u(31), 'crew'),
        (pg_temp.u(10), pg_temp.u(51), pg_temp.u(31), 'drafter');
    PERFORM pg_temp.expect_error('the same duty twice',
        $q$INSERT INTO project_assignments (office_id, project_id, staff_id, duty) VALUES (pg_temp.u(10), pg_temp.u(51), pg_temp.u(31), 'crew')$q$, ARRAY['23505']);

    -- The immutable project history.
    PERFORM pg_temp.expect_error('rewrite project history', $q$UPDATE project_history SET stage = stage$q$, ARRAY['42501']);
    PERFORM pg_temp.expect_error('delete project history', $q$DELETE FROM project_history$q$, ARRAY['42501']);
END
$t$;

-- F11 Internal survey records.
DO $t$
DECLARE
    d record;
    d2 record;
    v record;
    got record;
BEGIN
    -- F11.A research checklist: completion needs a source and a checker.
    INSERT INTO research_items (project_id, topic, status) VALUES
        (pg_temp.u(51), 'Intake', 'in_progress'),
        (pg_temp.u(51), 'Flood', 'needs_review'),
        (pg_temp.u(51), 'Zoning', 'not_applicable');
    INSERT INTO research_items (project_id, topic, status, source, checked_by)
    VALUES (pg_temp.u(51), 'Deed', 'complete', 'County clerk', pg_temp.u(31));
    PERFORM pg_temp.expect_error('complete without a checker',
        $q$INSERT INTO research_items (project_id, topic, status, source) VALUES (pg_temp.u(51), 'Plat', 'complete', 'County clerk')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('complete without a source',
        $q$INSERT INTO research_items (project_id, topic, status, checked_by) VALUES (pg_temp.u(51), 'Plat', 'complete', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('complete with a blank source',
        $q$INSERT INTO research_items (project_id, topic, status, source, checked_by) VALUES (pg_temp.u(51), 'Plat', 'complete', '  ', pg_temp.u(31))$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('professional approval is not a status',
        $q$INSERT INTO research_items (project_id, topic, status) VALUES (pg_temp.u(51), 'Plat', 'approved')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank topic',
        $q$INSERT INTO research_items (project_id, topic, status) VALUES (pg_temp.u(51), ' ', 'in_progress')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('one item per topic and job',
        $q$INSERT INTO research_items (project_id, topic, status) VALUES (pg_temp.u(51), 'Intake', 'in_progress')$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('checker who is not staff',
        $q$INSERT INTO research_items (project_id, topic, status, source, checked_by) VALUES (pg_temp.u(51), 'Plat', 'complete', 'x', pg_temp.u(999))$q$, ARRAY['23503']);
    INSERT INTO research_items (project_id, topic, status) VALUES (pg_temp.u(52), 'Intake', 'in_progress');

    -- F11.B recorded references with an optional ready operational file.
    INSERT INTO storage_backends (id, name, kind, bucket) VALUES (pg_temp.u(90), 'E6 backend', 'local', 'e6');
    SELECT * INTO d FROM pg_temp.make_version(pg_temp.u(51), 'operational', 'ready');
    INSERT INTO recording_references (id, project_id, kind, jurisdiction, book, page, source, document_id, document_version_id)
    VALUES (pg_temp.u(101), pg_temp.u(51), 'deed', 'Albany County', '0042', '007', 'Clerk index', d.doc, d.ver);
    INSERT INTO recording_references (id, project_id, kind, jurisdiction, instrument, source)
    VALUES (pg_temp.u(102), pg_temp.u(51), 'plat', 'Albany County', '2019-000123', 'Clerk index');
    INSERT INTO recording_references (id, project_id, kind, jurisdiction, book, page, source)
    VALUES (pg_temp.u(103), pg_temp.u(52), 'deed', 'Albany County', '1', '2', 'Clerk index');
    SELECT * INTO got FROM recording_references WHERE id = pg_temp.u(101);
    IF got.book <> '0042' OR got.page <> '007' THEN
        RAISE EXCEPTION 'leading zeros must be preserved, got % %', got.book, got.page;
    END IF;
    PERFORM pg_temp.expect_error('book without a page',
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, book, source) VALUES (pg_temp.u(51), 'deed', 'Albany County', '1', 'Clerk index')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('neither book and page nor instrument',
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, source) VALUES (pg_temp.u(51), 'deed', 'Albany County', 'Clerk index')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('recording without a source',
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source) VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-1', ' ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('document without a version',
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source, document_id)
           VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-2', 'Clerk index', pg_temp.u(999))$q$, ARRAY['23514']);
    SELECT * INTO v FROM pg_temp.make_version(pg_temp.u(51), 'operational', 'quarantine');
    PERFORM pg_temp.expect_error('unverified file', format(
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source, document_id, document_version_id)
           VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-3', 'Clerk index', %L, %L)$q$, v.doc, v.ver), ARRAY['23503']);
    SELECT * INTO v FROM pg_temp.make_version(pg_temp.u(51), 'proposal', 'ready');
    PERFORM pg_temp.expect_error('proposal evidence as a recording file', format(
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source, document_id, document_version_id)
           VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-4', 'Clerk index', %L, %L)$q$, v.doc, v.ver), ARRAY['23503']);
    SELECT * INTO v FROM pg_temp.make_version(pg_temp.u(52), 'operational', 'ready');
    PERFORM pg_temp.expect_error('file of another job', format(
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source, document_id, document_version_id)
           VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-5', 'Clerk index', %L, %L)$q$, v.doc, v.ver), ARRAY['23503']);
    SELECT * INTO d2 FROM pg_temp.make_version(pg_temp.u(51), 'operational', 'ready');
    PERFORM pg_temp.expect_error('version of another document', format(
        $q$INSERT INTO recording_references (project_id, kind, jurisdiction, instrument, source, document_id, document_version_id)
           VALUES (pg_temp.u(51), 'deed', 'Albany County', 'I-6', 'Clerk index', %L, %L)$q$, d.doc, d2.ver), ARRAY['23503']);

    -- Adjoining owners, with references only inside their own project.
    INSERT INTO adjoiners (id, project_id, owner_name, parcel_reference, source) VALUES
        (pg_temp.u(111), pg_temp.u(51), 'Pat Owner', '0012-003', 'Tax roll'),
        (pg_temp.u(112), pg_temp.u(52), 'Lee Owner', NULL, 'Tax roll');
    IF (SELECT parcel_reference FROM adjoiners WHERE id = pg_temp.u(111)) <> '0012-003' THEN
        RAISE EXCEPTION 'parcel identifiers keep leading zeros';
    END IF;
    PERFORM pg_temp.expect_error('adjoiner without an owner',
        $q$INSERT INTO adjoiners (project_id, owner_name, source) VALUES (pg_temp.u(51), ' ', 'Tax roll')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('adjoiner without a source',
        $q$INSERT INTO adjoiners (project_id, owner_name, source) VALUES (pg_temp.u(51), 'Pat', ' ')$q$, ARRAY['23514']);
    INSERT INTO adjoiner_references (project_id, adjoiner_id, recording_id)
    VALUES (pg_temp.u(51), pg_temp.u(111), pg_temp.u(101));
    PERFORM pg_temp.expect_error('link the same pair twice',
        $q$INSERT INTO adjoiner_references (project_id, adjoiner_id, recording_id) VALUES (pg_temp.u(51), pg_temp.u(111), pg_temp.u(101))$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('link to a recording of another job',
        $q$INSERT INTO adjoiner_references (project_id, adjoiner_id, recording_id) VALUES (pg_temp.u(51), pg_temp.u(111), pg_temp.u(103))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('link an adjoiner of another job',
        $q$INSERT INTO adjoiner_references (project_id, adjoiner_id, recording_id) VALUES (pg_temp.u(51), pg_temp.u(112), pg_temp.u(101))$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('link claiming the other job',
        $q$INSERT INTO adjoiner_references (project_id, adjoiner_id, recording_id) VALUES (pg_temp.u(52), pg_temp.u(111), pg_temp.u(103))$q$, ARRAY['23503']);
    IF (SELECT count(*) FROM adjoiner_references) <> 1 THEN
        RAISE EXCEPTION 'refused links leave nothing behind';
    END IF;

    -- F11.C control points, units, datums and one primary.
    INSERT INTO control_points (id, project_id, point_number, northing, easting, system_name, horizontal_datum, units, source, is_primary)
    VALUES (pg_temp.u(121), pg_temp.u(51), 'BM-01', 1234567.123, 765432.1, 'NYSPCS East', 'NAD83', 'usft', 'Field survey', true);
    INSERT INTO control_points (id, project_id, point_number, northing, easting, elevation, system_name, horizontal_datum, vertical_datum, units, source)
    VALUES (pg_temp.u(122), pg_temp.u(51), 'BM-02', -10.5, 20.25, 101.5, 'NYSPCS East', 'NAD83', 'NAVD88', 'usft', 'Field survey');
    INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
    VALUES (pg_temp.u(52), 'BM-01', 1, 2, 'NYSPCS East', 'NAD83', 'usft', 'Field survey');
    PERFORM pg_temp.expect_error('elevation without a vertical datum',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, elevation, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-03', 1, 2, 3, 'NYSPCS East', 'NAD83', 'usft', 'Field survey')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('control without units',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-04', 1, 2, 'NYSPCS East', 'NAD83', ' ', 'Field survey')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('control without a source',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-05', 1, 2, 'NYSPCS East', 'NAD83', 'usft', ' ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('control without a horizontal datum',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-06', 1, 2, 'NYSPCS East', ' ', 'usft', 'Field survey')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('non-numeric coordinate',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-07', 'NaN', 2, 'NYSPCS East', 'NAD83', 'usft', 'Field survey')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('zero scale factor',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source, scale_factor)
           VALUES (pg_temp.u(51), 'BM-08', 1, 2, 'NYSPCS East', 'NAD83', 'usft', 'Field survey', 0)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('point number reused on one job',
        $q$INSERT INTO control_points (project_id, point_number, northing, easting, system_name, horizontal_datum, units, source)
           VALUES (pg_temp.u(51), 'BM-01', 1, 2, 'NYSPCS East', 'NAD83', 'usft', 'Field survey')$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('two primary control points',
        $q$UPDATE control_points SET is_primary = true WHERE id = pg_temp.u(122)$q$, ARRAY['23505']);
    UPDATE control_points SET is_primary = false WHERE id = pg_temp.u(121);
    UPDATE control_points SET is_primary = true WHERE id = pg_temp.u(122);
    IF (SELECT count(*) FROM control_points WHERE project_id = pg_temp.u(51) AND is_primary) <> 1
       OR (SELECT point_number FROM control_points WHERE project_id = pg_temp.u(51) AND is_primary) <> 'BM-02' THEN
        RAISE EXCEPTION 'exactly one primary, and it is the new one';
    END IF;

    -- Ordered notes and legend entries.
    INSERT INTO project_notes (project_id, kind, position, body) VALUES
        (pg_temp.u(51), 'general', 1, 'Bearings refer to grid north'),
        (pg_temp.u(51), 'general', 2, 'Distances are in US survey feet');
    INSERT INTO legend_entries (project_id, code, symbol, label) VALUES (pg_temp.u(51), 'IRF', NULL, 'Iron rod found');
    PERFORM pg_temp.expect_error('note at position zero',
        $q$INSERT INTO project_notes (project_id, kind, position, body) VALUES (pg_temp.u(51), 'general', 0, 'x')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('two notes in one position',
        $q$INSERT INTO project_notes (project_id, kind, position, body) VALUES (pg_temp.u(51), 'general', 2, 'x')$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('blank note',
        $q$INSERT INTO project_notes (project_id, kind, position, body) VALUES (pg_temp.u(51), 'general', 3, ' ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('legend code reused',
        $q$INSERT INTO legend_entries (project_id, code, label) VALUES (pg_temp.u(51), 'IRF', 'Other')$q$, ARRAY['23505']);
    PERFORM pg_temp.expect_error('legend without a label',
        $q$INSERT INTO legend_entries (project_id, code, label) VALUES (pg_temp.u(51), 'IRS', ' ')$q$, ARRAY['23514']);
END
$t$;

-- F11.D Impervious area. 10,000 sq ft at 20% with included 1,500 and 600 and an
-- excluded 100: 2,100 used, -100 remaining, 105% of the allowance, 21% of the lot.
DO $t$
DECLARE
    a record;
BEGIN
    PERFORM pg_temp.expect_error('area before any limit',
        $q$INSERT INTO area_items (project_id, category, description, area_sqft, included) VALUES (pg_temp.u(51), 'roof', 'House', 1, true)$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('competing limits',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 10000, 2000, 20, 'Zoning code')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('zero lot',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 0, 20, 'Zoning code')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('percentage above 100',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 10000, 100.01, 'Zoning code')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative percentage',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 10000, -1, 'Zoning code')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('negative direct limit',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_sqft, source) VALUES (pg_temp.u(51), 10000, -1, 'Zoning code')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('limit without a source',
        $q$INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 10000, 20, ' ')$q$, ARRAY['23514']);

    INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(51), 10000, 20, 'Zoning code');
    INSERT INTO area_limits (project_id, lot_sqft, allowed_sqft, source) VALUES (pg_temp.u(52), 10000, 2000, 'Zoning code');
    INSERT INTO area_limits (project_id, lot_sqft, allowed_sqft, source) VALUES (pg_temp.u(54), 5000, 0, 'Zoning code');
    INSERT INTO area_limits (project_id, lot_sqft, source) VALUES (pg_temp.u(53), 8000, 'Zoning code');
    INSERT INTO area_items (project_id, category, description, area_sqft, included) VALUES
        (pg_temp.u(51), 'roof', 'House', 1500, true),
        (pg_temp.u(51), 'paving', 'Drive', 600, true),
        (pg_temp.u(51), 'paving', 'Existing shed pad', 100, false),
        (pg_temp.u(52), 'roof', 'House', 1500, true),
        (pg_temp.u(52), 'paving', 'Drive', 600, true),
        (pg_temp.u(52), 'paving', 'Existing shed pad', 100, false),
        (pg_temp.u(54), 'roof', 'Shed', 100, true),
        (pg_temp.u(53), 'roof', 'Barn', 400, true);
    PERFORM pg_temp.expect_error('negative surface',
        $q$INSERT INTO area_items (project_id, category, description, area_sqft, included) VALUES (pg_temp.u(51), 'roof', 'Bad', -1, true)$q$, ARRAY['23514']);

    -- A percentage limit and the equal direct limit give the same totals. Each
    -- job must have exactly one row, and no figure may be NULL.
    PERFORM pg_temp.expect_area('percentage limit', pg_temp.u(51), 2100, 2000, -100, 105, 21);
    PERFORM pg_temp.expect_area('direct limit', pg_temp.u(52), 2100, 2000, -100, 105, 21);
    IF (SELECT count(*) FROM area_totals WHERE project_id IN (pg_temp.u(51), pg_temp.u(52))) IS DISTINCT FROM 2 THEN
        RAISE EXCEPTION 'one totals row per job';
    END IF;

    -- A zero allowance has no defined usage ratio. A missing limit has no
    -- remaining area. Neither is replaced by a rule of the jurisdiction.
    PERFORM pg_temp.expect_area('zero allowance', pg_temp.u(54), 100, 0, -100, NULL, 2);
    PERFORM pg_temp.expect_area('no allowance', pg_temp.u(53), 400, NULL, NULL, NULL, 5);

    -- Missing data. A limit with no surfaces uses nothing, a limit with only
    -- excluded surfaces uses nothing (the filtered sum over no rows is NULL
    -- and reads as zero), a zero percentage is a zero allowance, and a job
    -- with no limit has no row at all rather than a row of NULLs.
    PERFORM pg_temp.job(pg_temp.u(55), pg_temp.u(10), pg_temp.u(41));
    PERFORM pg_temp.job(pg_temp.u(56), pg_temp.u(10), pg_temp.u(41));
    PERFORM pg_temp.job(pg_temp.u(57), pg_temp.u(10), pg_temp.u(41));
    INSERT INTO area_limits (project_id, lot_sqft, allowed_sqft, source) VALUES (pg_temp.u(55), 4000, 1000, 'Zoning code');
    INSERT INTO area_limits (project_id, lot_sqft, allowed_percent, source) VALUES (pg_temp.u(56), 1000, 0, 'Zoning code');
    INSERT INTO area_items (project_id, category, description, area_sqft, included)
    VALUES (pg_temp.u(56), 'paving', 'Existing pad', 50, false);
    PERFORM pg_temp.expect_area('limit without surfaces', pg_temp.u(55), 0, 1000, 1000, 0, 0);
    PERFORM pg_temp.expect_area('only excluded surfaces and a zero percentage', pg_temp.u(56), 0, 0, 0, NULL, 0);
    IF (SELECT count(*) FROM area_totals WHERE project_id = pg_temp.u(57)) IS DISTINCT FROM 0 THEN
        RAISE EXCEPTION 'a job without a limit has no totals row';
    END IF;
    IF EXISTS (SELECT FROM area_totals WHERE used_sqft IS NULL OR lot_percent IS NULL OR lot_sqft IS NULL) THEN
        RAISE EXCEPTION 'used area and lot percentage are never NULL';
    END IF;

    -- Excluding a surface changes the total on the next read.
    UPDATE area_items SET included = false WHERE project_id = pg_temp.u(51) AND description = 'Drive';
    PERFORM pg_temp.expect_area('an excluded surface leaves the total', pg_temp.u(51), 1500, 2000, 500, 75, 15);
    -- And including it again restores it.
    UPDATE area_items SET included = true WHERE project_id = pg_temp.u(51) AND description = 'Drive';
    PERFORM pg_temp.expect_area('an included surface returns to the total', pg_temp.u(51), 2100, 2000, -100, 105, 21);
END
$t$;

-- F12 Support and training. Reports, triage ownership, explanation on
-- resolution, and scoped immutable history.
DO $t$
DECLARE
    i record;
BEGIN
    INSERT INTO issues (id, office_id, project_id, reported_by, module, kind, priority, title, description) VALUES
        (pg_temp.u(131), pg_temp.u(10), pg_temp.u(51), pg_temp.u(31), 'Schedule', 'bug', 'high', 'Visit missing', 'It vanished'),
        (pg_temp.u(132), pg_temp.u(10), NULL, pg_temp.u(32), 'Time', 'question', 'low', 'How to correct', 'Please explain'),
        (pg_temp.u(133), pg_temp.u(11), NULL, pg_temp.u(32), 'Billing', 'feature', 'normal', 'Export', 'A request');
    SELECT * INTO i FROM issues WHERE id = pg_temp.u(131);
    IF i.status <> 'open' OR i.version <> 1 OR i.assignee_id IS NOT NULL OR i.resolution IS NOT NULL THEN
        RAISE EXCEPTION 'a new report is open, unowned and unexplained';
    END IF;
    FOR n IN 1..4 LOOP
        INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description)
        VALUES (pg_temp.u(10), pg_temp.u(31), 'Billing', (ARRAY['bug','data','question','feature'])[n],
                (ARRAY['urgent','high','normal','low'])[n], 'Kind ' || n, 'Each kind and priority is accepted');
    END LOOP;

    PERFORM pg_temp.expect_error('unknown kind',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(31), 'M', 'incident', 'low', 'T', 'D')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('unknown priority',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(31), 'M', 'bug', 'critical', 'T', 'D')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank module',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(31), ' ', 'bug', 'low', 'T', 'D')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank title',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(31), 'M', 'bug', 'low', ' ', 'D')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank description',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(31), 'M', 'bug', 'low', 'T', ' ')$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('reporter outside the office',
        $q$INSERT INTO issues (office_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(11), pg_temp.u(31), 'M', 'bug', 'low', 'T', 'D')$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('project of another office',
        $q$INSERT INTO issues (office_id, project_id, reported_by, module, kind, priority, title, description) VALUES (pg_temp.u(10), pg_temp.u(53), pg_temp.u(31), 'M', 'bug', 'low', 'T', 'D')$q$, ARRAY['23503']);

    -- Triage: an owner before progress, an explanation with resolution.
    PERFORM pg_temp.expect_error('progress without an owner',
        $q$UPDATE issues SET status = 'in_progress' WHERE id = pg_temp.u(131)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('owner from another office',
        $q$UPDATE issues SET assignee_id = pg_temp.u(31) WHERE id = pg_temp.u(133)$q$, ARRAY['23503']);
    PERFORM pg_temp.expect_error('resolve without an explanation',
        $q$UPDATE issues SET assignee_id = pg_temp.u(32), status = 'resolved' WHERE id = pg_temp.u(131)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('blank explanation',
        $q$UPDATE issues SET assignee_id = pg_temp.u(32), status = 'resolved', resolution = ' ' WHERE id = pg_temp.u(131)$q$, ARRAY['23514']);
    PERFORM pg_temp.expect_error('explanation on an open report',
        $q$UPDATE issues SET resolution = 'Done' WHERE id = pg_temp.u(131)$q$, ARRAY['23514']);
    UPDATE issues SET assignee_id = pg_temp.u(32), status = 'in_progress', version = version + 1 WHERE id = pg_temp.u(131);
    UPDATE issues SET status = 'resolved', resolution = 'Restored from the nightly job', version = version + 1 WHERE id = pg_temp.u(131);
    UPDATE issues SET status = 'closed', version = version + 1 WHERE id = pg_temp.u(131);
    SELECT * INTO i FROM issues WHERE id = pg_temp.u(131);
    IF i.status <> 'closed' OR i.resolution <> 'Restored from the nightly job' OR i.assignee_id <> pg_temp.u(32) THEN
        RAISE EXCEPTION 'closing keeps the explanation and the owner';
    END IF;
    PERFORM pg_temp.expect_error('close without an explanation',
        $q$UPDATE issues SET assignee_id = pg_temp.u(32), status = 'closed' WHERE id = pg_temp.u(132)$q$, ARRAY['23514']);

    -- Open and in-progress reports count once each.
    UPDATE issues SET assignee_id = pg_temp.u(32), status = 'in_progress', version = version + 1 WHERE id = pg_temp.u(132);
    IF (SELECT count(*) FROM issues WHERE office_id = pg_temp.u(10) AND status = 'in_progress') <> 1
       OR (SELECT count(*) FROM issues WHERE office_id = pg_temp.u(10) AND status = 'open') <> 4
       OR (SELECT count(*) FROM issues WHERE office_id = pg_temp.u(10)) <> 6 THEN
        RAISE EXCEPTION 'each report is one row in one state';
    END IF;

    PERFORM pg_temp.expect_error('rewrite triage history', $q$UPDATE issue_changes SET status = status$q$, ARRAY['42501']);
    PERFORM pg_temp.expect_error('delete triage history', $q$DELETE FROM issue_changes$q$, ARRAY['42501']);
END
$t$;

-- Protection of the three history tables must not depend on there being rows
-- to touch. A row-level trigger never fires for an UPDATE or DELETE that
-- matches nothing (an empty table, or WHERE false), so a probe that only
-- passes on populated tables would not prove the guard. The guard is a
-- BEFORE statement-level trigger for UPDATE, DELETE and TRUNCATE. The probes
-- below confirm that structurally, then with statements that match no row,
-- then with the unfiltered statements, and finally that no row changed.
DO $t$
DECLARE
    t text;
    before_count bigint;
    after_count bigint;
BEGIN
    FOREACH t IN ARRAY ARRAY['project_history', 'event_history', 'issue_changes'] LOOP
        IF NOT EXISTS (
            SELECT FROM pg_trigger g
             WHERE g.tgrelid = t::regclass AND NOT g.tgisinternal AND g.tgenabled = 'O'
               AND g.tgtype & 1 = 0     -- statement-level, not per row
               AND g.tgtype & 2 = 2     -- BEFORE
               AND g.tgtype & 8 = 8     -- DELETE
               AND g.tgtype & 16 = 16   -- UPDATE
               AND g.tgtype & 32 = 32   -- TRUNCATE
        ) THEN
            RAISE EXCEPTION '%: needs an enabled BEFORE UPDATE OR DELETE OR TRUNCATE statement trigger', t;
        END IF;

        EXECUTE format('SELECT count(*) FROM %I', t) INTO before_count;

        -- Matching no row at all: only a statement-level trigger can refuse these.
        PERFORM pg_temp.expect_append_only(t || ' update matching no row', format('UPDATE %I SET version = version WHERE false', t));
        PERFORM pg_temp.expect_append_only(t || ' delete matching no row', format('DELETE FROM %I WHERE false', t));
        -- Unfiltered, whatever the table holds.
        PERFORM pg_temp.expect_append_only(t || ' unfiltered update', format('UPDATE %I SET version = version', t));
        PERFORM pg_temp.expect_append_only(t || ' unfiltered delete', format('DELETE FROM %I', t));

        EXECUTE format('SELECT count(*) FROM %I', t) INTO after_count;
        IF before_count IS DISTINCT FROM after_count THEN
            RAISE EXCEPTION '%: refused statements changed the row count from % to %', t, before_count, after_count;
        END IF;
    END LOOP;

    -- Leaf tables can also be checked for TRUNCATE; project_history is
    -- referenced by event_history, so PostgreSQL itself refuses to truncate it
    -- before any trigger could be the cause.
    PERFORM pg_temp.expect_append_only('event_history truncate', 'TRUNCATE event_history');
    PERFORM pg_temp.expect_append_only('issue_changes truncate', 'TRUNCATE issue_changes');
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
[[ "$(count '^DO [$][a-z]*[$]$')" -ge 8 ]] || fail 'expected DO blocks'

while read -r tag; do
    occurrences="$(grep -o -F -- "$tag" "$work/code.sql" | wc -l)"
    ((occurrences % 2 == 0)) || fail "unbalanced dollar quote $tag"
done < <(grep -o '[$][a-z]*[$]' "$work/code.sql" | sort -u)

# Only temporary helpers may be created.
while read -r created; do
    [[ "$created" == *pg_temp.* ]] || fail "SQL may create only pg_temp helpers: $created"
done < <(grep -E -i '^[[:space:]]*CREATE[[:space:]]+(OR[[:space:]]+REPLACE[[:space:]]+)?(FUNCTION|PROCEDURE|TRIGGER|TABLE|VIEW)' "$work/code.sql" || true)

for literal in \
    schedule_events event_assignments event_history time_entries invoices payments invoice_balances \
    research_items recording_references adjoiners adjoiner_references control_points project_notes \
    legend_entries area_limits area_items area_totals issues issue_changes tasks project_assignments \
    project_history "'23514'" "'23505'" "'23503'" "'42501'" 'RAISE EXCEPTION'; do
    grep -qF -- "$literal" "$work/code.sql" || fail "SQL lacks expected content: $literal"
done

if grep -Eiq 'https?://|\b(dblink|COPY|pg_read_file|lo_import)\b' "$work/code.sql"; then
    fail 'SQL must not reach outside the database'
fi

if bash "$self" --bogus >/dev/null 2>&1; then
    fail 'an unknown option must be rejected'
fi

printf 'operations SQL sanity checks passed\n'

# Offline contract tests.
if ! command -v go >/dev/null 2>&1; then
    fail 'go toolchain not found on PATH'
fi

module="$work/module"
mkdir -p "$module"
cp -Rp "$root/go.mod" "$root/go.sum" "$root/internal" "$module/"

# Independence: remove every pre-existing test file from the packages under test.
for pkg in httpapi work support; do
    find "$module/internal/$pkg" -maxdepth 1 -name '*_test.go' -delete
done

http_test="$module/internal/httpapi/operations_contract_test.go"
work_test="$module/internal/work/operations_contract_test.go"
support_test="$module/internal/support/operations_contract_test.go"

cat >"$http_test" <<'GO'
package httpapi

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
)

const (
	opID    = "3c1f5a7e-9b2d-4e6f-8a10-b2c3d4e5f607"
	opChild = "a4b5c6d7-e8f9-4a0b-8c1d-2e3f4a5b6c7d"
	opStaff = "5d6e7f80-91a2-4b3c-8d4e-5f6071829304"
)

// opMember is one `"key":value` member with its raw JSON value.
type opMember struct{ key, raw string }

func opm(key, raw string) opMember { return opMember{key, raw} }

func (m opMember) json() string { return `"` + m.key + `":` + m.raw }

// kind classifies the raw value: s string, b bool, n number, a array, o object.
func (m opMember) kind() byte {
	switch {
	case strings.HasPrefix(m.raw, `"`):
		return 's'
	case m.raw == "true" || m.raw == "false":
		return 'b'
	case strings.HasPrefix(m.raw, "["):
		return 'a'
	case strings.HasPrefix(m.raw, "{"):
		return 'o'
	}
	return 'n'
}

func opObject(members ...opMember) string {
	parts := make([]string, len(members))
	for i, m := range members {
		parts[i] = m.json()
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// opShape is one action of the scope: whether its envelope carries id and
// childId, its required input members and its optional ones.
type opShape struct {
	action          string
	id, child       bool
	required, extra []opMember
}

func (s opShape) envelope(input string, more ...string) string {
	parts := []string{}
	if s.id {
		parts = append(parts, `"id":"`+opID+`"`)
	}
	if s.child {
		parts = append(parts, `"childId":"`+opChild+`"`)
	}
	parts = append(parts, `"input":`+input)
	parts = append(parts, more...)
	return "{" + strings.Join(parts, ",") + "}"
}

func (s opShape) base() []opMember { return append([]opMember(nil), s.required...) }

// variants is the required members alone, then with each optional member added.
func (s opShape) variants() [][]opMember {
	out := [][]opMember{s.base()}
	for _, o := range s.extra {
		out = append(out, append(s.base(), o))
	}
	return out
}

func opShapes() []opShape {
	visit := []opMember{
		opm("title", `"Boundary stakeout"`), opm("activity", `"field"`),
		opm("startsAt", `"2025-03-10T09:00:00-04:00"`), opm("endsAt", `"2025-03-10T10:00:00-04:00"`),
		opm("staffIds", `["`+opStaff+`"]`),
	}
	visitExtra := []opMember{opm("location", `"12 Fixture Road"`), opm("notes", `"Gate code 1234"`), opm("allDay", `false`)}
	timed := []opMember{
		opm("activity", `"field"`), opm("startedAt", `"2025-03-10T10:00:00-04:00"`), opm("billable", `true`), opm("minutes", `45`),
	}
	corrected := append(append([]opMember(nil), timed...), opm("reason", `"Wrong duration"`))
	note := []opMember{opm("note", `"Gate was locked"`)}
	return []opShape{
		{"visit.create", true, false, visit, visitExtra},
		{"visit.edit", true, true, visit, visitExtra},
		{"visit.status", true, true, []opMember{opm("status", `"confirmed"`)}, nil},
		{"time.create", true, false, timed, note},
		{"time.correct", true, true, corrected, note},
		{"time.void", true, true, []opMember{opm("reason", `"Entered twice"`)}, nil},
		{"project.points", true, false, []opMember{opm("collectedPoints", `125`)}, nil},
		{"project.stage", true, false, []opMember{opm("stage", `"field"`)}, []opMember{opm("reason", `"Office-only work"`), opm("outcome", `"approved"`)}},
		{"project.hold", true, false, []opMember{opm("reason", `"Client request"`)}, nil},
		{"project.resume", true, false, nil, nil},
		{"project.archive", true, false, nil, nil},
		{"project.restore", true, false, []opMember{opm("reason", `"Reopened by client"`)}, nil},
		{"project.assign", true, false, []opMember{opm("assignments", `[{"staffId":"`+opStaff+`","duty":"crew"}]`)}, nil},
		{"task.create", true, false, []opMember{opm("title", `"Order title search"`)}, []opMember{opm("dueAt", `"2025-03-12T17:00:00-04:00"`), opm("assigneeId", `"`+opStaff+`"`)}},
		{"task.edit", true, true, []opMember{opm("title", `"Order title search"`)}, []opMember{opm("dueAt", `"2025-03-12T17:00:00-04:00"`), opm("assigneeId", `"`+opStaff+`"`)}},
		{"task.status", true, true, []opMember{opm("status", `"in_progress"`)}, nil},
		{"invoice.create", true, false, []opMember{opm("invoiceNumber", `"INV-500"`), opm("recipient", `"Pat Prospect"`), opm("amount", `"500.00"`)}, []opMember{opm("notes", `"Deposit"`)}},
		{"invoice.send", true, false, []opMember{opm("issuedOn", `"2025-03-01"`), opm("dueOn", `"2025-03-31"`)}, nil},
		{"invoice.void", true, false, []opMember{opm("reason", `"Entered in error"`)}, nil},
		{"payment.record", true, false, []opMember{opm("amount", `"200.00"`), opm("paidOn", `"2025-03-10"`), opm("reference", `"CHK-1001"`)}, nil},
		{"payment.reverse", true, true, []opMember{opm("reason", `"Returned by bank"`)}, nil},
		{"issue.create", false, false, []opMember{
			opm("kind", `"bug"`), opm("module", `"Schedule"`), opm("priority", `"high"`), opm("title", `"Visit missing"`), opm("description", `"It vanished"`),
		}, []opMember{opm("projectId", `"`+opID+`"`), opm("reproduction", `"Create a visit"`), opm("expected", `"Listed"`), opm("actual", `"Absent"`)}},
		{"issue.assign", true, false, []opMember{opm("assigneeId", `"`+opStaff+`"`)}, nil},
		{"issue.status", true, false, []opMember{opm("status", `"resolved"`)}, []opMember{opm("resolution", `"Restored"`)}},
		{"project.production", true, false, []opMember{opm("record", `{"recordType":"research","topic":"Deed chain","status":"in_progress"}`)}, nil},
	}
}

func opReject(t *testing.T, action, body string) {
	t.Helper()
	cmd, err := decodeCommand(action, []byte(body))
	if err == nil {
		t.Fatalf("%s accepted %q as %+v", action, body, cmd)
	}
	if !reflect.DeepEqual(cmd, work.Command{}) {
		t.Fatalf("%s returned a partial command on error: %+v", action, cmd)
	}
}

func opEscape(key string) string { return fmt.Sprintf(`\u%04x%s`, key[0], key[1:]) }

func opTitle(key string) string { return strings.ToUpper(key[:1]) + key[1:] }

func opReplace(members []opMember, i int, with ...opMember) []opMember {
	out := append([]opMember(nil), members[:i]...)
	out = append(out, with...)
	return append(out, members[i+1:]...)
}

// Every action of the scope decodes its documented body, with each optional
// member alone, and the transport-owned fields stay empty.
func TestOpsContractEveryActionDecodesItsShape(t *testing.T) {
	for _, s := range opShapes() {
		t.Run(s.action, func(t *testing.T) {
			for _, members := range s.variants() {
				body := s.envelope(opObject(members...))
				cmd, err := decodeCommand(s.action, []byte(body))
				if err != nil {
					t.Fatalf("rejected %s: %v", body, err)
				}
				wantID, wantChild := "", ""
				if s.id {
					wantID = opID
				}
				if s.child {
					wantChild = opChild
				}
				if cmd.Action != s.action || cmd.ID != wantID || cmd.ChildID != wantChild {
					t.Fatalf("decoded action %q ID %q ChildID %q, want %q %q %q", cmd.Action, cmd.ID, cmd.ChildID, s.action, wantID, wantChild)
				}
				if cmd.OfficeID != "" || cmd.Key != "" || cmd.RequestID != "" || cmd.Version != 0 {
					t.Fatalf("decoder set transport-owned fields: %+v", cmd)
				}
			}
		})
	}
}

// Required members, exact names, no nulls, no duplicates, no wrong types, and
// nothing server-owned can be supplied by the caller.
func TestOpsContractBodiesAreStrict(t *testing.T) {
	serverOwned := []string{
		"staffId", "actorId", "recordedBy", "reportedBy", "voidedBy", "reversedBy", "reversedAt", "voidedAt",
		"recordedAt", "replacesId", "officeId", "version", "jobNumber", "projectNumber", "collected", "balance",
		"paymentStatus", "overdue", "readiness", "heldAt", "archivedAt", "isPrimary", "id", "childId", "key", "requestId",
	}
	wrong := map[byte][]string{
		's': {`true`, `7`, `7.5`, `[]`, `{}`},
		'b': {`"true"`, `1`, `0`, `[]`, `{}`},
		'n': {`"45"`, `45.5`, `true`, `[]`, `{}`},
		'a': {`"x"`, `7`, `true`, `{}`},
	}
	for _, s := range opShapes() {
		t.Run(s.action, func(t *testing.T) {
			for i := range s.required {
				opReject(t, s.action, s.envelope(opObject(append(s.base()[:i:i], s.base()[i+1:]...)...)))
			}
			for _, key := range serverOwned {
				opReject(t, s.action, s.envelope(opObject(append(s.base(), opm(key, `"x"`))...)))
				opReject(t, s.action, s.envelope(opObject(append(s.base(), opm(key, `1`))...)))
			}
			opReject(t, s.action, s.envelope(opObject(append(s.base(), opm("zzUnknown", `"x"`))...)))
			for _, members := range s.variants() {
				for i, m := range members {
					opReject(t, s.action, s.envelope(opObject(append(append([]opMember(nil), members...), m)...)))
					opReject(t, s.action, s.envelope(opObject(opReplace(members, i, opm(m.key, `null`))...)))
					opReject(t, s.action, s.envelope(opObject(opReplace(members, i, opm(opTitle(m.key), m.raw))...)))
					opReject(t, s.action, s.envelope(opObject(opReplace(members, i, opm(strings.ToUpper(m.key), m.raw))...)))
					opReject(t, s.action, s.envelope(opObject(append(append([]opMember(nil), members...), opm(opEscape(m.key), m.raw))...)))
					for _, bad := range wrong[m.kind()] {
						opReject(t, s.action, s.envelope(opObject(opReplace(members, i, opm(m.key, bad))...)))
					}
				}
			}
		})
	}
}

// The envelope names the aggregate and the child exactly when the action needs
// them, and nothing else rides beside input.
func TestOpsContractEnvelopeIsExact(t *testing.T) {
	for _, s := range opShapes() {
		t.Run(s.action, func(t *testing.T) {
			in := opObject(s.base()...)
			opReject(t, s.action, s.envelope(in, `"version":1`))
			opReject(t, s.action, s.envelope(in, `"officeId":"`+opID+`"`))
			opReject(t, s.action, s.envelope(in, `"input":`+in))
			opReject(t, s.action, s.envelope(`[]`))
			opReject(t, s.action, s.envelope(`"x"`))
			opReject(t, s.action, s.envelope(`null`))
			opReject(t, s.action, `{}`)
			opReject(t, s.action, ``)
			opReject(t, s.action, `[]`)
			opReject(t, s.action, s.envelope(in)+`{}`)
			opReject(t, s.action, s.envelope(in)+` x`)
			opReject(t, s.action, s.envelope(in)+"\xff")
			opReject(t, s.action, "\xff"+s.envelope(in))
			if s.id {
				opReject(t, s.action, `{"input":`+in+`}`)
				opReject(t, s.action, strings.Replace(s.envelope(in), `"id":"`+opID+`"`, `"id":7`, 1))
				opReject(t, s.action, strings.Replace(s.envelope(in), `"id":"`+opID+`"`, `"id":null`, 1))
			} else {
				opReject(t, s.action, `{"id":"`+opID+`","input":`+in+`}`)
			}
			if s.child {
				opReject(t, s.action, strings.Replace(s.envelope(in), `"childId":"`+opChild+`",`, ``, 1))
			} else {
				opReject(t, s.action, strings.Replace(s.envelope(in), `"input":`, `"childId":"`+opChild+`","input":`, 1))
			}
		})
	}
}

// Visits and effort are only created, corrected and voided. Nothing deletes
// or edits history in place.
func TestOpsContractHistoryHasNoEditOrDeleteActions(t *testing.T) {
	for _, action := range []string{
		"visit.delete", "time.delete", "time.edit", "time.update", "invoice.delete", "invoice.edit", "payment.delete",
		"payment.edit", "payment.void", "issue.delete", "issue.edit", "project.delete", "project.unarchive", "project.reopen",
	} {
		opReject(t, action, `{"id":"`+opID+`","childId":"`+opChild+`","input":{}}`)
		opReject(t, action, `{"id":"`+opID+`","input":{}}`)
	}
}

// F08.A: exactly one duration form. A manual duration is whole minutes.
func TestOpsContractTimeEntryHasOneDurationForm(t *testing.T) {
	for _, action := range []string{"time.create", "time.correct"} {
		s := opShape{action: action, id: true, child: action == "time.correct"}
		build := func(members ...opMember) string {
			all := []opMember{opm("activity", `"field"`), opm("startedAt", `"2025-03-10T10:00:00-04:00"`), opm("billable", `true`)}
			if action == "time.correct" {
				all = append(all, opm("reason", `"Wrong duration"`))
			}
			return s.envelope(opObject(append(all, members...)...))
		}
		cmd, err := decodeCommand(action, []byte(build(opm("minutes", `45`))))
		if err != nil || cmd.Input.Minutes == nil || *cmd.Input.Minutes != 45 || cmd.Input.EndedAt != "" {
			t.Fatalf("%s minutes form: %+v %v", action, cmd.Input, err)
		}
		cmd, err = decodeCommand(action, []byte(build(opm("endedAt", `"2025-03-10T10:45:00-04:00"`))))
		if err != nil || cmd.Input.Minutes != nil || cmd.Input.EndedAt != "2025-03-10T10:45:00-04:00" {
			t.Fatalf("%s end form: %+v %v", action, cmd.Input, err)
		}
		opReject(t, action, build())
		opReject(t, action, build(opm("minutes", `45`), opm("endedAt", `"2025-03-10T10:45:00-04:00"`)))
		opReject(t, action, build(opm("minutes", `45`), opm("endedAt", `""`)))
		for _, bad := range []string{`"45"`, `45.5`, `true`, `null`, `2147483648`, `-2147483649`, `[45]`, `{"minutes":45}`} {
			opReject(t, action, build(opm("minutes", bad)))
		}
		opReject(t, action, build(opm("endedAt", `45`)))
		// Billability is its own member: no body can supply the worker.
		opReject(t, action, build(opm("minutes", `45`), opm("staffId", `"`+opStaff+`"`)))
	}
}

// Money, measurements and counts travel as text or exact integers, never as
// floating JSON numbers.
func TestOpsContractMeasurementsAreExact(t *testing.T) {
	for _, s := range opShapes() {
		if s.action != "invoice.create" && s.action != "payment.record" {
			continue
		}
		for _, v := range []string{`500`, `500.00`, `5e2`, `true`, `null`, `[]`} {
			members := s.base()
			for i, m := range members {
				if m.key == "amount" {
					opReject(t, s.action, s.envelope(opObject(opReplace(members, i, opm("amount", v))...)))
				}
			}
		}
	}
	for _, v := range []string{`"125"`, `125.5`, `1e2`, `true`, `null`} {
		opReject(t, "project.points", `{"id":"`+opID+`","input":{"collectedPoints":`+v+`}}`)
	}
	opReject(t, "project.points", `{"id":"`+opID+`","input":{"collectedPoints":2147483648}}`)
	for _, field := range []string{"northing", "easting", "elevation", "scaleFactor"} {
		rec := `{"recordType":"control","pointNumber":"BM-1","northing":"1","easting":"2","units":"usft","systemName":"NYSPCS","horizontalDatum":"NAD83","source":"Field","elevation":"3","verticalDatum":"NAVD88","scaleFactor":"1"}`
		bad := strings.Replace(rec, `"`+field+`":"`+map[string]string{"northing": "1", "easting": "2", "elevation": "3", "scaleFactor": "1"}[field]+`"`, `"`+field+`":123.456`, 1)
		if bad == rec {
			t.Fatalf("test bug: %s not replaced", field)
		}
		opReject(t, "project.production", `{"id":"`+opID+`","input":{"record":`+bad+`}}`)
	}
}

// F10.A: exact positive cents, ordered real dates, trimmed text.
func TestOpsContractBillingRules(t *testing.T) {
	for _, a := range []string{"0.01", "0.5", "1", "12.3", "500", "500.00", "999999999999.99", "000000000001"} {
		for _, c := range []billing.Change{
			{Action: "invoice.create", InvoiceNumber: "INV-1", Recipient: "Pat Prospect", Amount: a},
			{Action: "payment.record", Reference: "CHK-1", PaidOn: "2025-03-10", Amount: a},
		} {
			if !c.Valid() {
				t.Fatalf("rejected valid amount %q for %s", a, c.Action)
			}
		}
	}
	for _, a := range []string{
		"", "0", "0.0", "0.00", "00.0", "-1", "-0.01", "+5", " 5", "5 ", "500\n", "1e3", "5e2", ".5", "5.", "500.001", "1.005",
		"1000000000000", "1000000000000.00", "NaN", "Infinity", "1,000", "１２", "5 0",
	} {
		for _, c := range []billing.Change{
			{Action: "invoice.create", InvoiceNumber: "INV-1", Recipient: "Pat Prospect", Amount: a},
			{Action: "payment.record", Reference: "CHK-1", PaidOn: "2025-03-10", Amount: a},
		} {
			if c.Valid() {
				t.Fatalf("accepted invalid amount %q for %s", a, c.Action)
			}
		}
	}
	valid := []billing.Change{
		{Action: "invoice.create", InvoiceNumber: "inv-1", Recipient: "Pat", Amount: "1", Notes: "Deposit"},
		{Action: "invoice.send", IssuedOn: "2025-03-01", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "2025-03-01", DueOn: "2025-03-01"},
		{Action: "invoice.send", IssuedOn: "2024-02-29", DueOn: "2024-03-01"},
		{Action: "invoice.void", Reason: "Entered in error"},
		{Action: "payment.reverse", Reason: "Returned by bank"},
		{Action: "payment.record", Reference: "R-1", PaidOn: "2024-02-29", Amount: "1"},
	}
	for _, c := range valid {
		if !c.Valid() {
			t.Fatalf("rejected valid %+v", c)
		}
	}
	invalid := []billing.Change{
		{Action: "invoice.create", InvoiceNumber: "", Recipient: "Pat", Amount: "1"},
		{Action: "invoice.create", InvoiceNumber: " INV-1", Recipient: "Pat", Amount: "1"},
		{Action: "invoice.create", InvoiceNumber: "INV-1", Recipient: "", Amount: "1"},
		{Action: "invoice.create", InvoiceNumber: "INV-1", Recipient: "Pat ", Amount: "1"},
		{Action: "invoice.create", InvoiceNumber: "INV-1", Recipient: "Pat", Amount: "1", Notes: "  "},
		{Action: "invoice.create", InvoiceNumber: "INV\x00", Recipient: "Pat", Amount: "1"},
		{Action: "invoice.send", IssuedOn: "2025-03-31", DueOn: "2025-03-01"},
		{Action: "invoice.send", IssuedOn: "2025-03-01"},
		{Action: "invoice.send", DueOn: "2025-03-01"},
		{Action: "invoice.send", IssuedOn: "2025-02-30", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "2025-02-29", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "2025-3-1", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "0000-01-01", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "2025-03-01T00:00:00Z", DueOn: "2025-03-31"},
		{Action: "invoice.send", IssuedOn: "2025-03-01 ", DueOn: "2025-03-31"},
		{Action: "invoice.void", Reason: ""},
		{Action: "invoice.void", Reason: "  "},
		{Action: "invoice.void", Reason: " late"},
		{Action: "payment.reverse", Reason: ""},
		{Action: "payment.record", Reference: "", PaidOn: "2025-03-10", Amount: "1"},
		{Action: "payment.record", Reference: " R-1", PaidOn: "2025-03-10", Amount: "1"},
		{Action: "payment.record", Reference: "R-1", PaidOn: "", Amount: "1"},
		{Action: "payment.record", Reference: "R-1", PaidOn: "2025-13-01", Amount: "1"},
		{Action: "payment.record", Reference: "R-1", PaidOn: "2025-03-10", Amount: ""},
		{Action: "payment.void", Reason: "x"},
		{Action: "", Reason: "x"},
	}
	for _, c := range invalid {
		if c.Valid() {
			t.Fatalf("accepted invalid %+v", c)
		}
	}
	for _, a := range []string{"invoice.create", "invoice.send", "invoice.void", "payment.record", "payment.reverse"} {
		if !billing.Action(a) {
			t.Fatalf("%s must be a billing action", a)
		}
	}
	for _, a := range []string{"project.stage", "time.create", "issue.create", "invoice.delete", "payment.void", ""} {
		if billing.Action(a) {
			t.Fatalf("%s must not be a billing action", a)
		}
	}
}

// opRecord decodes one production record through the real command decoder.
func opRecord(raw string) (production.Record, error) {
	cmd, err := decodeCommand("project.production", []byte(`{"id":"`+opID+`","input":{"record":`+raw+`}}`))
	if err != nil || cmd.Input.Record == nil {
		return production.Record{}, err
	}
	return *cmd.Input.Record, nil
}

const (
	opResearch = `{"recordType":"research","topic":"Deed chain","status":"complete","source":"County clerk index","checkedById":"` + opStaff + `"}`
	opRecording = `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk index","book":"0042","page":"007","recordedOn":"2020-02-29"}`
	opControl   = `{"recordType":"control","pointNumber":"BM-01","northing":"1234567.123","easting":"765432.1","units":"usft","systemName":"NYSPCS East","horizontalDatum":"NAD83","source":"Field survey"}`
	opLimits    = `{"recordType":"limits","lotSqft":"10000","source":"Zoning code","allowedPercent":"20"}`
)

// F11: every record kind decodes and validates, and what the reader sees keeps
// its leading zeros.
func TestOpsContractProductionRecordsAcceptValidFacts(t *testing.T) {
	valid := []string{
		opResearch, opRecording, opControl, opLimits,
		`{"recordType":"research","topic":"Zoning","status":"not_applicable"}`,
		`{"recordType":"research","topic":"Flood","status":"needs_review"}`,
		`{"recordType":"research","topic":"Intake","status":"in_progress","finding":"Started","source":"Clerk"}`,
		`{"recordType":"recording","kind":"plat","jurisdiction":"Albany County","source":"Clerk index","instrument":"2019-000123"}`,
		`{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","book":"1","page":"2","instrument":"I-1","documentId":"` + opID + `","documentVersionId":"` + opChild + `"}`,
		`{"recordType":"adjoiner","ownerName":"Pat Owner","source":"Tax roll","parcelReference":"0012-003","zoning":"R-1","lot":"007","subdivision":"Maple Estates"}`,
		`{"recordType":"link","adjoinerId":"` + opID + `","recordingId":"` + opChild + `"}`,
		`{"recordType":"control","pointNumber":"BM-02","northing":"-10.5","easting":"20.25","units":"usft","systemName":"NYSPCS East","horizontalDatum":"NAD83","source":"Field","elevation":"101.5","verticalDatum":"NAVD88","scaleFactor":"0.9999","observedOn":"2024-02-29","geoidModel":"GEOID18","marker":"Rebar"}`,
		`{"recordType":"primary","controlId":"` + opID + `"}`,
		`{"recordType":"note","kind":"general","position":1,"body":"Bearings refer to grid north"}`,
		`{"recordType":"legend","code":"IRF","label":"Iron rod found","symbol":"o"}`,
		`{"recordType":"limits","lotSqft":"10000","source":"Zoning code","allowedSqft":"2000"}`,
		`{"recordType":"limits","lotSqft":"10000","source":"Zoning code","allowedSqft":"0"}`,
		`{"recordType":"limits","lotSqft":"10000","source":"Zoning code","allowedPercent":"0"}`,
		`{"recordType":"limits","lotSqft":"10000","source":"Zoning code","allowedPercent":"100"}`,
		`{"recordType":"limits","lotSqft":"10000.5","source":"Zoning code"}`,
		`{"recordType":"surface","category":"roof","description":"House","areaSqft":"1500","included":true}`,
		`{"recordType":"surface","category":"paving","description":"Pad","areaSqft":"0","included":false}`,
		`{"recordType":"include","surfaceId":"` + opID + `","included":false}`,
	}
	for _, raw := range valid {
		rec, err := opRecord(raw)
		if err != nil {
			t.Fatalf("decoder rejected %s: %v", raw, err)
		}
		if !rec.Valid() {
			t.Fatalf("rejected valid record %s decoded as %+v", raw, rec)
		}
	}
	rec, _ := opRecord(opRecording)
	if rec.Book != "0042" || rec.Page != "007" {
		t.Fatalf("leading zeros lost: %q %q", rec.Book, rec.Page)
	}
	adj, _ := opRecord(`{"recordType":"adjoiner","ownerName":"Pat Owner","source":"Tax roll","parcelReference":"0012-003","lot":"007"}`)
	if adj.ParcelReference != "0012-003" || adj.Lot != "007" {
		t.Fatalf("leading zeros lost: %q %q", adj.ParcelReference, adj.Lot)
	}
	ctl, _ := opRecord(opControl)
	if ctl.Northing != "1234567.123" || ctl.Units != "usft" {
		t.Fatalf("measurement text changed: %+v", ctl)
	}
}

// Records that decode but state something false or incomplete.
func TestOpsContractProductionRecordsRejectInvalidFacts(t *testing.T) {
	ctl := func(extra string) string { return strings.TrimSuffix(opControl, "}") + "," + extra + "}" }
	lim := func(extra string) string { return strings.TrimSuffix(opLimits, "}") + "," + extra + "}" }
	invalid := map[string]string{
		"complete without a checker":    `{"recordType":"research","topic":"Deed","status":"complete","source":"Clerk"}`,
		"complete without a source":     `{"recordType":"research","topic":"Deed","status":"complete","checkedById":"` + opStaff + `"}`,
		"approval inferred from status": `{"recordType":"research","topic":"Deed","status":"approved"}`,
		"certified status":              `{"recordType":"research","topic":"Deed","status":"certified"}`,
		"padded topic":                  `{"recordType":"research","topic":" Deed","status":"in_progress"}`,
		"checker is not an id":          `{"recordType":"research","topic":"Deed","status":"in_progress","checkedById":"ada"}`,
		"book without page":             `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","book":"1"}`,
		"page without book":             `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","page":"1","instrument":"I-1"}`,
		"no book page or instrument":    `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk"}`,
		"impossible recording date":     `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","instrument":"I-1","recordedOn":"2021-02-29"}`,
		"file without a version":        `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","instrument":"I-1","documentId":"` + opID + `"}`,
		"file version without a file":   `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","instrument":"I-1","documentVersionId":"` + opID + `"}`,
		"file that is not an id":        `{"recordType":"recording","kind":"deed","jurisdiction":"Albany County","source":"Clerk","instrument":"I-1","documentId":"x","documentVersionId":"` + opID + `"}`,
		"padded owner":                  `{"recordType":"adjoiner","ownerName":"Pat ","source":"Tax roll"}`,
		"link to nothing":               `{"recordType":"link","adjoinerId":"x","recordingId":"` + opChild + `"}`,
		"elevation without a datum":     ctl(`"elevation":"3"`),
		"scientific coordinate":         strings.Replace(opControl, `"1234567.123"`, `"1e3"`, 1),
		"text coordinate":               strings.Replace(opControl, `"1234567.123"`, `"north"`, 1),
		"zero scale factor":             ctl(`"scaleFactor":"0"`),
		"negative scale factor":         ctl(`"scaleFactor":"-1"`),
		"impossible observation date":   ctl(`"observedOn":"2020-13-01"`),
		"primary that is not an id":     `{"recordType":"primary","controlId":"BM-01"}`,
		"note at position zero":         `{"recordType":"note","kind":"general","position":0,"body":"x"}`,
		"note at a negative position":   `{"recordType":"note","kind":"general","position":-1,"body":"x"}`,
		"competing limits":              lim(`"allowedSqft":"2000"`),
		"percentage above 100":          strings.Replace(opLimits, `"20"`, `"100.01"`, 1),
		"percentage far above 100":      strings.Replace(opLimits, `"20"`, `"101"`, 1),
		"negative percentage":           strings.Replace(opLimits, `"20"`, `"-1"`, 1),
		"zero lot":                      strings.Replace(opLimits, `"10000"`, `"0"`, 1),
		"zero decimal lot":              strings.Replace(opLimits, `"10000"`, `"0.0"`, 1),
		"negative lot":                  strings.Replace(opLimits, `"10000"`, `"-1"`, 1),
		"exponent lot":                  strings.Replace(opLimits, `"10000"`, `"1e4"`, 1),
		"negative direct limit":         `{"recordType":"limits","lotSqft":"10000","source":"Zoning","allowedSqft":"-1"}`,
		"negative surface":              `{"recordType":"surface","category":"roof","description":"House","areaSqft":"-1","included":true}`,
		"surface with no description":   `{"recordType":"surface","category":"roof","description":" ","areaSqft":"1","included":true}`,
		"include that is not an id":     `{"recordType":"include","surfaceId":"x","included":true}`,
	}
	for name, raw := range invalid {
		rec, err := opRecord(raw)
		if err != nil {
			continue // the decoder refused it first, which is also a refusal
		}
		if rec.Valid() {
			t.Fatalf("%s: accepted %s", name, raw)
		}
	}
	// The caller never supplies a record identity or a primary flag.
	yes := true
	if (production.Record{RecordType: "legend", Code: "IRF", Label: "Iron rod", ID: opID}).Valid() ||
		(production.Record{RecordType: "legend", Code: "IRF", Label: "Iron rod", IsPrimary: &yes}).Valid() {
		t.Fatal("a record identity or primary flag was accepted")
	}
	if (production.Record{RecordType: "approval"}).Valid() || (production.Record{}).Valid() {
		t.Fatal("an unknown record type was accepted")
	}
}

// The decoder checks the allowlist of each record type, empty values, types and
// duplicates before the domain check.
func TestOpsContractProductionRecordsAreStrict(t *testing.T) {
	for _, raw := range []string{
		`{"recordType":"research","topic":"","status":"in_progress"}`,
		`{"recordType":"research","topic":"Deed","status":"in_progress","source":""}`,
		`{"recordType":"research","topic":"Deed","status":"in_progress","checkedById":""}`,
		`{"recordType":"approval","topic":"Deed"}`,
		`{"recordType":"Research","topic":"Deed","status":"in_progress"}`,
		`{"topic":"Deed","status":"in_progress"}`,
		`{"recordType":"research","recordType":"research","topic":"Deed","status":"in_progress"}`,
		`{"recordType":"research","topic":"Deed","topic":"Plat","status":"in_progress"}`,
		`{"recordType":"research","topic":"Deed","status":"in_progress","approved":true}`,
		`{"recordType":"research","topic":"Deed","status":"in_progress","id":"` + opID + `"}`,
		`{"recordType":"research","topic":"Deed","status":"in_progress","finding":null}`,
		`{"recordType":"research","topic":"Deed"}`,
		`{"recordType":"link","adjoinerId":"` + opID + `"}`,
		`{"recordType":"link","adjoinerId":"` + opID + `","recordingId":"` + opChild + `","source":"x"}`,
		`{"recordType":"control","pointNumber":"BM","northing":"1","easting":"2","units":"usft","systemName":"S","horizontalDatum":"D","source":"F","isPrimary":true}`,
		`{"recordType":"control","pointNumber":"BM","northing":1,"easting":"2","units":"usft","systemName":"S","horizontalDatum":"D","source":"F"}`,
		`{"recordType":"note","kind":"general","position":"1","body":"x"}`,
		`{"recordType":"note","kind":"general","position":1.5,"body":"x"}`,
		`{"recordType":"surface","category":"roof","description":"House","areaSqft":"1","included":"true"}`,
		`{"recordType":"surface","category":"roof","description":"House","areaSqft":"1"}`,
		`{"recordType":"limits","lotSqft":10000,"source":"Zoning"}`,
		`{"recordType":"primary"}`,
		`"research"`, `[]`, `7`, `null`, `{}`,
	} {
		opReject(t, "project.production", `{"id":"`+opID+`","input":{"record":`+raw+`}}`)
	}
}
GO

cat >"$work_test" <<'GO'
package work

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	opKey     = "3b241101-e2bb-4255-8caf-4136c566a962"
	opReq     = "5c9a1f0e-7d34-4b8a-9e21-0a1b2c3d4e5f"
	opOffice  = "e6000000-0000-4000-8000-00000000000a"
	opProject = "3c1f5a7e-9b2d-4e6f-8a10-b2c3d4e5f607"
	opChild   = "a4b5c6d7-e8f9-4a0b-8c1d-2e3f4a5b6c7d"
	opStaffA  = "5d6e7f80-91a2-4b3c-8d4e-5f6071829304"
	opStaffB  = "6e7f8091-a2b3-4c4d-9e5f-607182930415"
)

var opChildActions = map[string]bool{
	"payment.reverse": true, "time.correct": true, "time.void": true, "visit.edit": true, "visit.status": true,
	"task.edit": true, "task.status": true,
}

var opCreateActions = map[string]bool{"issue.create": true}

// opInput builds a JSON object from base with overrides; "-" removes a member.
func opInput(base, over map[string]string) string {
	merged := map[string]string{}
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range over {
		if v == "-" {
			delete(merged, k)
		} else {
			merged[k] = v
		}
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = `"` + k + `":` + merged[k]
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// opDigest runs the command validation that precedes every write.
func opDigest(t *testing.T, action, input string, mutate ...func(*Command)) error {
	t.Helper()
	var in Input
	if err := json.Unmarshal([]byte(input), &in); err != nil {
		t.Fatalf("test bug: %s input %s: %v", action, input, err)
	}
	c := Command{OfficeID: opOffice, Action: action, ID: opProject, Key: opKey, RequestID: opReq, Version: 3, Input: in}
	if opChildActions[action] {
		c.ChildID = opChild
	}
	if opCreateActions[action] {
		c.ID, c.Version = "", 0
	}
	for _, m := range mutate {
		m(&c)
	}
	_, err := commandDigest(c)
	return err
}

type opCase struct {
	label string
	over  map[string]string
	ok    bool
}

func opRun(t *testing.T, action string, base map[string]string, cases []opCase) {
	t.Helper()
	for _, c := range cases {
		input := opInput(base, c.over)
		err := opDigest(t, action, input)
		if c.ok && err != nil {
			t.Errorf("%s %s: rejected %s: %v", action, c.label, input, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s %s: accepted %s", action, c.label, input)
		}
	}
}

func q(s string) string { return `"` + s + `"` }

var opVisitBase = map[string]string{
	"title": q("Boundary stakeout"), "activity": q("field"),
	"startsAt": q("2025-03-10T09:00:00-04:00"), "endsAt": q("2025-03-10T10:00:00-04:00"),
	"staffIds": `["` + opStaffA + `"]`,
}

// F07.A and F07.B at the command boundary.
func TestOpsContractVisitRules(t *testing.T) {
	cases := []opCase{
		{"base", nil, true},
		{"adjacent second visit", map[string]string{"startsAt": q("2025-03-10T10:00:00-04:00"), "endsAt": q("2025-03-10T11:00:00-04:00")}, true},
		{"crew of two", map[string]string{"staffIds": `["` + opStaffB + `","` + opStaffA + `"]`}, true},
		{"location and private notes", map[string]string{"location": q("12 Fixture Road"), "notes": q("Gate code 1234")}, true},
		{"explicit UTC", map[string]string{"startsAt": q("2025-03-10T13:00:00Z"), "endsAt": q("2025-03-10T14:00:00Z")}, true},
		{"fractional seconds to microseconds", map[string]string{"startsAt": q("2025-03-10T09:00:00.123456-04:00")}, true},
		{"23-hour all-day span", map[string]string{"allDay": `true`, "startsAt": q("2025-03-09T00:00:00-05:00"), "endsAt": q("2025-03-10T00:00:00-04:00")}, true},
		{"25-hour all-day span", map[string]string{"allDay": `true`, "startsAt": q("2025-11-02T00:00:00-04:00"), "endsAt": q("2025-11-03T00:00:00-05:00")}, true},
		{"ordinary all-day span", map[string]string{"allDay": `true`, "startsAt": q("2025-03-11T00:00:00-04:00"), "endsAt": q("2025-03-12T00:00:00-04:00")}, true},

		{"zero length", map[string]string{"endsAt": q("2025-03-10T09:00:00-04:00")}, false},
		{"ends before it starts", map[string]string{"endsAt": q("2025-03-10T08:00:00-04:00")}, false},
		{"same instant in another offset", map[string]string{"endsAt": q("2025-03-10T13:00:00Z")}, false},
		{"local time without an offset", map[string]string{"startsAt": q("2025-03-10T09:00:00")}, false},
		{"end without an offset", map[string]string{"endsAt": q("2025-03-10T10:00:00")}, false},
		{"date only", map[string]string{"startsAt": q("2025-03-10")}, false},
		{"space instead of T", map[string]string{"startsAt": q("2025-03-10 09:00:00-04:00")}, false},
		{"no seconds", map[string]string{"startsAt": q("2025-03-10T09:00-04:00")}, false},
		{"offset beyond 14 hours", map[string]string{"startsAt": q("2025-03-10T09:00:00+14:01")}, false},
		{"offset of 15 hours", map[string]string{"startsAt": q("2025-03-10T09:00:00+15:00")}, false},
		{"seven fractional digits", map[string]string{"startsAt": q("2025-03-10T09:00:00.1234567-04:00")}, false},
		{"year zero", map[string]string{"startsAt": q("0000-01-01T00:00:00Z"), "endsAt": q("0000-01-02T00:00:00Z")}, false},
		{"missing start", map[string]string{"startsAt": "-"}, false},
		{"empty start", map[string]string{"startsAt": q("")}, false},
		{"blank title", map[string]string{"title": q("   ")}, false},
		{"empty title", map[string]string{"title": q("")}, false},
		{"padded title", map[string]string{"title": q(" Stakeout")}, false},
		{"padded location", map[string]string{"location": q("Lot 7 ")}, false},
		{"padded notes", map[string]string{"notes": q(" gate")}, false},
		{"title with NUL", map[string]string{"title": q(`a\u0000b`)}, false},
		{"unknown activity", map[string]string{"activity": q("sleep")}, false},
		{"empty activity", map[string]string{"activity": q("")}, false},
		{"time-only activity client_contact", map[string]string{"activity": q("client_contact")}, false},
		{"time-only activity rework", map[string]string{"activity": q("rework")}, false},
		{"time-only activity administration", map[string]string{"activity": q("administration")}, false},
		{"capitalized activity", map[string]string{"activity": q("Field")}, false},
		{"no crew", map[string]string{"staffIds": `[]`}, false},
		{"the same worker twice", map[string]string{"staffIds": `["` + opStaffA + `","` + opStaffA + `"]`}, false},
		{"the same worker twice, not adjacent", map[string]string{"staffIds": `["` + opStaffA + `","` + opStaffB + `","` + opStaffA + `"]`}, false},
		{"worker that is not an id", map[string]string{"staffIds": `["ada"]`}, false},
		{"upper-case worker id", map[string]string{"staffIds": `["` + strings.ToUpper(opStaffA) + `"]`}, false},
		{"nil worker id", map[string]string{"staffIds": `["00000000-0000-0000-0000-000000000000"]`}, false},
		{"all-day at a non-midnight start", map[string]string{"allDay": `true`}, false},
		{"all-day over two days", map[string]string{"allDay": `true`, "startsAt": q("2025-03-10T00:00:00-04:00"), "endsAt": q("2025-03-12T00:00:00-04:00")}, false},
		{"all-day within one day", map[string]string{"allDay": `true`, "startsAt": q("2025-03-10T00:00:00-04:00"), "endsAt": q("2025-03-10T12:00:00-04:00")}, false},
	}
	opRun(t, "visit.create", opVisitBase, cases)
	opRun(t, "visit.edit", opVisitBase, cases)
}

func TestOpsContractVisitStatusAndTargets(t *testing.T) {
	for _, s := range []string{"confirmed", "completed", "cancelled"} {
		if err := opDigest(t, "visit.status", `{"status":`+q(s)+`}`); err != nil {
			t.Errorf("status %s rejected: %v", s, err)
		}
	}
	for _, s := range []string{"planned", "done", "canceled", "Confirmed", ""} {
		if err := opDigest(t, "visit.status", `{"status":`+q(s)+`}`); err == nil {
			t.Errorf("status %q accepted", s)
		}
	}
	noChild := func(c *Command) { c.ChildID = "" }
	if opDigest(t, "visit.status", `{"status":"confirmed"}`, noChild) == nil || opDigest(t, "visit.edit", opInput(opVisitBase, nil), noChild) == nil {
		t.Error("a visit change without its visit was accepted")
	}
	withChild := func(c *Command) { c.ChildID = opChild }
	if opDigest(t, "visit.create", opInput(opVisitBase, nil), withChild) == nil {
		t.Error("creating a visit with a visit id was accepted")
	}
	noVersion := func(c *Command) { c.Version = 0 }
	for _, a := range []string{"visit.create", "visit.edit"} {
		if opDigest(t, a, opInput(opVisitBase, nil), noVersion) == nil {
			t.Errorf("%s without a strong version was accepted", a)
		}
	}
}

var opTimeBase = map[string]string{
	"activity": q("field"), "startedAt": q("2025-03-10T10:00:00-04:00"), "billable": `true`, "minutes": `45`,
}

// F08.A at the command boundary, for creation and for the replacement of a
// correction.
func TestOpsContractTimeRules(t *testing.T) {
	end := q("2025-03-10T10:45:00-04:00")
	cases := []opCase{
		{"manual minutes", nil, true},
		{"minimum positive duration", map[string]string{"minutes": `1`}, true},
		{"one day", map[string]string{"minutes": `1440`}, true},
		{"explicit end", map[string]string{"minutes": "-", "endedAt": end}, true},
		{"end in another offset", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T14:45:00Z")}, true},
		{"half-hour offset", map[string]string{"startedAt": q("2025-03-10T10:00:00+05:30")}, true},
		{"nonbillable", map[string]string{"billable": `false`}, true},
		{"a note", map[string]string{"note": q("Gate was locked")}, true},
		{"every activity administration", map[string]string{"activity": q("administration")}, true},
		{"every activity client_contact", map[string]string{"activity": q("client_contact")}, true},
		{"every activity rework", map[string]string{"activity": q("rework")}, true},
		{"every activity travel", map[string]string{"activity": q("travel")}, true},
		{"every activity research", map[string]string{"activity": q("research")}, true},
		{"every activity drafting", map[string]string{"activity": q("drafting")}, true},
		{"every activity review", map[string]string{"activity": q("review")}, true},
		{"every activity other", map[string]string{"activity": q("other")}, true},

		{"missing start", map[string]string{"startedAt": "-"}, false},
		{"empty start", map[string]string{"startedAt": q("")}, false},
		{"neither duration form", map[string]string{"minutes": "-"}, false},
		{"both duration forms", map[string]string{"endedAt": end}, false},
		{"zero minutes", map[string]string{"minutes": `0`}, false},
		{"negative minutes", map[string]string{"minutes": `-45`}, false},
		{"end at the start", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T10:00:00-04:00")}, false},
		{"end before the start", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T09:00:00-04:00")}, false},
		{"end at the start in another offset", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T14:00:00Z")}, false},
		{"empty end", map[string]string{"minutes": "-", "endedAt": q("")}, false},
		{"end without an offset", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T10:45:00")}, false},
		{"start with seconds", map[string]string{"startedAt": q("2025-03-10T10:00:30-04:00")}, false},
		{"start with fractional seconds", map[string]string{"startedAt": q("2025-03-10T10:00:00.5-04:00")}, false},
		{"end with seconds", map[string]string{"minutes": "-", "endedAt": q("2025-03-10T10:45:30-04:00")}, false},
		{"start without an offset", map[string]string{"startedAt": q("2025-03-10T10:00:00")}, false},
		{"date-only start never becomes midnight", map[string]string{"startedAt": q("2025-03-10")}, false},
		{"unknown activity", map[string]string{"activity": q("meeting")}, false},
		{"visit-only activity delivery", map[string]string{"activity": q("delivery")}, false},
		{"empty activity", map[string]string{"activity": q("")}, false},
		{"capitalized activity", map[string]string{"activity": q("Field")}, false},
		{"blank note", map[string]string{"note": q("  ")}, false},
		{"padded note", map[string]string{"note": q("gate ")}, false},
	}
	opRun(t, "time.create", opTimeBase, cases)

	// The same facts replace an entry only with a reason.
	correction := map[string]string{"reason": q("Wrong duration")}
	withReason := map[string]string{"activity": opTimeBase["activity"], "startedAt": opTimeBase["startedAt"], "billable": `true`, "minutes": `45`, "reason": correction["reason"]}
	for _, c := range cases {
		if c.over["reason"] != "" {
			continue
		}
		input := opInput(withReason, c.over)
		err := opDigest(t, "time.correct", input)
		if c.ok && err != nil {
			t.Errorf("time.correct %s: rejected %s: %v", c.label, input, err)
		}
		if !c.ok && err == nil {
			t.Errorf("time.correct %s: accepted %s", c.label, input)
		}
	}
	for _, reason := range []string{"-", q(""), q("  "), q(" late"), q("late ")} {
		if err := opDigest(t, "time.correct", opInput(withReason, map[string]string{"reason": reason})); err == nil {
			t.Errorf("time.correct accepted reason %s", reason)
		}
	}
	for _, reason := range []string{q("Entered twice"), q("Wrong job")} {
		if err := opDigest(t, "time.void", `{"reason":`+reason+`}`); err != nil {
			t.Errorf("time.void rejected reason %s: %v", reason, err)
		}
	}
	for _, reason := range []string{`{}`, `{"reason":""}`, `{"reason":"  "}`, `{"reason":" x"}`, `{"reason":"x "}`} {
		if err := opDigest(t, "time.void", reason); err == nil {
			t.Errorf("time.void accepted %s", reason)
		}
	}

	// A void or replacement names its entry; a creation does not.
	noChild := func(c *Command) { c.ChildID = "" }
	withChild := func(c *Command) { c.ChildID = opChild }
	if opDigest(t, "time.void", `{"reason":"x"}`, noChild) == nil || opDigest(t, "time.correct", opInput(withReason, nil), noChild) == nil {
		t.Error("a correction without its entry was accepted")
	}
	if opDigest(t, "time.create", opInput(opTimeBase, nil), withChild) == nil {
		t.Error("a creation naming an entry was accepted")
	}
}

// A manual duration ends after that many elapsed minutes, whatever the offset
// does in between. Legacy date-only totals cannot be turned into an interval.
func TestOpsContractManualMinutesEndAfterTheElapsedMinutes(t *testing.T) {
	type tc struct {
		in   string
		want string
	}
	for _, c := range []tc{
		{`{"startedAt":"2025-03-10T10:00:00-04:00","minutes":45}`, "2025-03-10T14:45:00Z"},
		{`{"startedAt":"2025-03-09T01:30:00-05:00","minutes":60}`, "2025-03-09T07:30:00Z"},
		{`{"startedAt":"2025-11-02T01:30:00-04:00","minutes":60}`, "2025-11-02T06:30:00Z"},
		{`{"startedAt":"2025-11-02T01:30:00-05:00","minutes":60}`, "2025-11-02T07:30:00Z"},
		{`{"startedAt":"2025-03-10T10:00:00-04:00","endedAt":"2025-03-10T15:00:00Z"}`, "2025-03-10T15:00:00Z"},
	} {
		var in Input
		if err := json.Unmarshal([]byte(c.in), &in); err != nil {
			t.Fatal(err)
		}
		start, end, ok := in.interval()
		if !ok || end.UTC().Format(time.RFC3339) != c.want || !end.After(start) {
			t.Errorf("%s: interval %v to %v valid=%t, want end %s", c.in, start, end, ok, c.want)
		}
	}
	var in Input
	if err := json.Unmarshal([]byte(`{"startedAt":"2025-03-10","minutes":45}`), &in); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := in.interval(); ok {
		t.Error("a date-only start was given a time of day")
	}
}

func TestOpsContractCollectedPointsAreCounts(t *testing.T) {
	for _, v := range []string{`0`, `1`, `125`, `2147483647`} {
		if err := opDigest(t, "project.points", `{"collectedPoints":`+v+`}`); err != nil {
			t.Errorf("collectedPoints %s rejected: %v", v, err)
		}
	}
	for _, v := range []string{`-1`, `-2147483648`} {
		if err := opDigest(t, "project.points", `{"collectedPoints":`+v+`}`); err == nil {
			t.Errorf("collectedPoints %s accepted", v)
		}
	}
	if err := opDigest(t, "project.points", `{}`); err == nil {
		t.Error("an absent count was accepted")
	}
}

// opStageAllowed is the F05.C table, written independently of the code.
func opStageAllowed(from, to, outcome, reason string) bool {
	closed := from == "delivered" || from == "complete" || from == "cancelled"
	if to == "cancelled" {
		return reason != "" && outcome == "" && !closed
	}
	switch {
	case from == "research" && to == "field":
		return outcome == ""
	case from == "research" && to == "drafting":
		return outcome == "" && reason != ""
	case from == "field" && to == "drafting":
		return outcome == ""
	case from == "drafting" && to == "review":
		return outcome == ""
	case from == "review" && to == "delivered":
		return outcome == "approved"
	case from == "review" && to == "drafting":
		return outcome == "rework" && reason != ""
	case from == "delivered" && to == "complete":
		return outcome == ""
	}
	return false
}

func opReasonRequired(from, to string) bool {
	return to == "cancelled" || (from == "research" && to == "drafting") || (from == "review" && to == "drafting")
}

// F05.C: the whole stage table. Quote leaves only for research on acceptance,
// which is not a stage command; quoting never jumps to field work; review
// leaves on a recorded outcome; delivery needs approval; terminal stages are
// final; cancellation needs a reason and comes before delivery.
func TestOpsContractStageTable(t *testing.T) {
	stages := []string{"quote", "research", "field", "drafting", "review", "delivered", "complete", "cancelled"}
	targets := append([]string{"research", "quote", "bogus", ""}, stages[2:]...)
	for _, from := range stages {
		for _, to := range targets {
			for _, outcome := range []string{"", "approved", "rework"} {
				for _, reason := range []string{"", "because"} {
					// A reason supplied where none is required is silent in the
					// specification, so only the required cases are asserted.
					if reason != "" && opStageAllowed(from, to, outcome, "") && !opReasonRequired(from, to) {
						continue
					}
					want := opStageAllowed(from, to, outcome, reason)
					got := validStageChange(from, Input{Stage: to, Outcome: outcome, Reason: reason})
					if got != want {
						t.Errorf("%s -> %q outcome %q reason %q: got %t, want %t", from, to, outcome, reason, got, want)
					}
				}
			}
		}
	}
	// Never jump from quoting to field work, or skip approval into delivery.
	if validStageChange("quote", Input{Stage: "field"}) || validStageChange("research", Input{Stage: "delivered", Outcome: "approved"}) ||
		validStageChange("drafting", Input{Stage: "delivered", Outcome: "approved"}) {
		t.Error("a stage was skipped")
	}
}

// The stage command itself offers no way into research or quote and no
// unrecognised outcome.
func TestOpsContractStageCommandIsBounded(t *testing.T) {
	for _, s := range []string{"field", "drafting", "review", "delivered", "complete", "cancelled"} {
		if err := opDigest(t, "project.stage", `{"stage":`+q(s)+`}`); err != nil {
			t.Errorf("stage %s rejected: %v", s, err)
		}
	}
	for _, s := range []string{"research", "quote", "bogus", "", "Field", "done", "archived", "held"} {
		if err := opDigest(t, "project.stage", `{"stage":`+q(s)+`}`); err == nil {
			t.Errorf("stage %q accepted", s)
		}
	}
	for _, o := range []string{"approved", "rework"} {
		if err := opDigest(t, "project.stage", `{"stage":"delivered","outcome":`+q(o)+`}`); err != nil {
			t.Errorf("outcome %s rejected: %v", o, err)
		}
	}
	for _, o := range []string{"denied", "Approved", "pass", " approved"} {
		if err := opDigest(t, "project.stage", `{"stage":"delivered","outcome":`+q(o)+`}`); err == nil {
			t.Errorf("outcome %q accepted", o)
		}
	}
	for _, r := range []string{`"  "`, `" x"`, `"x "`} {
		if err := opDigest(t, "project.stage", `{"stage":"cancelled","reason":`+r+`}`); err == nil {
			t.Errorf("reason %s accepted", r)
		}
	}
	if err := opDigest(t, "project.stage", `{"stage":"cancelled","reason":"Client withdrew"}`); err != nil {
		t.Errorf("cancellation with a reason rejected: %v", err)
	}
}

// F05.D and F05.E commands.
func TestOpsContractHoldArchiveAndRestore(t *testing.T) {
	for _, a := range []string{"project.hold", "project.restore"} {
		if err := opDigest(t, a, `{"reason":"Client request"}`); err != nil {
			t.Errorf("%s with a reason rejected: %v", a, err)
		}
		for _, in := range []string{`{}`, `{"reason":""}`, `{"reason":"  "}`, `{"reason":" x"}`, `{"reason":"x "}`} {
			if err := opDigest(t, a, in); err == nil {
				t.Errorf("%s accepted %s", a, in)
			}
		}
	}
	for _, a := range []string{"project.resume", "project.archive"} {
		if err := opDigest(t, a, `{}`); err != nil {
			t.Errorf("%s rejected: %v", a, err)
		}
		if err := opDigest(t, a, `{"reason":"because"}`); err == nil {
			t.Errorf("%s accepted a reason", a)
		}
	}
	noVersion := func(c *Command) { c.Version = 0 }
	for _, a := range []string{"project.hold", "project.resume", "project.archive", "project.restore", "project.stage", "project.points"} {
		in := map[string]string{
			"project.hold": `{"reason":"x"}`, "project.restore": `{"reason":"x"}`, "project.stage": `{"stage":"field"}`,
			"project.points": `{"collectedPoints":1}`,
		}[a]
		if in == "" {
			in = `{}`
		}
		if opDigest(t, a, in, noVersion) == nil {
			t.Errorf("%s without a strong version was accepted", a)
		}
		if opDigest(t, a, in, func(c *Command) { c.ID = "" }) == nil {
			t.Errorf("%s without a job was accepted", a)
		}
	}
}

// F05.B: duties and tasks.
func TestOpsContractTasksAndDuties(t *testing.T) {
	task := map[string]string{"title": q("Order title search")}
	opRun(t, "task.create", task, []opCase{
		{"title only", nil, true},
		{"assignee and deadline", map[string]string{"assigneeId": q(opStaffA), "dueAt": q("2025-03-12T17:00:00-04:00")}, true},
		{"blank title", map[string]string{"title": q("  ")}, false},
		{"padded title", map[string]string{"title": q(" x")}, false},
		{"assignee that is not an id", map[string]string{"assigneeId": q("ada")}, false},
		{"deadline without an offset", map[string]string{"dueAt": q("2025-03-12T17:00:00")}, false},
		{"deadline as a date", map[string]string{"dueAt": q("2025-03-12")}, false},
		{"deadline offset beyond 14 hours", map[string]string{"dueAt": q("2025-03-12T17:00:00+14:30")}, false},
	})
	for _, s := range []string{"in_progress", "done", "cancelled"} {
		if err := opDigest(t, "task.status", `{"status":`+q(s)+`}`); err != nil {
			t.Errorf("task status %s rejected: %v", s, err)
		}
	}
	for _, s := range []string{"open", "completed", "canceled", "", "Done"} {
		if err := opDigest(t, "task.status", `{"status":`+q(s)+`}`); err == nil {
			t.Errorf("task status %q accepted: tasks never reopen or take unknown states", s)
		}
	}
	duties := func(s string) string { return `{"assignments":` + s + `}` }
	for _, d := range []string{"manager", "researcher", "crew", "drafter", "checker"} {
		if err := opDigest(t, "project.assign", duties(`[{"staffId":"`+opStaffA+`","duty":"`+d+`"}]`)); err != nil {
			t.Errorf("duty %s rejected: %v", d, err)
		}
	}
	if err := opDigest(t, "project.assign", duties(`[{"staffId":"`+opStaffA+`","duty":"crew"},{"staffId":"`+opStaffA+`","duty":"drafter"},{"staffId":"`+opStaffB+`","duty":"crew"}]`)); err != nil {
		t.Errorf("one worker in several duties rejected: %v", err)
	}
	for _, bad := range []string{
		`[{"staffId":"` + opStaffA + `","duty":"surveyor"}]`,
		`[{"staffId":"` + opStaffA + `","duty":"Crew"}]`,
		`[{"staffId":"` + opStaffA + `","duty":""}]`,
		`[{"staffId":"ada","duty":"crew"}]`,
		`[{"staffId":"` + strings.ToUpper(opStaffA) + `","duty":"crew"}]`,
		`[{"staffId":"` + opStaffA + `","duty":"crew"},{"staffId":"` + opStaffA + `","duty":"crew"}]`,
	} {
		if err := opDigest(t, "project.assign", duties(bad)); err == nil {
			t.Errorf("assignments %s accepted", bad)
		}
	}
	if err := opDigest(t, "project.assign", `{}`); err == nil {
		t.Error("an absent assignment list was accepted")
	}
}

// F10.A through the command boundary: the billing fields reach the validator.
func TestOpsContractBillingCommands(t *testing.T) {
	inv := map[string]string{"invoiceNumber": q("INV-500"), "recipient": q("Pat Prospect"), "amount": q("500.00")}
	opRun(t, "invoice.create", inv, []opCase{
		{"base", nil, true},
		{"with notes", map[string]string{"notes": q("Deposit")}, true},
		{"maximum", map[string]string{"amount": q("999999999999.99")}, true},
		{"zero", map[string]string{"amount": q("0.00")}, false},
		{"fractional cents", map[string]string{"amount": q("500.001")}, false},
		{"above the maximum", map[string]string{"amount": q("1000000000000.00")}, false},
		{"negative", map[string]string{"amount": q("-1")}, false},
		{"blank number", map[string]string{"invoiceNumber": q(" ")}, false},
		{"blank recipient", map[string]string{"recipient": q(" ")}, false},
		{"blank notes", map[string]string{"notes": q(" ")}, false},
	})
	opRun(t, "invoice.send", map[string]string{"issuedOn": q("2025-03-01"), "dueOn": q("2025-03-31")}, []opCase{
		{"in order", nil, true},
		{"same day", map[string]string{"dueOn": q("2025-03-01")}, true},
		{"due before issue", map[string]string{"dueOn": q("2025-02-28")}, false},
		{"impossible date", map[string]string{"dueOn": q("2025-02-30")}, false},
	})
	opRun(t, "payment.record", map[string]string{"amount": q("200.00"), "paidOn": q("2025-03-10"), "reference": q("CHK-1001")}, []opCase{
		{"base", nil, true},
		{"zero", map[string]string{"amount": q("0")}, false},
		{"blank reference", map[string]string{"reference": q(" ")}, false},
		{"impossible date", map[string]string{"paidOn": q("2025-02-30")}, false},
	})
	for _, a := range []string{"invoice.void", "payment.reverse"} {
		if err := opDigest(t, a, `{"reason":"Entered in error"}`); err != nil {
			t.Errorf("%s with a reason rejected: %v", a, err)
		}
		if err := opDigest(t, a, `{"reason":"  "}`); err == nil {
			t.Errorf("%s with a blank reason accepted", a)
		}
	}
	if opDigest(t, "payment.reverse", `{"reason":"x"}`, func(c *Command) { c.ChildID = "" }) == nil {
		t.Error("a reversal without its receipt was accepted")
	}
	if opDigest(t, "payment.record", `{"amount":"1","paidOn":"2025-03-10","reference":"R"}`, func(c *Command) { c.ChildID = opChild }) == nil {
		t.Error("recording a receipt against a receipt was accepted")
	}
}

var opIssueBase = map[string]string{
	"kind": q("bug"), "module": q("Schedule"), "priority": q("high"), "title": q("Visit missing"), "description": q("It vanished"),
}

// F12.A and F12.B at the command boundary.
func TestOpsContractIssueRules(t *testing.T) {
	cases := []opCase{
		{"base", nil, true},
		{"kind data", map[string]string{"kind": q("data")}, true},
		{"kind question", map[string]string{"kind": q("question")}, true},
		{"kind feature", map[string]string{"kind": q("feature")}, true},
		{"priority urgent", map[string]string{"priority": q("urgent")}, true},
		{"priority normal", map[string]string{"priority": q("normal")}, true},
		{"priority low", map[string]string{"priority": q("low")}, true},
		{"project reference", map[string]string{"projectId": q(opProject)}, true},
		{"reproduction expected actual", map[string]string{"reproduction": q("Create a visit"), "expected": q("Listed"), "actual": q("Absent")}, true},
		{"unknown kind", map[string]string{"kind": q("incident")}, false},
		{"capitalized kind", map[string]string{"kind": q("Bug")}, false},
		{"unknown priority", map[string]string{"priority": q("critical")}, false},
		{"empty module", map[string]string{"module": q("")}, false},
		{"blank module", map[string]string{"module": q(" ")}, false},
		{"blank title", map[string]string{"title": q(" ")}, false},
		{"blank description", map[string]string{"description": q(" ")}, false},
		{"padded title", map[string]string{"title": q("x ")}, false},
		{"project that is not an id", map[string]string{"projectId": q("job 12")}, false},
		{"blank reproduction", map[string]string{"reproduction": q(" ")}, false},
		{"blank expected", map[string]string{"expected": q(" ")}, false},
		{"blank actual", map[string]string{"actual": q(" ")}, false},
	}
	opRun(t, "issue.create", opIssueBase, cases)

	// A report is created without a target and without a version.
	if opDigest(t, "issue.create", opInput(opIssueBase, nil), func(c *Command) { c.ID = opProject }) == nil {
		t.Error("creating a report with an id was accepted")
	}
	if opDigest(t, "issue.create", opInput(opIssueBase, nil), func(c *Command) { c.Version = 1 }) == nil {
		t.Error("creating a report with a version was accepted")
	}

	// Assignment names an owner. Resolution carries an explanation; progress and
	// closing do not supply a new one.
	if err := opDigest(t, "issue.assign", `{"assigneeId":`+q(opStaffA)+`}`); err != nil {
		t.Errorf("assignment rejected: %v", err)
	}
	for _, bad := range []string{`{"assigneeId":""}`, `{"assigneeId":"ada"}`, `{"assigneeId":"` + strings.ToUpper(opStaffA) + `"}`} {
		if opDigest(t, "issue.assign", bad) == nil {
			t.Errorf("assignment %s accepted", bad)
		}
	}
	good := []string{
		`{"status":"in_progress"}`, `{"status":"resolved","resolution":"Restored from the nightly job"}`, `{"status":"closed"}`,
	}
	for _, in := range good {
		if err := opDigest(t, "issue.status", in); err != nil {
			t.Errorf("issue status %s rejected: %v", in, err)
		}
	}
	for _, in := range []string{
		`{"status":"resolved"}`, `{"status":"resolved","resolution":""}`, `{"status":"resolved","resolution":"  "}`,
		`{"status":"in_progress","resolution":"Done"}`, `{"status":"closed","resolution":"Done"}`,
		`{"status":"open"}`, `{"status":"reopened"}`, `{"status":""}`, `{"status":"Resolved","resolution":"x"}`,
	} {
		if opDigest(t, "issue.status", in) == nil {
			t.Errorf("issue status %s accepted", in)
		}
	}
	for _, a := range []string{"issue.assign", "issue.status"} {
		in := `{"assigneeId":` + q(opStaffA) + `}`
		if a == "issue.status" {
			in = `{"status":"in_progress"}`
		}
		if opDigest(t, a, in, func(c *Command) { c.Version = 0 }) == nil {
			t.Errorf("%s without a strong version was accepted", a)
		}
		if opDigest(t, a, in, func(c *Command) { c.ID = "" }) == nil {
			t.Errorf("%s without a report was accepted", a)
		}
	}
}

// F11 reaches the command only as one valid record.
func TestOpsContractProductionCommand(t *testing.T) {
	if err := opDigest(t, "project.production", `{"record":{"recordType":"research","topic":"Deed","status":"in_progress"}}`); err != nil {
		t.Errorf("a research record was rejected: %v", err)
	}
	for _, in := range []string{
		`{}`,
		`{"record":{"recordType":"research","topic":"Deed","status":"complete"}}`,
		`{"record":{"recordType":"research","topic":"Deed","status":"approved"}}`,
		`{"record":{"recordType":"limits","lotSqft":"10000","source":"Zoning","allowedSqft":"1","allowedPercent":"1"}}`,
		`{"record":{"recordType":"legend","code":"IRF","label":"Iron rod","id":"` + opChild + `"}}`,
	} {
		if opDigest(t, "project.production", in) == nil {
			t.Errorf("project.production accepted %s", in)
		}
	}
}

// The transport-owned parts of every command are checked before any write.
func TestOpsContractCommandIdentity(t *testing.T) {
	in := `{"reason":"Entered twice"}`
	if err := opDigest(t, "time.void", in); err != nil {
		t.Fatalf("baseline rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Command){
		"key is not a version 4 id":      func(c *Command) { c.Key = "3b241101-e2bb-1255-8caf-4136c566a962" },
		"key is upper case":              func(c *Command) { c.Key = strings.ToUpper(opKey) },
		"key is empty":                   func(c *Command) { c.Key = "" },
		"request id is not an id":        func(c *Command) { c.RequestID = "r1" },
		"office is not an id":            func(c *Command) { c.OfficeID = "office" },
		"job is not canonical":           func(c *Command) { c.ID = strings.ToUpper(opProject) },
		"job is the nil id":              func(c *Command) { c.ID = "00000000-0000-0000-0000-000000000000" },
		"entry is not an id":             func(c *Command) { c.ChildID = "entry" },
		"version is zero":                func(c *Command) { c.Version = 0 },
		"version is negative":            func(c *Command) { c.Version = -1 },
	} {
		if opDigest(t, "time.void", in, mutate) == nil {
			t.Errorf("accepted: %s", name)
		}
	}
	// The digest binds the payload, the target and the precondition, and not
	// the key or the correlation id.
	digest := func(mutate func(*Command)) [32]byte {
		var input Input
		if err := json.Unmarshal([]byte(in), &input); err != nil {
			t.Fatal(err)
		}
		c := Command{OfficeID: opOffice, Action: "time.void", ID: opProject, ChildID: opChild, Key: opKey, RequestID: opReq, Version: 3, Input: input}
		mutate(&c)
		d, err := commandDigest(c)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	base := digest(func(*Command) {})
	if digest(func(c *Command) { c.Key = "7a2f4c10-5b6d-4e8f-9a1b-2c3d4e5f6071"; c.RequestID = "9d8c7b6a-5f4e-4d3c-8b2a-1f0e9d8c7b6a" }) != base {
		t.Error("a retry with another correlation id changed the digest")
	}
	for name, mutate := range map[string]func(*Command){
		"another reason":  func(c *Command) { c.Input.Reason = "Wrong job" },
		"another entry":   func(c *Command) { c.ChildID = opStaffA },
		"another job":     func(c *Command) { c.ID = opStaffA },
		"another version": func(c *Command) { c.Version = 4 },
		"another office":  func(c *Command) { c.OfficeID = "e6000000-0000-4000-8000-00000000000b" },
	} {
		if digest(mutate) == base {
			t.Errorf("the digest ignores %s", name)
		}
	}
}
GO

cat >"$support_test" <<'GO'
package support

import "testing"

// F12.B: open to in_progress, resolved, then closed. Nothing is skipped,
// repeated, reversed or reopened.
func TestOpsContractTriageAdvancesOneStepAtATime(t *testing.T) {
	states := []string{"open", "in_progress", "resolved", "closed", "", "reopened", "Open"}
	allowed := map[[2]string]bool{
		{"open", "in_progress"}:     true,
		{"in_progress", "resolved"}: true,
		{"resolved", "closed"}:      true,
	}
	for _, from := range states {
		for _, to := range states {
			if got := transition(from, to); got != allowed[[2]string{from, to}] {
				t.Errorf("%q -> %q: got %t, want %t", from, to, got, allowed[[2]string{from, to}])
			}
		}
	}
}
GO

expected_tests=0
for f in "$http_test" "$work_test" "$support_test"; do
    n="$(grep -c '^func TestOpsContract' "$f" || true)"
    expected_tests=$((expected_tests + n))
done
if ((expected_tests < 1)); then
    fail 'no operations contract tests were generated'
fi

status=0
output="$(
    GOPROXY=off GOFLAGS=-mod=readonly GOWORK=off \
        go -C "$module" test -count=1 -v ./internal/httpapi ./internal/work ./internal/support -run '^TestOpsContract' 2>&1
)" || status=$?

passed="$(grep -c '^--- PASS: TestOpsContract' <<<"$output" || true)"

if ((status != 0)); then
    printf '%s\n' "$output" >&2
    fail "operations contract tests exited with status $status"
fi

if ((passed < expected_tests)); then
    printf '%s\n' "$output" >&2
    fail "$passed top-level tests passed, expected $expected_tests"
fi

printf '%d operations contract tests passed\n' "$passed"
