-- Run as schema owner with psql -X -v runtime=... against a fresh, dedicated role.
\set ON_ERROR_STOP on
BEGIN;
GRANT USAGE ON SCHEMA public TO :"runtime";
GRANT SELECT ON employee_scope, current_employee_scope, sessions, staff, users,
    offices, memberships, role_grants, command_receipts TO :"runtime";
GRANT INSERT ON sessions, role_grants, audit_events, command_receipts TO :"runtime";
GRANT SELECT (id, office_id, occurred_at, action, outcome) ON audit_events TO :"runtime";
GRANT UPDATE (version) ON staff TO :"runtime";
GRANT UPDATE (version) ON offices TO :"runtime";
GRANT UPDATE (ended_at) ON memberships TO :"runtime";
GRANT UPDATE (last_used_at, revoked_at) ON sessions TO :"runtime";
GRANT DELETE ON role_grants, command_receipts TO :"runtime";
COMMIT;
