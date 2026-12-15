-- name: Lookup :many
SELECT user_id::text AS user_id, staff_id::text AS staff_id,
       display_name, office_id::text AS office_id, office_name, role_code, permission_code
FROM employee_scope
WHERE issuer = $1 AND subject = $2
ORDER BY office_name, office_id, role_code, permission_code;

-- name: Current :many
SELECT user_id::text AS user_id, staff_id::text AS staff_id, display_name,
       office_id::text AS office_id, office_name, role_code, permission_code
FROM current_employee_scope
WHERE token_hash = $1
ORDER BY office_name, office_id, role_code, permission_code;
