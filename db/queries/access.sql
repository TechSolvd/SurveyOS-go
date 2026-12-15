-- name: Lookup :many
SELECT user_id::text AS user_id, staff_id::text AS staff_id,
       display_name, office_id::text AS office_id, office_name, role_code, permission_code, o.time_zone
FROM employee_scope JOIN offices o ON o.id = office_id
WHERE issuer = $1 AND subject = $2
ORDER BY office_name, office_id, role_code, permission_code;

-- name: Current :many
SELECT user_id::text AS user_id, staff_id::text AS staff_id, display_name,
       office_id::text AS office_id, office_name, role_code, permission_code, o.time_zone
FROM current_employee_scope JOIN offices o ON o.id = office_id
WHERE token_hash = $1
ORDER BY office_name, office_id, role_code, permission_code;
