#!/usr/bin/env bash
# Only run inside the disposable, migrated PostgreSQL test container.
set -euo pipefail
db=operator_tests
admin=(psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -h /var/run/postgresql)
"${admin[@]}" -d postgres -c "CREATE DATABASE $db TEMPLATE surveyos"
trap '"${admin[@]}" -d postgres -c "DROP DATABASE $db"' EXIT

sql() {
    "${admin[@]}" -d "$db" "$@"
}
check() {
    if [[ "$(sql -c "SELECT $1")" != t ]]; then
        echo "Failed operator check: $1" >&2
        exit 1
    fi
}
review() {
    local script="$1"
    shift
    sql -v request_id="$(sql -c 'SELECT gen_random_uuid()')" \
        -v issuer=https://login.invalid -v display_name="O'Brien Test" \
        -v time_zone=America/New_York "$@" -v operation="$script" -f operator/apply.sql >/dev/null
}
reject() {
    if review "$@" 2>/dev/null; then
        echo "Unexpected operator success for $1" >&2
        exit 1
    fi
}

reject bootstrap -v code=N -v name=North -v subject=ada -v time_zone=Unknown/Zone
review bootstrap -v code=N -v name=North -v subject=ada
reject bootstrap -v code=N -v name=North -v subject=other
reject bootstrap -v code=S -v name=South -v subject=ada
check '(SELECT count(*) FROM offices)=1 AND (SELECT count(*) FROM users)=1'
north=$(sql -c "SELECT id FROM offices WHERE code='N'")
ada=$(sql -c "SELECT staff_id FROM employee_scope WHERE subject='ada'")
check "(SELECT count(*) FROM employee_scope WHERE staff_id='$ada' AND role_code='administrator')=1"
reject disable -v staff_id="$ada" -v expected_version=1
check "(SELECT version FROM staff WHERE id='$ada')=1"
review bootstrap -v code=S -v name=South -v subject=ari
south=$(sql -c "SELECT id FROM offices WHERE code='S'")
request=$(sql -c 'SELECT gen_random_uuid()')
review provision -v office_id="$north" -v subject=cal -v request_id="$request"
reject provision -v office_id="$north" -v subject=other -v request_id="$request"
reject provision -v office_id="$south" -v subject=cal
check "(SELECT count(*) FROM staff)=3 AND NOT EXISTS (SELECT FROM employee_scope WHERE subject='cal')"
cal=$(sql -c "SELECT s.id FROM staff s JOIN external_identities e USING(user_id) WHERE subject='cal'")
reject add-office -v office_id="$south" -v staff_id="$cal" -v expected_version=2
review add-office -v office_id="$south" -v staff_id="$cal" -v expected_version=1
reject add-office -v office_id="$south" -v staff_id="$cal" -v expected_version=2
check "(SELECT count(*) FROM memberships WHERE staff_id='$cal')=2 AND (SELECT version FROM staff WHERE id='$cal')=2"
check "NOT EXISTS (SELECT FROM role_grants WHERE staff_id='$cal')"
check "(SELECT count(*) FROM audit_events WHERE change_facts ? 'operator_role_oid')=4"
check "NOT EXISTS (SELECT FROM audit_events WHERE change_facts::text LIKE '%login.invalid%')"

# Simulate administrator grants and a fresh login in this private fixture.
sql -c "INSERT INTO role_grants VALUES ('$north','$cal','administrator'), ('$south','$cal','employee');
    INSERT INTO sessions (token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
    SELECT sha256('test'::bytea),identity_id,staff_id,staff_version,now(),now(),now()+interval '1 hour'
    FROM employee_scope WHERE staff_id='$cal' AND office_id='$north'"
sql -c "INSERT INTO clients(office_id,kind,name) VALUES ('$south','person','Client');
    INSERT INTO projects(office_id,client_id,job_number,name,service,site_address,stage,archived_at)
        SELECT office_id,id,allocate_job_number(true),'Project','Survey','Fixture','cancelled',now() FROM clients;
    INSERT INTO project_assignments SELECT office_id,id,'$cal','crew' FROM projects;
    INSERT INTO recent_projects(office_id,project_id,staff_id) SELECT office_id,id,'$cal' FROM projects;
    INSERT INTO tasks(office_id,project_id,assignee_id,title,status)
        SELECT office_id,id,'$cal',state,state FROM projects CROSS JOIN unnest(ARRAY['open','done']) t(state)"
reject disable -v staff_id="$cal" -v expected_version=1
sql -c "ALTER TABLE audit_events ADD CONSTRAINT audit_unavailable CHECK (false) NOT VALID"
reject disable -v staff_id="$cal" -v expected_version=2
check "(SELECT count(*) FROM current_employee_scope WHERE staff_id='$cal')=2"
check "(SELECT count(*) FROM project_assignments)=1 AND (SELECT count(*) FROM recent_projects)=1"
check "(SELECT count(*) FROM tasks WHERE assignee_id='$cal' AND version=1)=2"
sql -c "ALTER TABLE audit_events DROP CONSTRAINT audit_unavailable"
review disable -v staff_id="$cal" -v expected_version=2
check "NOT EXISTS (SELECT FROM project_assignments) AND NOT EXISTS (SELECT FROM recent_projects)"
check "(SELECT assignee_id IS NULL AND version=2 FROM tasks WHERE status='open')"
check "(SELECT assignee_id='$cal' AND version=1 FROM tasks WHERE status='done')"
check "(SELECT version=2 AND stage='cancelled' AND archived_at IS NOT NULL FROM projects)"
check "(SELECT h.archived AND h.version=2 AND a.action='work.revoke' AND a.actor_id IS NULL
    FROM project_history h JOIN audit_events a ON a.id=h.event_id)"
check "(SELECT version=3 AND disabled_at IS NOT NULL FROM staff WHERE id='$cal')"
check "(SELECT u.disabled_at IS NOT NULL AND e.revoked_at IS NOT NULL FROM users u JOIN external_identities e ON e.user_id=u.id WHERE e.subject='cal')"
check "NOT EXISTS (SELECT FROM sessions WHERE staff_id='$cal' AND revoked_at IS NULL)"
check "NOT EXISTS (SELECT FROM memberships WHERE staff_id='$cal' AND ended_at IS NULL)"
check "NOT EXISTS (SELECT FROM role_grants WHERE staff_id='$cal')"
check "(SELECT count(*) FROM audit_events WHERE target_id='$cal' AND action='operator.disable' AND target_version=3)=3"
reject add-office -v office_id="$north" -v staff_id="$cal" -v expected_version=3
reject disable -v staff_id="$ada" -v expected_version=1
# Racing two global disable requests may remove exactly one administrator.
review provision -v office_id="$north" -v subject=dee
dee=$(sql -c "SELECT s.id FROM staff s JOIN external_identities e USING(user_id) WHERE subject='dee'")
sql -c "INSERT INTO role_grants VALUES ('$north','$dee','administrator')"
review disable -v staff_id="$ada" -v expected_version=1 2>/dev/null &
left=$!
review disable -v staff_id="$dee" -v expected_version=1 2>/dev/null &
right=$!
successes=0
if wait "$left"; then successes=$((successes + 1)); fi
if wait "$right"; then successes=$((successes + 1)); fi
test "$successes" = 1
check "(SELECT count(*) FROM employee_scope WHERE office_id='$north' AND role_code='administrator')=1"
echo 'Operator provisioning and global disable checks passed'
