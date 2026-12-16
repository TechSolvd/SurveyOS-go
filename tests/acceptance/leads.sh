#!/usr/bin/env bash

# Acceptance tests for the E3 lead command contract (docs/technical.md E3,
# F04, issues #10 and #11).
#
#   decodeCommand(action string, body []byte) (work.Command, error)
#
# in package httpapi, for the six lead actions. Envelope: creation carries
# input only, every other action carries id and input.
#
#   lead.create    prospectName, service
#                  optional email, phone, company, siteAddress, county, source,
#                  ownerId, priority, estimatedFee, notes, nextFollowupAt
#   lead.edit      id; the same full replacement members as creation
#   lead.followup  id; channel, happenedAt, outcome; optional note, nextFollowupAt
#   lead.status    id; status
#   lead.archive   id; input is the empty object
#   lead.convert   id; name, proposal (the only boolean) and exactly one client
#                  choice: clientId, or all of kind, clientName, billingAddress
#
# Two modes:
#   leads.sh --emit-sql   Print independent PostgreSQL schema cases for the F04
#                         tables to stdout, and nothing else. The disposable
#                         PostgreSQL integration gate runs it as postgres with
#                         psql -X -v ON_ERROR_STOP=1 on an empty, migrated
#                         database. The cases derive from docs/surveyos.dbml and
#                         assume no stored procedure for lead business logic
#                         (they use only the existing E2 job number function to
#                         create projects, and a temporary pg_temp helper).
#   leads.sh              Offline: static sanity checks of the emitted SQL, then
#                         the decoder contract. Like work.sh it copies go.mod,
#                         go.sum and internal/ into a temporary module, removes
#                         every existing *_test.go file from the copied httpapi
#                         package, writes an independent Go test there and runs
#                         it with GOPROXY=off. No database, no network.
#
# The decoder contract covers shape only: exact case-sensitive member names,
# JSON types (every value is a string except proposal), required members,
# duplicates (also escaped), nulls, unknown members, and that callers can
# supply no actor, status, number, office, key, version or request ID. It
# requires the decoded command to carry the action. Business semantics (blank
# or unknown values, enumerations, timestamps, decimal text, contact rules,
# owner eligibility, lifecycle) belong to the store, so structurally valid but
# semantically odd values must decode.
#
# Before the implementation exists the lead actions are unknown to the decoder
# (every valid case fails) and the SQL fails on the missing leads table: the
# initial red is expected.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E3 lead schema acceptance (docs/surveyos.dbml, F04). Run as postgres on an
-- empty migrated database. Everything is rolled back.
BEGIN;

-- Test helper only, in the session's temporary schema.
CREATE FUNCTION pg_temp.expect_error(label text, stmt text, want_state text)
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
    IF got <> want_state THEN
        RAISE EXCEPTION '%: expected SQLSTATE %, got %', label, want_state, got;
    END IF;
END
$fn$;

-- Contract: columns, types and nullability of the documented tables. Extra
-- additive columns are allowed; missing or different ones are not.
DO $t$
DECLARE
    missing text;
BEGIN
    SELECT string_agg(d.tbl || '.' || d.col || ' ' || d.typ || ' nullable=' || d.nul, ', ')
      INTO missing
      FROM (
        SELECT e.tbl, e.col, e.typ, e.nul
          FROM (VALUES
            ('leads', 'created_at', 'timestamp with time zone', 'NO'),
            ('leads', 'original_inquiry', 'jsonb', 'NO'),
            ('leads', 'id', 'uuid', 'NO'),
            ('leads', 'office_id', 'uuid', 'NO'),
            ('leads', 'owner_id', 'uuid', 'YES'),
            ('leads', 'prospect_name', 'text', 'NO'),
            ('leads', 'company', 'text', 'YES'),
            ('leads', 'email', 'text', 'YES'),
            ('leads', 'phone', 'text', 'YES'),
            ('leads', 'service', 'text', 'NO'),
            ('leads', 'site_address', 'text', 'YES'),
            ('leads', 'county', 'text', 'YES'),
            ('leads', 'source', 'text', 'YES'),
            ('leads', 'priority', 'text', 'NO'),
            ('leads', 'status', 'text', 'NO'),
            ('leads', 'estimated_fee', 'numeric', 'YES'),
            ('leads', 'next_followup_at', 'timestamp with time zone', 'YES'),
            ('leads', 'notes', 'text', 'YES'),
            ('leads', 'archived_at', 'timestamp with time zone', 'YES'),
            ('leads', 'version', 'bigint', 'NO'),
            ('followups', 'id', 'uuid', 'NO'),
            ('followups', 'lead_id', 'uuid', 'NO'),
            ('followups', 'staff_id', 'uuid', 'NO'),
            ('followups', 'happened_at', 'timestamp with time zone', 'NO'),
            ('followups', 'channel', 'text', 'NO'),
            ('followups', 'outcome', 'text', 'NO'),
            ('followups', 'note', 'text', 'YES'),
            ('followups', 'next_followup_at', 'timestamp with time zone', 'YES'),
            ('projects', 'lead_id', 'uuid', 'YES')
          ) AS e(tbl, col, typ, nul)
        EXCEPT
        SELECT c.table_name::text, c.column_name::text, c.data_type::text, c.is_nullable::text
          FROM information_schema.columns AS c
         WHERE c.table_schema = current_schema()
      ) AS d;
    IF missing IS NOT NULL THEN
        RAISE EXCEPTION 'schema differs from docs/surveyos.dbml: %', missing;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns AS c
         WHERE c.table_schema = current_schema() AND c.table_name = 'leads'
           AND c.column_name = 'estimated_fee'
           AND c.numeric_precision = 14 AND c.numeric_scale = 2
    ) THEN
        RAISE EXCEPTION 'leads.estimated_fee must be numeric(14,2)';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns AS c
         WHERE c.table_schema = current_schema() AND c.table_name = 'leads'
           AND c.column_name = 'version' AND c.column_default = '1'
    ) THEN
        RAISE EXCEPTION 'leads.version must default to 1';
    END IF;
END
$t$;

-- Fixtures: two offices, one staff member in each, one client in each.
INSERT INTO offices (id, code, name, time_zone) VALUES
    ('e3000000-0000-4000-8000-00000000000a', 'E3ACC-A', 'E3 Acceptance A', 'America/New_York'),
    ('e3000000-0000-4000-8000-00000000000b', 'E3ACC-B', 'E3 Acceptance B', 'America/New_York');
INSERT INTO users (id) VALUES
    ('e3000000-0000-4000-8000-0000000000a1'),
    ('e3000000-0000-4000-8000-0000000000b1');
INSERT INTO staff (id, user_id, display_name) VALUES
    ('e3000000-0000-4000-8000-0000000000a2', 'e3000000-0000-4000-8000-0000000000a1', 'E3 Staff A'),
    ('e3000000-0000-4000-8000-0000000000b2', 'e3000000-0000-4000-8000-0000000000b1', 'E3 Staff B');
INSERT INTO memberships (office_id, staff_id) VALUES
    ('e3000000-0000-4000-8000-00000000000a', 'e3000000-0000-4000-8000-0000000000a2'),
    ('e3000000-0000-4000-8000-00000000000b', 'e3000000-0000-4000-8000-0000000000b2');
INSERT INTO clients (id, office_id, kind, name) VALUES
    ('e3000000-0000-4000-8000-0000000000a3', 'e3000000-0000-4000-8000-00000000000a', 'organization', 'E3 Client A'),
    ('e3000000-0000-4000-8000-0000000000b3', 'e3000000-0000-4000-8000-00000000000b', 'organization', 'E3 Client B');

-- A minimal lead stores the required members, the original inquiry and one
-- contact (email only here), and defaults the version.
INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, email, service, priority, status) VALUES
    (now(), '{"prospectName":"E3 Prospect","email":"p1@example.invalid","service":"boundary"}'::jsonb,
     'e3000000-0000-4000-8000-0000000000c1', 'e3000000-0000-4000-8000-00000000000a',
     'E3 Prospect', 'p1@example.invalid', 'boundary', 'normal', 'needs_details');

DO $t$
DECLARE
    r leads%ROWTYPE;
