-- Reviewed E1 operations only. Run as a named operator via psql -X -f.
-- Every \gset query must return exactly one row or ON_ERROR_STOP aborts.
\set ON_ERROR_STOP on
\set VERBOSITY terse
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL search_path = pg_catalog, public, pg_temp;

SELECT :'request_id'::uuid AS request_id,
       :'operation' = 'bootstrap' AS bootstrap,
       :'operation' = 'disable' AS disabling,
       :'operation' IN ('bootstrap', 'provision') AS creating,
       jsonb_build_object('operator_role_oid', oid::bigint) AS facts
FROM pg_roles
WHERE rolname = session_user AND :'operation' IN ('bootstrap', 'provision', 'add-office', 'disable')
\gset

-- A repeated review ID must be reconciled against the committed evidence.
SELECT pg_advisory_xact_lock(hashtextextended(:'request_id', 0));
SELECT 1 AS unused_review WHERE NOT EXISTS (
    SELECT FROM audit_events WHERE request_id = :'request_id'
) AND :'request_id'::uuid <> '00000000-0000-0000-0000-000000000000'
\gset

\if :bootstrap
    INSERT INTO offices (code, name, time_zone)
    SELECT :'code', :'name', name FROM pg_timezone_names WHERE name = :'time_zone'
    RETURNING id AS office_id
    \gset
\elif :disabling
    -- Establish the reviewed version before discovering offices. Any concurrent
    -- membership change must bump it and will fail the staff recheck below.
    SELECT version AS expected_version FROM staff
    WHERE id = :'staff_id' AND version = :'expected_version'::bigint
    \gset
    SELECT o.id FROM offices o JOIN memberships m ON m.office_id = o.id
    WHERE m.staff_id = :'staff_id' ORDER BY o.id FOR UPDATE OF o;
    \set office_id ''
\else
    SELECT id AS office_id FROM offices WHERE id = :'office_id' FOR UPDATE
    \gset
\endif

\if :creating
    INSERT INTO users DEFAULT VALUES RETURNING id AS user_id
    \gset
    INSERT INTO external_identities (issuer, subject, user_id)
    SELECT :'issuer', :'subject', :'user_id'
    WHERE :'issuer' ~ '^https://[^@/?#[:space:]]+(/[^?#[:space:]]*)?$'
    RETURNING id AS identity_id
    \gset
    INSERT INTO staff (user_id, display_name) VALUES (:'user_id', :'display_name')
    RETURNING id AS staff_id, version AS new_version
    \gset
\else
    SELECT user_id FROM staff
    WHERE id = :'staff_id' AND version = :'expected_version'::bigint AND disabled_at IS NULL
    FOR UPDATE
    \gset

    \if :disabling
        -- Recheck after all office locks. A disabled or unbound administrator
        -- cannot serve as the remaining operator for an office.
        SELECT EXISTS (
            SELECT FROM role_grants g
            WHERE g.staff_id = :'staff_id' AND g.role_code = 'administrator'
              AND NOT EXISTS (
                  SELECT FROM employee_scope e
                  WHERE e.office_id = g.office_id AND e.staff_id <> g.staff_id
                    AND e.role_code = 'administrator' AND e.permission_code = 'grants.manage'
              )
        ) AS last_admin
        \gset
        \if :last_admin
            DO $$ BEGIN RAISE EXCEPTION 'Cannot disable the last active office administrator'; END $$;
        \endif
    \else
        SELECT 1 AS eligible FROM users u WHERE u.id = :'user_id' AND u.disabled_at IS NULL
        AND EXISTS (SELECT FROM external_identities WHERE user_id = u.id AND revoked_at IS NULL)
        \gset
    \endif

    UPDATE staff SET version = version + 1,
        disabled_at = CASE WHEN :'disabling'::boolean THEN statement_timestamp() ELSE disabled_at END
    WHERE id = :'staff_id' AND version = :'expected_version'::bigint
    RETURNING version AS new_version
    \gset
    UPDATE sessions SET revoked_at = statement_timestamp()
    WHERE staff_id = :'staff_id' AND revoked_at IS NULL;
\endif

\if :disabling
    UPDATE users SET disabled_at = COALESCE(disabled_at, statement_timestamp()) WHERE id = :'user_id';
    UPDATE external_identities SET revoked_at = statement_timestamp()
    WHERE user_id = :'user_id' AND revoked_at IS NULL;
    SELECT revoke_work_access(:'staff_id', NULL, NULL, :'request_id', true);
    DELETE FROM role_grants WHERE staff_id = :'staff_id';
    WITH ended AS (
        UPDATE memberships SET ended_at = statement_timestamp()
        WHERE staff_id = :'staff_id' AND ended_at IS NULL RETURNING office_id
    )
    INSERT INTO audit_events (request_id, office_id, action, target_kind, target_id, target_version, outcome, change_facts)
    SELECT :'request_id', office_id, 'operator.disable', 'staff', :'staff_id', :'new_version', 'success', :'facts'
    FROM ended;
\else
    INSERT INTO memberships (office_id, staff_id) VALUES (:'office_id', :'staff_id');
    \if :bootstrap
        INSERT INTO role_grants (office_id, staff_id, role_code)
        VALUES (:'office_id', :'staff_id', 'administrator');
    \endif
\endif

INSERT INTO audit_events (request_id, office_id, action, target_kind, target_id, target_version, outcome, change_facts)
VALUES (:'request_id', NULLIF(:'office_id', '')::uuid, 'operator.' || :'operation',
        'staff', :'staff_id', :'new_version', 'success', :'facts');
COMMIT;
SELECT :'request_id' AS request_id, NULLIF(:'office_id', '') AS office_id,
       :'staff_id' AS staff_id, :'new_version' AS staff_version;
