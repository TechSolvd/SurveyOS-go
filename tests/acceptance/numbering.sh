#!/usr/bin/env bash

# Acceptance tests for E2 job numbering (decision B1): one shared company
# sequence for proposals and direct jobs, numbered by the America/New_York year.
#
#   allocate_job_number_at(is_proposal boolean, instant timestamptz) RETURNS text
#
# Format: direct "YYNNNN", proposal "P-YYNNNN". The counter starts at 0001 in
# each New York calendar year (assumption, see the completion report).
#
# Two modes:
#   numbering.sh --emit-sql   Print the transactional SQL, and nothing else, to
#                             stdout. The disposable PostgreSQL 19 integration
#                             gate runs it as postgres with
#                             psql -X -v ON_ERROR_STOP=1 on an empty, migrated
#                             database before the other database tests.
#   numbering.sh              Offline sanity check of the generated SQL. It
#                             needs no database and no network.
#
# Sequences are not transactional, so ROLLBACK removes the rows but may leave
# gaps. The approved model allows gaps and the SQL never depends on their
# absence after the numbered assertions.
#
# Before the implementation exists the emitted SQL fails with an undefined
# function; the sanity mode passes.

set -euo pipefail

emit_sql() {
    cat <<'SQL'
-- E2 job numbering acceptance. Run as postgres on an empty migrated database.
BEGIN;

-- The session zone must not influence numbering. Asia/Tokyo is already in the
-- next calendar year at 2026-12-31 15:00 UTC, long before New York.
SET LOCAL TimeZone = 'Asia/Tokyo';

-- Contract: signature, result type and owner-only execution.
DO $$
DECLARE
    acl aclitem[];
    owner_oid oid;
    result_oid oid;
    grantees integer;
BEGIN
    SELECT p.proacl, p.proowner, p.prorettype
      INTO acl, owner_oid, result_oid
      FROM pg_proc AS p
     WHERE p.oid = to_regprocedure('allocate_job_number_at(boolean,timestamptz)');
    IF NOT FOUND THEN
        RAISE EXCEPTION 'allocate_job_number_at(boolean, timestamptz) does not exist';
    END IF;
    IF result_oid <> 'text'::regtype THEN
        RAISE EXCEPTION 'allocate_job_number_at must return text, not %', result_oid::regtype;
    END IF;
    IF acl IS NULL THEN
        RAISE EXCEPTION 'allocate_job_number_at keeps the default PUBLIC execute privilege';
    END IF;
    SELECT count(*) INTO grantees FROM aclexplode(acl) AS a WHERE a.grantee <> owner_oid;
    IF grantees <> 0 THEN
        RAISE EXCEPTION 'allocate_job_number_at grants execute to % role(s) besides its owner', grantees;
    END IF;
END
$$;

-- Behavior: sequential allocation in one transaction on an empty database.
DO $$
DECLARE
    r record;
    got text;
BEGIN
    FOR r IN
        SELECT *
          FROM (VALUES
            -- B1 examples: two proposals, a direct job, the next proposal.
            (1,  true,  timestamptz '2026-01-15 15:00:00+00',           'P-260001'),
            (2,  true,  timestamptz '2026-01-15 15:00:00+00',           'P-260002'),
            (3,  false, timestamptz '2026-06-01 12:00:00+00',           '260003'),
            (4,  true,  timestamptz '2026-06-01 12:00:00+00',           'P-260004'),
            -- Still 2026 in New York although 2027 in Tokyo.
            (5,  false, timestamptz '2026-12-31 20:00:00+00',           '260005'),
            -- UTC midnight is 19:00 on 31 December in New York.
            (6,  true,  timestamptz '2027-01-01 00:00:00+00',           'P-260006'),
            -- The last microsecond of 2026 in New York.
            (7,  false, timestamptz '2026-12-31 23:59:59.999999-05',    '260007'),
            -- First instant of 2027 in New York. Direct and proposal share it.
            (8,  false, timestamptz '2027-01-01 00:00:00-05',           '270001'),
            (9,  true,  timestamptz '2027-01-01 00:00:00-05',           'P-270002'),
            (10, false, timestamptz '2027-07-04 12:00:00-04',           '270003'),
            -- The next boundary, one microsecond apart.
            (11, true,  timestamptz '2027-12-31 23:59:59.999999-05',    'P-270004'),
            (12, false, timestamptz '2028-01-01 00:00:00-05',           '280001')
          ) AS v(step, is_proposal, instant, expected)
         ORDER BY step
    LOOP
        got := allocate_job_number_at(r.is_proposal, r.instant);
        IF got IS DISTINCT FROM r.expected THEN
            RAISE EXCEPTION 'step %: allocate_job_number_at(%, %) returned %, expected %',
                r.step, r.is_proposal, r.instant, got, r.expected;
        END IF;
    END LOOP;
END
$$;

-- Failure paths. Each invalid call must raise or return NULL, never a number.
-- Gaps are allowed, so these run after the exact assertions above.
DO $$
DECLARE
    got text;
    label text;
BEGIN
    FOREACH label IN ARRAY ARRAY['null flag', 'null instant', 'infinity', '-infinity']
    LOOP
        got := NULL;
        BEGIN
            got := CASE label
                WHEN 'null flag'    THEN allocate_job_number_at(NULL, timestamptz '2028-02-01 12:00:00+00')
                WHEN 'null instant' THEN allocate_job_number_at(true, NULL)
                WHEN 'infinity'     THEN allocate_job_number_at(true, 'infinity'::timestamptz)
                ELSE                     allocate_job_number_at(false, '-infinity'::timestamptz)
            END;
        EXCEPTION WHEN OTHERS THEN
            got := NULL;
        END;
        IF got IS NOT NULL THEN
            RAISE EXCEPTION 'invalid input (%) was numbered as %', label, got;
        END IF;
    END LOOP;
END
$$;

-- A rejected call must not poison later allocation: the counter continues in
-- the shared 2028 sequence and never reuses the earlier number 280001.
DO $$
DECLARE
    got text;
BEGIN
    got := allocate_job_number_at(true, timestamptz '2028-02-01 12:00:00+00');
    IF got IS NULL OR got !~ '^P-28[0-9]{4,}$' OR substr(got, 3) = '280001' THEN
        RAISE EXCEPTION 'allocation after rejected calls returned %', got;
    END IF;
END
$$;

-- A role that is not the owner cannot allocate numbers.
DO $$
DECLARE
    denied boolean := false;
    got text;
BEGIN
    CREATE ROLE numbering_acceptance_probe NOLOGIN;
    SET LOCAL ROLE numbering_acceptance_probe;
    BEGIN
        got := allocate_job_number_at(false, timestamptz '2028-02-01 12:00:00+00');
    EXCEPTION WHEN insufficient_privilege THEN
        denied := true;
    END;
    RESET ROLE;
    IF NOT denied THEN
        RAISE EXCEPTION 'a non-owner role allocated job number %', got;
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

# Sanity mode: inspect the generated SQL without a database or network.
fail() {
    printf 'FAIL: %s\n' "$1" >&2
    exit 1
}

self="${BASH_SOURCE[0]}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

bash "$self" --emit-sql >"$work/first.sql" 2>"$work/first.err" || fail '--emit-sql exited with an error'
[[ ! -s "$work/first.err" ]] || fail '--emit-sql wrote to stderr'
[[ -s "$work/first.sql" ]] || fail '--emit-sql produced no SQL'
bash "$self" --emit-sql >"$work/second.sql"
cmp -s "$work/first.sql" "$work/second.sql" || fail '--emit-sql is not deterministic'

# Statements only: drop comment and blank lines.
grep -Ev '^[[:space:]]*(--.*)?$' "$work/first.sql" >"$work/code.sql" || true

[[ "$(head -n 1 "$work/code.sql")" == 'BEGIN;' ]] || fail 'SQL must start with BEGIN;'
[[ "$(tail -n 1 "$work/code.sql")" == 'ROLLBACK;' ]] || fail 'SQL must end with ROLLBACK;'

count() { grep -E -c "$@" "$work/code.sql" || true; }

[[ "$(count '^BEGIN;$')" == 1 ]] || fail 'expected exactly one BEGIN;'
[[ "$(count '^ROLLBACK;$')" == 1 ]] || fail 'expected exactly one ROLLBACK;'
[[ "$(count -i -e '(^|[^A-Za-z_])(COMMIT|SAVEPOINT|PREPARE TRANSACTION)')" == 0 ]] || fail 'SQL must not commit or end the transaction early'
[[ "$(count '^[[:space:]]*[\]')" == 0 ]] || fail 'SQL must not contain psql meta-commands'
[[ "$(count '^DO \$\$$')" -ge 2 ]] || fail 'expected DO blocks'
dollars="$(grep -o '\$\$' "$work/code.sql" | wc -l)"
((dollars % 2 == 0)) || fail 'unbalanced dollar quotes'

for literal in \
    allocate_job_number_at \
    "'P-260001'" "'P-260002'" "'260003'" "'P-260004'" \
    "'260007'" "'270001'" "'P-270002'" "'P-270004'" "'280001'" \
    '2026-12-31 23:59:59.999999-05' '2027-01-01 00:00:00-05' \
    'RAISE EXCEPTION'; do
    grep -qF -- "$literal" "$work/code.sql" || fail "SQL lacks expected content: $literal"
done

if grep -Eiq 'https?://|\b(dblink|COPY|pg_read_file|lo_import)\b' "$work/code.sql"; then
    fail 'SQL must not reach outside the database'
fi

if bash "$self" --bogus >/dev/null 2>&1; then
    fail 'an unknown option must be rejected'
fi

printf 'numbering SQL sanity checks passed\n'