BEGIN
    SELECT * INTO r FROM leads WHERE id = 'e3000000-0000-4000-8000-0000000000c1';
    IF r.version <> 1 THEN
        RAISE EXCEPTION 'a new lead must start at version 1, not %', r.version;
    END IF;
    IF r.original_inquiry IS DISTINCT FROM
       '{"prospectName":"E3 Prospect","email":"p1@example.invalid","service":"boundary"}'::jsonb THEN
        RAISE EXCEPTION 'the original inquiry must be stored as given with its JSON field names';
    END IF;
    IF r.owner_id IS NOT NULL OR r.estimated_fee IS NOT NULL OR r.next_followup_at IS NOT NULL
       OR r.archived_at IS NOT NULL OR r.phone IS NOT NULL
       OR r.notes IS NOT NULL OR r.site_address IS NOT NULL THEN
        RAISE EXCEPTION 'optional lead columns must default to NULL';
    END IF;
END
$t$;

-- A fully populated qualified lead owned by a member of the same office.
INSERT INTO leads (created_at, original_inquiry, id, office_id, owner_id, prospect_name, company, email, phone, service,
                   site_address, county, source, priority, status, estimated_fee, next_followup_at, notes) VALUES
    (now(), '{"prospectName":"E3 Full Prospect","email":"p@example.invalid","phone":"+1 518 555 0100","service":"boundary"}'::jsonb,
     'e3000000-0000-4000-8000-0000000000c2', 'e3000000-0000-4000-8000-00000000000a',
     'e3000000-0000-4000-8000-0000000000a2', 'E3 Full Prospect', 'E3 Co', 'p@example.invalid',
     '+1 518 555 0100', 'boundary', '9 Fixture Lane', 'Albany', 'referral', 'high', 'qualified',
     999999999999.99, timestamptz '2026-02-01 09:00:00-05', 'E3 notes');

-- Phone alone is a contact, and the lead may have no site while it is open.
INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, phone, service, priority, status) VALUES
    (now(), '{"prospectName":"E3 Phone Only","phone":"+1 518 555 0101","service":"boundary"}'::jsonb,
     'e3000000-0000-4000-8000-0000000000c3', 'e3000000-0000-4000-8000-00000000000a',
     'E3 Phone Only', '+1 518 555 0101', 'boundary', 'normal', 'needs_details');

DO $t$
DECLARE
    col text;
    id_lead constant text := 'e3000000-0000-4000-8000-0000000000c1';
    id_full constant text := 'e3000000-0000-4000-8000-0000000000c2';
BEGIN
    -- Required columns reject NULL. original_inquiry is immutable, so its NULL
    -- case is an INSERT below.
    FOREACH col IN ARRAY ARRAY['id', 'created_at', 'office_id', 'prospect_name', 'service', 'priority', 'status', 'version']
    LOOP
        PERFORM pg_temp.expect_error('null ' || col, format('UPDATE leads SET %I = NULL WHERE id = %L', col, id_lead), '23502');
    END LOOP;
    -- Optional columns accept NULL. The contact columns and the site of a
    -- qualified lead are constrained and are probed separately.
    FOREACH col IN ARRAY ARRAY['owner_id', 'company', 'county', 'source',
                               'estimated_fee', 'next_followup_at', 'notes', 'archived_at']
    LOOP
        EXECUTE format('UPDATE leads SET %I = NULL WHERE id = %L', col, id_full);
    END LOOP;
    -- A lead that is not qualified needs no site.
    UPDATE leads SET site_address = NULL WHERE id = id_lead::uuid;

    -- Email and phone are independently nullable; at least one must remain.
    UPDATE leads SET email = NULL WHERE id = id_full::uuid;
    PERFORM pg_temp.expect_error('both contacts removed (phone)',
        format('UPDATE leads SET phone = NULL WHERE id = %L', id_full), '23514');
    UPDATE leads SET email = 'p@example.invalid' WHERE id = id_full::uuid;
    UPDATE leads SET phone = NULL WHERE id = id_full::uuid;
    PERFORM pg_temp.expect_error('both contacts removed (email)',
        format('UPDATE leads SET email = NULL WHERE id = %L', id_full), '23514');
    PERFORM pg_temp.expect_error('both contacts removed together',
        format('UPDATE leads SET email = NULL, phone = NULL WHERE id = %L', id_full), '23514');
    UPDATE leads SET phone = '+1 518 555 0100' WHERE id = id_full::uuid;
END
$t$;

-- Each lead insert needs the original inquiry and at least one contact.
SELECT pg_temp.expect_error('lead without contact',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, service, priority, status) VALUES
       (now(), '{"prospectName":"No Contact","service":"boundary"}'::jsonb,
        'e3000000-0000-4000-8000-0000000000c4', 'e3000000-0000-4000-8000-00000000000a',
        'No Contact', 'boundary', 'normal', 'needs_details')$q$,
    '23514');
SELECT pg_temp.expect_error('lead without original inquiry',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, email, service, priority, status) VALUES
       (now(), NULL, 'e3000000-0000-4000-8000-0000000000c4', 'e3000000-0000-4000-8000-00000000000a',
        'No Inquiry', 'n@example.invalid', 'boundary', 'normal', 'needs_details')$q$,
    '23502');
SELECT pg_temp.expect_error('qualified lead without a site',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, email, service, priority, status) VALUES
       (now(), '{"prospectName":"No Site","email":"n@example.invalid","service":"boundary"}'::jsonb,
        'e3000000-0000-4000-8000-0000000000c4', 'e3000000-0000-4000-8000-00000000000a',
        'No Site', 'n@example.invalid', 'boundary', 'normal', 'qualified')$q$,
    '23514');

-- The original inquiry is immutable, and leads are never deleted.
SELECT pg_temp.expect_error('edit the original inquiry',
    $q$UPDATE leads SET original_inquiry = '{"prospectName":"Edited"}'::jsonb WHERE id = 'e3000000-0000-4000-8000-0000000000c1'$q$,
    '42501');
SELECT pg_temp.expect_error('empty the original inquiry',
    $q$UPDATE leads SET original_inquiry = '{}'::jsonb WHERE id = 'e3000000-0000-4000-8000-0000000000c2'$q$,
    '42501');
SELECT pg_temp.expect_error('json null as the original inquiry',
    $q$UPDATE leads SET original_inquiry = 'null'::jsonb WHERE id = 'e3000000-0000-4000-8000-0000000000c3'$q$,
    '42501');
SELECT pg_temp.expect_error('edit every original inquiry',
    $q$UPDATE leads SET original_inquiry = '{"x":1}'::jsonb$q$,
    '42501');
SELECT pg_temp.expect_error('delete a lead',
    $q$DELETE FROM leads WHERE id = 'e3000000-0000-4000-8000-0000000000c3'$q$,
    '42501');
SELECT pg_temp.expect_error('delete every lead',
    $q$DELETE FROM leads$q$,
    '42501');

DO $t$
BEGIN
    IF (SELECT original_inquiry FROM leads WHERE id = 'e3000000-0000-4000-8000-0000000000c1')
       IS DISTINCT FROM '{"prospectName":"E3 Prospect","email":"p1@example.invalid","service":"boundary"}'::jsonb THEN
        RAISE EXCEPTION 'the original inquiry changed through edits of other columns';
    END IF;
    IF (SELECT count(*) FROM leads WHERE id IN ('e3000000-0000-4000-8000-0000000000c1',
        'e3000000-0000-4000-8000-0000000000c2', 'e3000000-0000-4000-8000-0000000000c3')) <> 3 THEN
        RAISE EXCEPTION 'a denied delete removed a lead';
    END IF;
END
$t$;

-- Identity and scope: unique id, existing office, owner a member of that office.
SELECT pg_temp.expect_error('duplicate lead id',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, email, service, priority, status) VALUES
       (now(), '{"prospectName":"Dup","email":"d@example.invalid","service":"boundary"}'::jsonb, 'e3000000-0000-4000-8000-0000000000c1',
        'e3000000-0000-4000-8000-00000000000a', 'Dup', 'd@example.invalid', 'boundary', 'normal', 'needs_details')$q$,
    '23505');
