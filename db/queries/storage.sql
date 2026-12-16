-- name: StorageAdministrator :one
SELECT a.staff_id::text FROM storage_administrators a
JOIN current_employee_scope c ON a.staff_id=c.staff_id
WHERE c.token_hash=$1 AND c.role_code='administrator' AND c.permission_code='grants.manage'
LIMIT 1;
