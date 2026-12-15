-- name: Members :many
SELECT s.id::text AS staff_id, s.display_name, s.version,
       ARRAY(SELECT g.role_code FROM role_grants g
             WHERE g.office_id = m.office_id AND g.staff_id = m.staff_id
               AND m.ended_at IS NULL ORDER BY g.role_code)::text[] AS roles,
       (m.ended_at IS NOT NULL)::boolean AS ended
FROM memberships m
JOIN staff s ON s.id = m.staff_id
JOIN users u ON u.id = s.user_id
WHERE m.office_id = sqlc.arg(office_id)::text::uuid
  AND s.disabled_at IS NULL AND u.disabled_at IS NULL
  AND EXISTS (SELECT FROM current_employee_scope c
              WHERE c.token_hash = sqlc.arg(token_hash) AND c.office_id = m.office_id
                AND c.role_code = 'administrator' AND c.permission_code = 'grants.manage')
ORDER BY s.display_name, s.id;

-- name: Events :many
SELECT e.id::text AS id, e.action, e.outcome, e.occurred_at
FROM audit_events e
WHERE e.office_id = sqlc.arg(office_id)::text::uuid
  AND EXISTS (SELECT FROM current_employee_scope c
              WHERE c.token_hash = sqlc.arg(token_hash) AND c.office_id = e.office_id
                AND c.role_code = 'auditor' AND c.permission_code = 'audit.read')
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT 25;

-- name: LockRoleCommand :exec
SELECT pg_advisory_xact_lock(sqlc.arg(lock_id)::bigint);

-- name: LockOffice :one
SELECT id::text FROM offices WHERE id = sqlc.arg(office_id)::text::uuid FOR UPDATE;

-- name: LockStaff :many
SELECT s.id::text FROM staff s
JOIN memberships m ON m.staff_id = s.id
WHERE m.office_id = sqlc.arg(office_id)::text::uuid
  AND s.id IN (sqlc.arg(actor_id)::text::uuid, sqlc.arg(target_id)::text::uuid)
ORDER BY s.id
FOR UPDATE OF s;

-- name: LockActorSession :one
SELECT staff_id::text FROM sessions WHERE token_hash = $1 FOR SHARE;

-- name: RoleTarget :one
SELECT s.version, (m.ended_at IS NOT NULL)::boolean AS ended,
       ARRAY(SELECT g.role_code FROM role_grants g
             WHERE g.office_id = m.office_id AND g.staff_id = m.staff_id
               AND m.ended_at IS NULL ORDER BY g.role_code)::text[] AS roles
FROM memberships m
JOIN staff s ON s.id = m.staff_id
JOIN users u ON u.id = s.user_id
WHERE m.office_id = sqlc.arg(office_id)::text::uuid AND m.staff_id = sqlc.arg(staff_id)::text::uuid
  AND s.disabled_at IS NULL AND u.disabled_at IS NULL;

-- name: HasOtherAdministrator :one
SELECT EXISTS (SELECT FROM employee_scope
               WHERE office_id = sqlc.arg(office_id)::text::uuid AND staff_id <> sqlc.arg(staff_id)::text::uuid
                 AND role_code = 'administrator' AND permission_code = 'grants.manage');

-- name: DeleteExpiredRoleReceipt :exec
DELETE FROM command_receipts
WHERE staff_id = sqlc.arg(actor_id)::text::uuid AND operation = 'grants.replace' AND request_key = sqlc.arg(request_key)
  AND expires_at <= statement_timestamp();

-- name: RoleReceipt :one
SELECT request_hash, result_version FROM command_receipts
WHERE staff_id = sqlc.arg(actor_id)::text::uuid AND operation = 'grants.replace' AND request_key = sqlc.arg(request_key);

-- name: BumpStaff :one
UPDATE staff SET version = version + 1
WHERE id = sqlc.arg(staff_id)::text::uuid AND version = sqlc.arg(expected_version)
RETURNING version;

-- name: SetMembership :execrows
UPDATE memberships SET ended_at = CASE WHEN sqlc.arg(ended)::boolean THEN statement_timestamp() ELSE NULL END
WHERE office_id = sqlc.arg(office_id)::text::uuid AND staff_id = sqlc.arg(staff_id)::text::uuid;

-- name: RemoveGrants :exec
DELETE FROM role_grants WHERE office_id = sqlc.arg(office_id)::text::uuid AND staff_id = sqlc.arg(staff_id)::text::uuid;

-- name: AddGrants :exec
INSERT INTO role_grants (office_id, staff_id, role_code)
SELECT sqlc.arg(office_id)::text::uuid, sqlc.arg(staff_id)::text::uuid, unnest(sqlc.arg(roles)::text[]);

-- name: RevokeStaffSessions :exec
UPDATE sessions SET revoked_at = statement_timestamp()
WHERE staff_id = sqlc.arg(staff_id)::text::uuid AND revoked_at IS NULL;

-- name: AppendRoleEvent :exec
INSERT INTO audit_events (request_id, actor_id, office_id, action, target_kind, target_id, target_version, outcome, change_facts)
VALUES (sqlc.arg(request_id)::text::uuid, sqlc.arg(actor_id)::text::uuid, sqlc.arg(office_id)::text::uuid,
        'grants.replace', 'staff', sqlc.arg(target_id)::text::uuid, sqlc.arg(version)::bigint, 'success', sqlc.arg(facts)::jsonb);

-- name: SaveRoleReceipt :exec
INSERT INTO command_receipts (staff_id, operation, request_key, request_hash, resource_id, result_version, status_code)
VALUES (sqlc.arg(actor_id)::text::uuid, 'grants.replace', sqlc.arg(request_key), sqlc.arg(request_hash),
        sqlc.arg(target_id)::text::uuid, sqlc.arg(version)::bigint, 200);