SELECT pg_temp.expect_error('unknown office',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, prospect_name, email, service, priority, status) VALUES
       (now(), '{"prospectName":"Lost","email":"l@example.invalid","service":"boundary"}'::jsonb, 'e3000000-0000-4000-8000-0000000000c9',
        'e3000000-0000-4000-8000-0000000000ff', 'Lost', 'l@example.invalid', 'boundary', 'normal', 'needs_details')$q$,
    '23503');
SELECT pg_temp.expect_error('owner from another office on update',
    $q$UPDATE leads SET owner_id = 'e3000000-0000-4000-8000-0000000000b2' WHERE id = 'e3000000-0000-4000-8000-0000000000c1'$q$,
    '23503');
SELECT pg_temp.expect_error('owner from another office on insert',
    $q$INSERT INTO leads (created_at, original_inquiry, id, office_id, owner_id, prospect_name, email, service, priority, status) VALUES
       (now(), '{"prospectName":"X","email":"x@example.invalid","service":"boundary"}'::jsonb, 'e3000000-0000-4000-8000-0000000000c8',
        'e3000000-0000-4000-8000-00000000000a', 'e3000000-0000-4000-8000-0000000000b2',
        'X', 'x@example.invalid', 'boundary', 'normal', 'needs_details')$q$,
    '23503');
SELECT pg_temp.expect_error('nonexistent owner',
    $q$UPDATE leads SET owner_id = 'e3000000-0000-4000-8000-0000000000fe' WHERE id = 'e3000000-0000-4000-8000-0000000000c1'$q$,
    '23503');

-- numeric(14,2): twelve whole digits fit, thirteen do not.
UPDATE leads SET estimated_fee = 0 WHERE id = 'e3000000-0000-4000-8000-0000000000c1';
UPDATE leads SET estimated_fee = 999999999999.99 WHERE id = 'e3000000-0000-4000-8000-0000000000c1';
SELECT pg_temp.expect_error('estimated fee with thirteen whole digits',
    $q$UPDATE leads SET estimated_fee = 1000000000000.00 WHERE id = 'e3000000-0000-4000-8000-0000000000c1'$q$,
    '22003');

-- Follow-ups append dated attempts under a lead; duplicates of an instant are
-- allowed. An attempt may carry the replacement reminder or leave it empty.
INSERT INTO followups (id, lead_id, staff_id, happened_at, channel, outcome, note, next_followup_at) VALUES
    ('e3000000-0000-4000-8000-0000000000d1', 'e3000000-0000-4000-8000-0000000000c1',
     'e3000000-0000-4000-8000-0000000000a2', timestamptz '2026-01-20 14:30:00-05', 'phone', 'left voicemail', NULL, NULL),
    ('e3000000-0000-4000-8000-0000000000d2', 'e3000000-0000-4000-8000-0000000000c1',
     'e3000000-0000-4000-8000-0000000000a2', timestamptz '2026-01-20 14:30:00-05', 'email', 'asked for a quote', 'note',
     timestamptz '2026-02-03 10:00:00-05');

DO $t$
DECLARE
    col text;
BEGIN
    -- Required columns reject NULL on INSERT (attempts cannot be updated).
    FOREACH col IN ARRAY ARRAY['id', 'lead_id', 'staff_id', 'happened_at', 'channel', 'outcome']
    LOOP
        PERFORM pg_temp.expect_error('null followup ' || col,
            format($f$INSERT INTO followups (id, lead_id, staff_id, happened_at, channel, outcome) VALUES (
                CASE WHEN %1$L = 'id' THEN NULL ELSE 'e3000000-0000-4000-8000-0000000000d5'::uuid END,
                CASE WHEN %1$L = 'lead_id' THEN NULL ELSE 'e3000000-0000-4000-8000-0000000000c1'::uuid END,
                CASE WHEN %1$L = 'staff_id' THEN NULL ELSE 'e3000000-0000-4000-8000-0000000000a2'::uuid END,
                CASE WHEN %1$L = 'happened_at' THEN NULL ELSE now() END,
                CASE WHEN %1$L = 'channel' THEN NULL ELSE 'phone' END,
                CASE WHEN %1$L = 'outcome' THEN NULL ELSE 'x' END)$f$, col),
            '23502');
    END LOOP;
    IF (SELECT count(*) FROM followups WHERE lead_id = 'e3000000-0000-4000-8000-0000000000c1') <> 2 THEN
        RAISE EXCEPTION 'two attempts on the same lead and instant must both be kept';
    END IF;
    IF (SELECT next_followup_at FROM followups WHERE id = 'e3000000-0000-4000-8000-0000000000d1') IS NOT NULL
       OR (SELECT next_followup_at FROM followups WHERE id = 'e3000000-0000-4000-8000-0000000000d2')
          IS DISTINCT FROM timestamptz '2026-02-03 10:00:00-05' THEN
        RAISE EXCEPTION 'an attempt must keep its own next_followup_at, or none';
    END IF;
END
$t$;

-- Follow-ups are immutable: every update and delete is denied.
DO $t$
DECLARE
    col text;
    val text;
BEGIN
    FOR col, val IN
        SELECT * FROM (VALUES
            ('id', quote_literal('e3000000-0000-4000-8000-0000000000d6')),
            ('lead_id', quote_literal('e3000000-0000-4000-8000-0000000000c2')),
            ('staff_id', quote_literal('e3000000-0000-4000-8000-0000000000b2')),
            ('happened_at', 'now()'),
            ('channel', quote_literal('changed')),
            ('outcome', quote_literal('changed')),
            ('note', quote_literal('changed')),
            ('next_followup_at', 'now()'),
            ('note', 'NULL'),
            ('next_followup_at', 'NULL')
        ) AS v(c, x)
    LOOP
        PERFORM pg_temp.expect_error('update followup ' || col || ' to ' || val,
            format('UPDATE followups SET %I = %s WHERE id = %L', col, val, 'e3000000-0000-4000-8000-0000000000d1'), '42501');
    END LOOP;
    PERFORM pg_temp.expect_error('update every followup',
        $q$UPDATE followups SET note = 'bulk'$q$, '42501');
    PERFORM pg_temp.expect_error('delete a followup',
        $q$DELETE FROM followups WHERE id = 'e3000000-0000-4000-8000-0000000000d1'$q$, '42501');
    PERFORM pg_temp.expect_error('delete every followup',
        $q$DELETE FROM followups$q$, '42501');
    IF (SELECT count(*) FROM followups) <> 2
       OR (SELECT channel FROM followups WHERE id = 'e3000000-0000-4000-8000-0000000000d1') <> 'phone' THEN
        RAISE EXCEPTION 'a denied followup mutation changed data';
    END IF;
END
$t$;

SELECT pg_temp.expect_error('followup duplicate id',
    $q$INSERT INTO followups (id, lead_id, staff_id, happened_at, channel, outcome) VALUES
       ('e3000000-0000-4000-8000-0000000000d1', 'e3000000-0000-4000-8000-0000000000c1',
        'e3000000-0000-4000-8000-0000000000a2', now(), 'phone', 'x')$q$,
    '23505');
SELECT pg_temp.expect_error('followup for a missing lead',
    $q$INSERT INTO followups (id, lead_id, staff_id, happened_at, channel, outcome) VALUES
       ('e3000000-0000-4000-8000-0000000000d3', 'e3000000-0000-4000-8000-0000000000fd',
        'e3000000-0000-4000-8000-0000000000a2', now(), 'phone', 'x')$q$,
    '23503');
SELECT pg_temp.expect_error('followup by a missing staff member',
    $q$INSERT INTO followups (id, lead_id, staff_id, happened_at, channel, outcome) VALUES
       ('e3000000-0000-4000-8000-0000000000d4', 'e3000000-0000-4000-8000-0000000000c1',
        'e3000000-0000-4000-8000-0000000000fc', now(), 'phone', 'x')$q$,
    '23503');
SELECT pg_temp.expect_error('delete a lead that has attempts',
    $q$DELETE FROM leads WHERE id = 'e3000000-0000-4000-8000-0000000000c1'$q$,
    '42501');

-- Conversion link: a nullable unique projects.lead_id within the lead's office.
-- Direct jobs have no lead; a lead converts to at most one project.
INSERT INTO projects (id, office_id, client_id, job_number, name, service, site_address) VALUES
    ('e3000000-0000-4000-8000-0000000000e1', 'e3000000-0000-4000-8000-00000000000a',
     'e3000000-0000-4000-8000-0000000000a3', allocate_job_number_at(false, now()), 'Direct one', 'boundary', 'Fixture'),
    ('e3000000-0000-4000-8000-0000000000e2', 'e3000000-0000-4000-8000-00000000000a',
     'e3000000-0000-4000-8000-0000000000a3', allocate_job_number_at(false, now()), 'Direct two', 'boundary', 'Fixture');

INSERT INTO projects (id, office_id, client_id, lead_id, job_number, name, service, site_address) VALUES
    ('e3000000-0000-4000-8000-0000000000e3', 'e3000000-0000-4000-8000-00000000000a',
     'e3000000-0000-4000-8000-0000000000a3', 'e3000000-0000-4000-8000-0000000000c2',
     allocate_job_number_at(true, now()), 'Converted', 'boundary', 'Fixture');

SELECT pg_temp.expect_error('second project for the same lead',
    $q$INSERT INTO projects (id, office_id, client_id, lead_id, job_number, name, service, site_address) VALUES
       ('e3000000-0000-4000-8000-0000000000e4', 'e3000000-0000-4000-8000-00000000000a',
        'e3000000-0000-4000-8000-0000000000a3', 'e3000000-0000-4000-8000-0000000000c2',
        allocate_job_number_at(true, now()), 'Twice', 'boundary', 'Fixture')$q$,
    '23505');
SELECT pg_temp.expect_error('project in another office linked to the lead',
    $q$INSERT INTO projects (id, office_id, client_id, lead_id, job_number, name, service, site_address) VALUES
       ('e3000000-0000-4000-8000-0000000000e5', 'e3000000-0000-4000-8000-00000000000b',
        'e3000000-0000-4000-8000-0000000000b3', 'e3000000-0000-4000-8000-0000000000c1',
        allocate_job_number_at(true, now()), 'Cross office', 'boundary', 'Fixture')$q$,
    '23503');
SELECT pg_temp.expect_error('project linked to a missing lead',
    $q$INSERT INTO projects (id, office_id, client_id, lead_id, job_number, name, service, site_address) VALUES
       ('e3000000-0000-4000-8000-0000000000e6', 'e3000000-0000-4000-8000-00000000000a',
        'e3000000-0000-4000-8000-0000000000a3', 'e3000000-0000-4000-8000-0000000000fb',
        allocate_job_number_at(true, now()), 'Orphan', 'boundary', 'Fixture')$q$,
    '23503');
SELECT pg_temp.expect_error('delete a converted lead',
    $q$DELETE FROM leads WHERE id = 'e3000000-0000-4000-8000-0000000000c2'$q$,
    '42501');
SELECT pg_temp.expect_error('relink a project to a second lead holding a project',
    $q$UPDATE projects SET lead_id = 'e3000000-0000-4000-8000-0000000000c2' WHERE id = 'e3000000-0000-4000-8000-0000000000e1'$q$,
    '23505');

DO $t$
BEGIN
    IF (SELECT count(*) FROM projects WHERE lead_id IS NULL
         AND id IN ('e3000000-0000-4000-8000-0000000000e1', 'e3000000-0000-4000-8000-0000000000e2')) <> 2 THEN
        RAISE EXCEPTION 'direct jobs without a lead must coexist';
    END IF;
    IF (SELECT count(*) FROM projects WHERE lead_id = 'e3000000-0000-4000-8000-0000000000c2') <> 1 THEN
        RAISE EXCEPTION 'a converted lead must have exactly one project';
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
[[ "$(count -i -e '(^|[^A-Za-z_])(COMMIT|SAVEPOINT|PREPARE TRANSACTION)')" == 0 ]] || fail 'SQL must not commit or end the transaction early'
[[ "$(count '^[[:space:]]*[\]')" == 0 ]] || fail 'SQL must not contain psql meta-commands'
[[ "$(count '^DO [$][a-z]*[$]$')" -ge 3 ]] || fail 'expected DO blocks'

while read -r tag; do
    occurrences="$(grep -o -F -- "$tag" "$work/code.sql" | wc -l)"
    ((occurrences % 2 == 0)) || fail "unbalanced dollar quote $tag"
done < <(grep -o '[$][a-z]*[$]' "$work/code.sql" | sort -u)

# Only temporary helpers may be created: lead behavior is not in the database.
while read -r created; do
    [[ "$created" == *pg_temp.* ]] || fail "SQL may create only pg_temp helpers: $created"
done < <(grep -E -i '^[[:space:]]*CREATE[[:space:]]+(OR[[:space:]]+REPLACE[[:space:]]+)?(FUNCTION|PROCEDURE|TRIGGER|TABLE|VIEW)' "$work/code.sql" || true)

for literal in \
    leads followups lead_id estimated_fee next_followup_at original_inquiry \
    "'23502'" "'23503'" "'23505'" "'23514'" "'22003'" "'42501'" \
    999999999999.99 1000000000000.00 'RAISE EXCEPTION'; do
    grep -qF -- "$literal" "$work/code.sql" || fail "SQL lacks expected content: $literal"
done

if grep -Eiq 'https?://|\b(dblink|COPY|pg_read_file|lo_import)\b' "$work/code.sql"; then
    fail 'SQL must not reach outside the database'
fi

if bash "$self" --bogus >/dev/null 2>&1; then
    fail 'an unknown option must be rejected'
fi

printf 'leads SQL sanity checks passed\n'

# Offline decoder contract.
if ! command -v go >/dev/null 2>&1; then
    fail 'go toolchain not found on PATH'
fi

module="$work/module"
mkdir -p "$module"
cp -Rp "$root/go.mod" "$root/go.sum" "$root/internal" "$module/"

# Independence: remove every pre-existing test file from the copied package.
find "$module/internal/httpapi" -maxdepth 1 -name '*_test.go' -delete

test_file="$module/internal/httpapi/leads_contract_test.go"

cat >"$test_file" <<'GO'
package httpapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
)

const (
	lcLead   = "3c1f5a7e-9b2d-4e6f-8a10-b2c3d4e5f607"
	lcOwner  = "5e7a9c1b-3d2f-4b8a-9c6d-e0f1a2b3c4d5"
	lcClient = "a4b5c6d7-e8f9-4a0b-8c1d-2e3f4a5b6c7d"
	lcOther  = "0b9d4e6a-1c2f-4a7b-8d3e-5f6a7b8c9d0e"
)

// lcField is one raw JSON member: key is written between quotes exactly as
// given (so it may hold an escape) and val is raw JSON.
type lcField struct{ key, val string }

func lcObject(f []lcField) string {
	parts := make([]string, len(f))
	for i, x := range f {
		parts[i] = `"` + x.key + `":` + x.val
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func lcWithout(f []lcField, key string) []lcField {
	var out []lcField
	for _, x := range f {
		if x.key != key {
			out = append(out, x)
		}
	}
	return out
}

func lcWith(f []lcField, key, val string) []lcField {
	out := append([]lcField(nil), f...)
	for i := range out {
		if out[i].key == key {
			out[i].val = val
			return out
		}
	}
	return append(out, lcField{key, val})
}

func lcPlus(f []lcField, extra ...lcField) []lcField {
	return append(append([]lcField(nil), f...), extra...)
}

func lcFirst(first lcField, f []lcField) []lcField {
	return append([]lcField{first}, f...)
}

func lcRename(f []lcField, from, to string) []lcField {
	out := append([]lcField(nil), f...)
	for i := range out {
		if out[i].key == from {
			out[i].key = to
		}
	}
	return out
}

// lcEscape spells the first character of key as a JSON unicode escape.
func lcEscape(key string) string { return fmt.Sprintf(`\u%04x%s`, key[0], key[1:]) }

func lcTitle(key string) string { return strings.ToUpper(key[:1]) + key[1:] }

func lcQ(s string) string { return `"` + s + `"` }

var (
	lcStringWrong = []string{`1`, `0`, `1.5`, `-1`, `true`, `false`, `[]`, `{}`, `["x"]`, `{"a":"b"}`}
	lcBoolWrong   = []string{`"true"`, `"false"`, `"yes"`, `""`, `1`, `0`, `[]`, `{}`, `[true]`}

	// Names a caller must never be able to set, in the envelope or the input.
	lcInjection = []string{
		"actor", "actorId", "actorStaffId", "createdBy", "staffId", "userId", "recordedBy",
		"officeId", "key", "idempotencyKey", "version", "requestId", "action",
		"status", "jobNumber", "jobNo", "number", "projectNumber", "proposalNumber", "quoteNumber",
		"projectId", "leadId", "archivedAt", "createdAt", "convertedAt", "stage",
		"originalInquiry", "attempts", "followups", "extra", "unknown",
	}

	// Every member name any lead or legacy action knows.
	lcEveryKey = []string{
		"prospectName", "service", "email", "phone", "company", "siteAddress", "county", "source", "ownerId",
		"priority", "estimatedFee", "notes", "nextFollowupAt", "channel", "happenedAt", "outcome", "note",
		"status", "name", "proposal", "clientId", "kind", "clientName", "billingAddress",
		"assignments", "title", "assigneeId", "dueAt", "primary", "targetDate", "estimatedPoints", "estimatedFieldMinutes",
	}
)

func lcWrong(key string) []string {
	switch key {
	case "proposal":
		return lcBoolWrong
	case "estimatedFee":
		return append([]string{`12.50`, `1e3`}, lcStringWrong...)
	}
	return lcStringWrong
}

func lcForeignValue(key string) string {
	switch key {
	case "proposal", "primary":
		return `true`
	case "assignments":
		return `[]`
	case "estimatedPoints", "estimatedFieldMinutes":
		// Integer fields: a string would be rejected for its type even if the
		// member were wrongly allowlisted, masking the regression.
		return `1`
	}
	return `"x"`
}

func lcOptionalLead() []lcField {
	return []lcField{
		{"email", `"pat@example.test"`}, {"phone", `"+1 518 555 0100"`}, {"company", `"Pat Holdings LLC"`},
		{"siteAddress", `"9 Fixture Lane, Troy, NY"`}, {"county", `"Rensselaer"`}, {"source", `"referral"`},
		{"ownerId", lcQ(lcOwner)}, {"priority", `"high"`}, {"estimatedFee", `"1234.50"`},
		{"notes", `"Call after 5pm"`}, {"nextFollowupAt", `"2026-02-01T09:00:00-05:00"`},
	}
}

// lcSpec describes one action shape and a valid input for it.
type lcSpec struct {
	name, action       string
	hasID              bool
	required, optional []lcField
}

func (s lcSpec) all() []lcField {
	return append(append([]lcField(nil), s.required...), s.optional...)
}

func (s lcSpec) isRequired(key string) bool {
	for _, f := range s.required {
		if f.key == key {
			return true
		}
	}
	return false
}

func (s lcSpec) has(key string) bool {
	for _, f := range s.all() {
		if f.key == key {
			return true
		}
	}
	return false
}

func (s lcSpec) idFields() []lcField {
	if s.hasID {
		return []lcField{{"id", lcQ(lcLead)}}
	}
	return nil
}

func (s lcSpec) id() string {
	if s.hasID {
		return lcLead
	}
	return ""
}

func (s lcSpec) top(in []lcField) []lcField {
	return append(s.idFields(), lcField{"input", lcObject(in)})
}

func (s lcSpec) body(in []lcField) string { return lcObject(s.top(in)) }

func lcSpecs() []lcSpec {
	create := []lcField{{"prospectName", `"Pat Prospect"`}, {"service", `"boundary"`}}
	return []lcSpec{
		{"lead.create", "lead.create", false, create, lcOptionalLead()},
		{"lead.edit", "lead.edit", true, create, lcOptionalLead()},
		{
			"lead.followup", "lead.followup", true,
			[]lcField{{"channel", `"phone"`}, {"happenedAt", `"2026-01-20T14:30:00-05:00"`}, {"outcome", `"left voicemail"`}},
			[]lcField{{"note", `"Asked for a quote"`}, {"nextFollowupAt", `"2026-02-03T10:00:00-05:00"`}},
		},
		{"lead.status", "lead.status", true, []lcField{{"status", `"qualified"`}}, nil},
		{"lead.archive", "lead.archive", true, nil, nil},
		{
			"lead.convert existing client", "lead.convert", true,
			[]lcField{{"name", `"Lot 7 Survey"`}, {"proposal", `true`}, {"clientId", lcQ(lcClient)}}, nil,
		},
		{
			"lead.convert new client", "lead.convert", true,
			[]lcField{
				{"name", `"Lot 7 Survey"`}, {"proposal", `false`}, {"kind", `"person"`},
				{"clientName", `"Pat Prospect"`}, {"billingAddress", `"1 Fixture Way, Albany, NY"`},
			}, nil,
		},
	}
}

// lcFlat marshals the decoded input and returns its leaf values by wire name
// and every nonempty string leaf, sorted. It does not depend on Go field names.
func lcWalk(v any, key string, keyed map[string]any, strs *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			lcWalk(e, k, keyed, strs)
		}
	case string:
		keyed[key] = x
		if x != "" {
			*strs = append(*strs, x)
		}
	default:
		keyed[key] = x
	}
}

func lcFlat(t *testing.T, in work.Input) (map[string]any, []string) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal decoded input: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decoded input is not an object: %v", err)
	}
	keyed := map[string]any{}
	var strs []string
	lcWalk(m, "", keyed, &strs)
	sort.Strings(strs)
	return keyed, strs
}

// lcAccepts requires success, an unmodified body, the action echoed, the
// aggregate id, no transport-owned fields, and every supplied string value
// (and nothing else) present in the decoded input.
func lcAccepts(t *testing.T, s lcSpec, body string, members []lcField) work.Command {
	t.Helper()
	in := []byte(body)
	cmd, err := decodeCommand(s.action, in)
	if err != nil {
		t.Fatalf("%s rejected %s: %v", s.action, body, err)
	}
	if string(in) != body {
		t.Fatalf("%s modified the caller's body", s.action)
	}
	if cmd.Action != s.action {
		t.Fatalf("%s decoded Action %q", s.action, cmd.Action)
	}
	if cmd.ID != s.id() || cmd.ChildID != "" {
		t.Fatalf("%s decoded ID %q ChildID %q, want %q and empty", s.action, cmd.ID, cmd.ChildID, s.id())
	}
	if cmd.OfficeID != "" || cmd.Key != "" || cmd.RequestID != "" || cmd.Version != 0 {
		t.Fatalf("%s set transport-owned fields: %+v", s.action, cmd)
	}
	keyed, got := lcFlat(t, cmd.Input)
	var want []string
	wantProposal := false
	for _, f := range members {
		var v any
		if err := json.Unmarshal([]byte(f.val), &v); err != nil {
			t.Fatalf("test bug: %s value %s: %v", f.key, f.val, err)
		}
		switch x := v.(type) {
		case string:
			if x != "" {
				want = append(want, x)
				if keyed[f.key] != x {
					t.Fatalf("%s decoded member %q as %v, want %q", s.action, f.key, keyed[f.key], x)
				}
			}
		case bool:
			if f.key != "proposal" {
				t.Fatalf("test bug: unexpected boolean member %s", f.key)
			}
			wantProposal = x
		}
	}
	sort.Strings(want)
	if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Fatalf("%s decoded string values\n  %q\nwant\n  %q\nfrom %s", s.action, got, want, body)
	}
	if p, _ := keyed["proposal"].(bool); p != wantProposal {
		t.Fatalf("%s decoded proposal %v, want %v", s.action, keyed["proposal"], wantProposal)
	}
	return cmd
}

func lcRejects(t *testing.T, action, body string) {
	t.Helper()
	cmd, err := decodeCommand(action, []byte(body))
	if err == nil {
		t.Fatalf("%s accepted %q as %+v", action, body, cmd)
	}
	if !reflect.DeepEqual(cmd, work.Command{}) {
		t.Fatalf("%s returned a partial command on error: %+v", action, cmd)
	}
}

// lcRejectsEscaped rejects body after proving the wire bytes contain the JSON
// unicode escape rather than the decoded character.
func lcRejectsEscaped(t *testing.T, action, body, escaped string) {
	t.Helper()
	if escaped == "" || escaped[0] != 92 || !strings.Contains(body, escaped) {
		t.Fatalf("test bug: %q lacks escape %q", body, escaped)
	}
	lcRejects(t, action, body)
}

type lcValidCase struct {
	name    string
	s       lcSpec
	members []lcField
	body    string
}

func lcPretty(s lcSpec, in []lcField) string {
	parts := make([]string, len(in))
	for i, f := range in {
		parts[i] = `"` + f.key + `" : ` + f.val
	}
	input := "{ }"
	if len(parts) > 0 {
		input = "{\n\t" + strings.Join(parts, " ,\n\t") + "\n  }"
	}
	id := ""
	if s.hasID {
		id = ` "id" :  "` + lcLead + `" ,`
	}
	return "\r\n\t{\r\n  " + id + "\n \"input\" : " + input + "\r\n}\r\n "
}

func lcValidCases() []lcValidCase {
	var out []lcValidCase
	add := func(name string, s lcSpec, members []lcField, body string) {
		if body == "" {
			body = s.body(members)
		}
		out = append(out, lcValidCase{name + " / " + s.name, s, members, body})
	}
	for _, s := range lcSpecs() {
		all := s.all()
		rev := make([]lcField, len(all))
		for i, f := range all {
			rev[len(all)-1-i] = f
		}
		add("required only", s, s.required, "")
		add("every member", s, all, "")
		add("reversed members", s, rev, "")
		add("pretty printed", s, all, lcPretty(s, all))
		add("pretty required only", s, s.required, lcPretty(s, s.required))
		add("padded", s, all, "\n \t"+s.body(all)+"\r\n")
		add("input before id", s, all, lcObject(append([]lcField{{"input", lcObject(all)}}, s.idFields()...)))
	}

	// Structurally valid values whose meaning is the store's business.
	create := lcSpecBy("lead.create")
	edit := lcSpecBy("lead.edit")
	followup := lcSpecBy("lead.followup")
	status := lcSpecBy("lead.status")
	existing := lcSpecBy("lead.convert existing client")
	fresh := lcSpecBy("lead.convert new client")
	add("unicode and escapes", create, []lcField{
		{"prospectName", `"Zoë \"Z\" O'Neil \\ 日本 😀"`}, {"service", `"boundary"`},
		{"notes", `"line1\nline2\ttab é 😀 \/"`},
	}, "")
	add("long text", edit, []lcField{
		{"prospectName", `"Pat Prospect"`}, {"service", `"boundary"`}, {"notes", lcQ(strings.Repeat("n", 20000))},
	}, "")
	add("blank required values", create, []lcField{{"prospectName", `""`}, {"service", `"   "`}}, "")
	add("no email and no phone", create, create.required, "")
	add("odd optional values", edit, lcPlus(edit.required,
		lcField{"email", `"not-an-email"`}, lcField{"phone", `"x"`}, lcField{"priority", `"urgent"`},
		lcField{"estimatedFee", `"-1"`}, lcField{"nextFollowupAt", `"soon"`}, lcField{"source", `""`}), "")
	add("fee text is opaque", create, lcPlus(create.required, lcField{"estimatedFee", `"1234567890123.456"`}), "")
	add("blank optional values", create, lcPlus(create.required,
		lcField{"email", `""`}, lcField{"notes", `""`}, lcField{"estimatedFee", `""`}, lcField{"nextFollowupAt", `""`}), "")
	add("odd followup values", followup, []lcField{
		{"channel", `"carrier pigeon"`}, {"happenedAt", `"tomorrow-ish"`}, {"outcome", `""`}, {"nextFollowupAt", `""`},
	}, "")
	for _, v := range []string{"needs_details", "qualified", "lost", "converted", "archived", "bogus", "QUALIFIED", ""} {
		add("status "+v, status, []lcField{{"status", lcQ(v)}}, "")
	}
	add("convert with a blank job name", existing, lcWith(existing.required, "name", `""`), "")
	add("convert proposal true", fresh, lcWith(fresh.required, "proposal", `true`), "")
	add("convert proposal false", existing, lcWith(existing.required, "proposal", `false`), "")
	add("convert odd new client values", fresh, lcWith(lcWith(fresh.required, "kind", `"alien"`), "billingAddress", `"n/a"`), "")
	return out
}

func lcSpecBy(name string) lcSpec {
	for _, s := range lcSpecs() {
		if s.name == name {
			return s
		}
	}
	panic("no spec " + name)
}

func TestLeadContractValidCommands(t *testing.T) {
	for _, c := range lcValidCases() {
		t.Run(c.name, func(t *testing.T) {
			lcAccepts(t, c.s, c.body, c.members)
		})
	}
}

func TestLeadContractUnknownAction(t *testing.T) {
	valid := map[string]string{}
	for _, s := range lcSpecs() {
		valid[s.name] = s.body(s.all())
	}
	for _, action := range []string{
		"", " ", "lead", "lead.", "leads", "lead.delete", "lead.unarchive", "lead.conversion", "lead.close",
		"lead.update", "lead.followups", "lead.view", "Lead.Create", "LEAD.CREATE", "lead.Create", "lead.create ",
		" lead.create", "lead.create\n", "lead/create", "lead.convert;", "lead.convert\x00",
	} {
		for from, body := range valid {
			t.Run(fmt.Sprintf("%q with the %s body", action, from), func(t *testing.T) {
				lcRejects(t, action, body)
			})
		}
	}
}

// Every body is valid for exactly one lead action: the shape, not the caller,
// selects the action.
func TestLeadContractCrossActionBodies(t *testing.T) {
	legacy := map[string]string{
		"client.create":  `{"input":{"kind":"person","name":"A","billingAddress":"B"}}`,
		"project.create": `{"input":{"clientId":"` + lcClient + `","name":"N","service":"s","siteAddress":"a","proposal":true}}`,
		"task.status":    `{"id":"` + lcLead + `","childId":"` + lcOther + `","input":{"status":"done"}}`,
		"project.assign": `{"id":"` + lcLead + `","input":{"assignments":[]}}`,
	}
	for _, from := range lcSpecs() {
		for _, in := range [][]lcField{from.all(), from.required} {
			body := from.body(in)
			for _, to := range lcSpecs() {
				if to.action == from.action {
					continue
				}
				t.Run(from.name+" body as "+to.action, func(t *testing.T) {
					lcRejects(t, to.action, body)
				})
			}
			for action := range legacy {
				t.Run(from.name+" body as "+action, func(t *testing.T) {
					lcRejects(t, action, body)
				})
			}
		}
	}
	for action, body := range legacy {
		for _, to := range lcSpecs() {
			t.Run(action+" body as "+to.action, func(t *testing.T) {
				lcRejects(t, to.action, body)
			})
		}
	}
}

func TestLeadContractExistingActionsStillDecode(t *testing.T) {
	for action, body := range map[string]string{
		"client.create":  `{"input":{"kind":"person","name":"A","billingAddress":"B"}}`,
		"project.create": `{"input":{"clientId":"` + lcClient + `","name":"N","service":"s","siteAddress":"a","proposal":false}}`,
		"project.assign": `{"id":"` + lcLead + `","input":{"assignments":[]}}`,
		"task.status":    `{"id":"` + lcLead + `","childId":"` + lcOther + `","input":{"status":"done"}}`,
	} {
		cmd, err := decodeCommand(action, []byte(body))
		if err != nil || cmd.Action != action {
			t.Fatalf("%s: %+v, %v", action, cmd, err)
		}
	}
}

func TestLeadContractMalformedEnvelope(t *testing.T) {
	for _, s := range lcSpecs() {
		t.Run(s.name, func(t *testing.T) {
			full := s.body(s.all())
			lcAccepts(t, s, full, s.all())
			// Every proper prefix of a JSON object is malformed, including empty.
			for i := range len(full) {
				lcRejects(t, s.action, full[:i])
			}
			for _, bad := range []string{
				``, ` `, "\n", `null`, `[]`, `{}`, `""`, `"x"`, `1`, `true`, `x`, `{`, `}`, `{]`, `{,}`, `{"input":}`,
				`[` + full + `]`, `"` + full + `"`,
				full + full, full + ` x`, full + `,`, full + `}`, full + "\x00", "\x00" + full,
				`{'id':'x'}`, strings.Replace(full, `"input"`, `input`, 1),
				strings.Replace(full, `}`, `,}`, 1), strings.TrimSuffix(full, `}`) + `,}`,
			} {
				lcRejects(t, s.action, bad)
			}
			if _, err := decodeCommand(s.action, nil); err == nil {
				t.Fatal("nil body accepted")
			}
			// Not UTF-8, and a raw control character inside a string.
			if len(s.required) > 0 {
				f := s.required[0]
				if strings.HasPrefix(f.val, `"`) {
					lcRejects(t, s.action, s.body(lcWith(s.required, f.key, "\"a\xffb\"")))
					lcRejects(t, s.action, s.body(lcWith(s.required, f.key, "\"a\nb\"")))
				}
			}
		})
	}
}

// Envelope members: required, allowed and forbidden by action.
func TestLeadContractEnvelope(t *testing.T) {
	for _, s := range lcSpecs() {
		t.Run(s.name, func(t *testing.T) {
			in := s.required
			top := s.top(in)
			obj := lcObject(in)
			lcAccepts(t, s, s.body(in), in)

			for _, v := range []string{`null`, `[]`, `"x"`, `1`, `true`, `[` + obj + `]`} {
				lcRejects(t, s.action, lcObject(lcWith(top, "input", v)))
			}
			lcRejects(t, s.action, lcObject(s.idFields()))
			lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"input", obj})))
			lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"input", `{}`})))
			lcRejects(t, s.action, lcObject(lcPlus(top, lcField{lcEscape("input"), obj})))
			lcRejects(t, s.action, lcObject(lcFirst(lcField{lcEscape("input"), obj}, top)))
			lcRejects(t, s.action, lcObject(lcRename(top, "input", "Input")))
			lcRejects(t, s.action, lcObject(lcRename(top, "input", "INPUT")))
			lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"Input", obj})))

			// id: required exactly where the action addresses a lead.
			if s.hasID {
				lcRejects(t, s.action, lcObject(lcWithout(top, "id")))
				for _, v := range []string{`null`, `1`, `true`, `[]`, `{}`, `[` + lcQ(lcLead) + `]`} {
					lcRejects(t, s.action, lcObject(lcWith(top, "id", v)))
				}
				lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"id", lcQ(lcLead)})))
				lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"id", lcQ(lcOther)})))
				lcRejects(t, s.action, lcObject(lcPlus(top, lcField{lcEscape("id"), lcQ(lcLead)})))
				lcRejects(t, s.action, lcObject(lcFirst(lcField{lcEscape("id"), lcQ(lcOther)}, top)))
				lcRejects(t, s.action, lcObject(lcRename(top, "id", "ID")))
				lcRejects(t, s.action, lcObject(lcRename(top, "id", "Id")))
				lcRejects(t, s.action, lcObject(lcPlus(lcWithout(top, "id"), lcField{"Id", lcQ(lcLead)})))
			} else {
				for _, v := range []string{lcQ(lcLead), `null`, `""`, `1`} {
					lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"id", v})))
					lcRejects(t, s.action, lcObject(lcFirst(lcField{"id", v}, top)))
				}
			}

			// No lead action addresses a child.
			for _, v := range []string{lcQ(lcOther), `null`, `""`, `1`} {
				lcRejects(t, s.action, lcObject(lcPlus(top, lcField{"childId", v})))
				lcRejects(t, s.action, lcObject(lcFirst(lcField{"childId", v}, top)))
			}

			// Input members belong inside input.
			for _, f := range s.all() {
				lcRejects(t, s.action, lcObject(lcPlus(top, f)))
				lcRejects(t, s.action, lcObject(lcPlus(s.top(lcWithout(in, f.key)), f)))
			}
			for _, k := range []string{"data", "payload", "ChildId", "childID"} {
				lcRejects(t, s.action, lcObject(lcPlus(top, lcField{k, `"x"`})))
			}
		})
	}
}

// Each input member is typed, unique (also when escaped), case sensitive and,
// when required, required.
func TestLeadContractInputMembers(t *testing.T) {
	for _, s := range lcSpecs() {
		t.Run(s.name, func(t *testing.T) {
			lcAccepts(t, s, s.body(s.required), s.required)
			lcAccepts(t, s, s.body(s.all()), s.all())
			if len(s.required) > 0 {
				lcRejects(t, s.action, s.body(nil))
			}
			for _, f := range s.all() {
				k := f.key
				in := s.required
				if !s.isRequired(k) {
					in = lcPlus(s.required, f)
				}
				t.Run(k, func(t *testing.T) {
					lcAccepts(t, s, s.body(in), in)
					if s.isRequired(k) {
						lcRejects(t, s.action, s.body(lcWithout(in, k)))
					}
					lcRejects(t, s.action, s.body(lcWith(in, k, `null`)))
					for _, w := range lcWrong(k) {
						lcRejects(t, s.action, s.body(lcWith(in, k, w)))
					}
					esc := lcEscape(k)
					for _, v := range []string{f.val, `"other"`, `null`, `true`} {
						lcRejects(t, s.action, s.body(lcPlus(in, lcField{k, v})))
						lcRejects(t, s.action, s.body(lcFirst(lcField{k, v}, in)))
						lcRejectsEscaped(t, s.action, s.body(lcPlus(in, lcField{esc, v})), esc)
						lcRejectsEscaped(t, s.action, s.body(lcFirst(lcField{esc, v}, in)), esc)
					}
					lcRejectsEscaped(t, s.action, s.body(lcPlus(lcWithout(in, k), lcField{esc, f.val}, lcField{esc, f.val})), esc)
					lcRejects(t, s.action, s.body(lcRename(in, k, lcTitle(k))))
					lcRejects(t, s.action, s.body(lcRename(in, k, strings.ToUpper(k))))
					lcRejects(t, s.action, s.body(lcRename(in, k, strings.ToLower(k)+"_")))
					lcRejects(t, s.action, s.body(lcPlus(in, lcField{lcTitle(k), f.val})))
					lcRejects(t, s.action, s.body(lcPlus(in, lcField{strings.ToUpper(k), f.val})))
					lcRejects(t, s.action, s.body(lcPlus(lcWithout(in, k), lcField{lcTitle(k), f.val})))
				})
			}
		})
	}
}

// Members of other actions, and names the caller must never control (actor,
// status, numbers, office, key, version, request ID), are errors everywhere.
func TestLeadContractForeignAndAuthorityMembers(t *testing.T) {
	for _, s := range lcSpecs() {
		t.Run(s.name, func(t *testing.T) {
			in := s.all()
			for _, k := range lcEveryKey {
				if s.has(k) {
					continue
				}
				f := lcField{k, lcForeignValue(k)}
				t.Run("foreign "+k, func(t *testing.T) {
					lcRejects(t, s.action, s.body(lcPlus(s.required, f)))
					lcRejects(t, s.action, s.body(lcPlus(in, f)))
					lcRejects(t, s.action, s.body(lcFirst(f, s.required)))
				})
			}
			for _, k := range lcInjection {
				for _, name := range []string{k, lcTitle(k), strings.ToUpper(k), lcEscape(k)} {
					for _, v := range []string{`"260001"`, `"P-260001"`, lcQ(lcOwner), `1`, `true`, `null`, `{}`, `"converted"`} {
						extra := lcField{name, v}
						lcRejects(t, s.action, s.body(lcPlus(s.required, extra)))
						lcRejects(t, s.action, s.body(lcFirst(extra, s.required)))
						lcRejects(t, s.action, s.body(lcPlus(in, extra)))
						lcRejects(t, s.action, lcObject(lcPlus(s.top(s.required), extra)))
						lcRejects(t, s.action, lcObject(lcFirst(extra, s.top(s.required))))
					}
				}
			}
		})
	}
}

// Optional members stay absent when omitted: nothing is defaulted or invented
// by the decoder, so edit's full replacement and the omitted reminder survive.
func TestLeadContractOptionalMembersAreNotInvented(t *testing.T) {
	for _, name := range []string{"lead.create", "lead.edit", "lead.followup"} {
		s := lcSpecBy(name)
		for _, f := range s.optional {
			in := lcPlus(s.required, f)
			cmd := lcAccepts(t, s, s.body(in), in)
			if cmd.Input.Proposal {
				t.Fatalf("%s %s invented proposal", name, f.key)
			}
		}
		lcAccepts(t, s, s.body(s.required), s.required)
	}
}

func TestLeadContractConvertClientChoice(t *testing.T) {
	existing := lcSpecBy("lead.convert existing client")
	fresh := lcSpecBy("lead.convert new client")
	base := []lcField{{"name", `"Lot 7 Survey"`}, {"proposal", `true`}}
	choice := []lcField{{"kind", `"person"`}, {"clientName", `"Pat Prospect"`}, {"billingAddress", `"1 Fixture Way"`}}
	client := lcField{"clientId", lcQ(lcClient)}

	lcAccepts(t, existing, existing.body(lcPlus(base, client)), lcPlus(base, client))
	lcAccepts(t, fresh, fresh.body(lcPlus(base, choice...)), lcPlus(base, choice...))

	// No client choice at all.
	lcRejects(t, existing.action, existing.body(base))
	// A partial new client: every proper subset of the three members.
	for mask := 1; mask < 7; mask++ {
		var part []lcField
		for i, f := range choice {
			if mask&(1<<i) != 0 {
				part = append(part, f)
			}
		}
		lcRejects(t, existing.action, existing.body(lcPlus(base, part...)))
		// Both choices at once, partial or complete.
		lcRejects(t, existing.action, existing.body(lcPlus(base, append([]lcField{client}, part...)...)))
	}
	lcRejects(t, existing.action, existing.body(lcPlus(base, append([]lcField{client}, choice...)...)))
	// The job name is not the client name, and neither can stand in for the other.
	lcRejects(t, existing.action, existing.body([]lcField{{"proposal", `true`}, {"clientName", `"Pat Prospect"`}, {"kind", `"person"`}, {"billingAddress", `"b"`}}))
	lcRejects(t, existing.action, existing.body([]lcField{{"proposal", `true`}, client}))
	// The explicit boolean has no default.
	lcRejects(t, existing.action, existing.body([]lcField{{"name", `"Lot 7 Survey"`}, client}))
	lcRejects(t, fresh.action, fresh.body(lcWithout(fresh.required, "proposal")))
}

// proposal is an explicit JSON boolean with no default; a duplicate is an
// error whatever the spelling or order.
func TestLeadContractProposalBoolean(t *testing.T) {
	esc := lcEscape("proposal")
	for _, s := range []lcSpec{lcSpecBy("lead.convert existing client"), lcSpecBy("lead.convert new client")} {
		base := lcWithout(s.required, "proposal")
		for _, want := range []string{`true`, `false`} {
			in := lcPlus(base, lcField{"proposal", want})
			lcAccepts(t, s, s.body(in), in)
		}
		for _, a := range []string{`true`, `false`} {
			for _, b := range []string{`true`, `false`, `null`, `"true"`} {
				lit := lcField{"proposal", a}
				lcRejects(t, s.action, s.body(lcPlus(base, lit, lit)))
				lcRejectsEscaped(t, s.action, s.body(lcPlus(base, lit, lcField{esc, b})), esc)
				lcRejectsEscaped(t, s.action, s.body(lcPlus(base, lcField{esc, b}, lit)), esc)
				lcRejectsEscaped(t, s.action, s.body(lcPlus(base, lcField{esc, a}, lcField{esc, b})), esc)
			}
		}
	}
	// No other action takes a boolean.
	for _, s := range lcSpecs() {
		if s.has("proposal") {
			continue
		}
		for _, v := range []string{`true`, `false`} {
			lcRejects(t, s.action, s.body(lcPlus(s.required, lcField{"proposal", v})))
		}
	}
}

func TestLeadContractArchiveTakesAnEmptyObject(t *testing.T) {
	s := lcSpecBy("lead.archive")
	lcAccepts(t, s, s.body(nil), nil)
	lcAccepts(t, s, `{"id":"`+lcLead+`","input":{ }}`, nil)
	lcAccepts(t, s, "{\"id\":\""+lcLead+"\",\"input\":\n{\r\n}}", nil)
	for _, in := range []string{`null`, `[]`, `{"":1}`, `{"x":1}`, `{"reason":"gone"}`, `{"archived":true}`, `{"status":"lost"}`, `{"version":1}`, `"x"`, `0`} {
		lcRejects(t, s.action, `{"id":"`+lcLead+`","input":`+in+`}`)
	}
	lcRejects(t, s.action, `{"id":"`+lcLead+`"}`)
	lcRejects(t, s.action, `{"input":{}}`)
	lcRejects(t, s.action, `{"id":"`+lcLead+`","input":{},"input":{}}`)
}

// Structurally valid values whose meaning belongs to the store decode as sent.
func TestLeadContractSemanticsBelongToTheStore(t *testing.T) {
	create := lcSpecBy("lead.create")
	for _, in := range [][]lcField{
		{{"prospectName", `""`}, {"service", `""`}},
		{{"prospectName", `"  "`}, {"service", `"not a service"`}},
		lcPlus(create.required, lcField{"priority", `"Normal"`}),
		lcPlus(create.required, lcField{"priority", `"critical"`}),
	} {
		lcAccepts(t, create, create.body(in), in)
	}
	for _, v := range []string{"", "0", "-1", "12", "12.5", "1e3", "NaN", "abc", "1,5", "1234567890123.456"} {
		in := lcPlus(create.required, lcField{"estimatedFee", lcQ(v)})
		lcAccepts(t, create, create.body(in), in)
	}
	for _, v := range []string{"", "2026-01-22", "2026-01-22T09:00:00", "2026-13-45T99:99:99Z", "later"} {
		in := lcPlus(create.required, lcField{"nextFollowupAt", lcQ(v)})
		lcAccepts(t, create, create.body(in), in)
	}
}

func TestLeadContractRepeatable(t *testing.T) {
	cases := lcValidCases()
	var wg sync.WaitGroup
	errs := make(chan string, 8*len(cases))
	reference := make([]work.Command, len(cases))
	for i, c := range cases {
		cmd, err := decodeCommand(c.s.action, []byte(c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		reference[i] = cmd
	}
	for range 8 {
		for i, c := range cases {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := decodeCommand(c.s.action, []byte(c.body))
				if err != nil || !reflect.DeepEqual(got, reference[i]) {
					errs <- fmt.Sprintf("%s: %+v, %v", c.name, got, err)
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}

	// The decoder does not retain the caller's buffer.
	s := lcSpecBy("lead.edit")
	body := s.body(s.all())
	raw := []byte(body)
	first, err := decodeCommand(s.action, raw)
	if err != nil {
		t.Fatal(err)
	}
	for i := range raw {
		raw[i] = 'x'
	}
	second, err := decodeCommand(s.action, []byte(body))
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("second decode changed: %+v vs %+v, %v", first, second, err)
	}
}
GO

expected_tests="$(grep -c '^func TestLeadContract' "$test_file")"
if ((expected_tests < 1)); then
    fail 'no lead contract tests were generated'
fi

status=0
output="$(
    GOPROXY=off GOFLAGS=-mod=readonly GOWORK=off \
        go -C "$module" test -count=1 -v ./internal/httpapi -run '^TestLeadContract' 2>&1
)" || status=$?

passed="$(grep -c '^--- PASS: TestLeadContract' <<<"$output" || true)"

if ((status != 0)); then
    printf '%s\n' "$output" >&2
    fail "lead contract tests exited with status $status"
fi

if ((passed < expected_tests)); then
    printf '%s\n' "$output" >&2
    fail "$passed top-level tests passed, expected $expected_tests"
fi

printf '%d lead contract tests passed\n' "$passed"
