#!/usr/bin/env bash
# Only run in the disposable PostgreSQL test container.
set -euo pipefail
admin=(psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -h /var/run/postgresql)
"${admin[@]}" -d postgres -c 'CREATE DATABASE numbering_tests TEMPLATE surveyos'
trap '"${admin[@]}" -d postgres -c "DROP DATABASE numbering_tests" -c "DROP ROLE IF EXISTS numbering_runtime"' EXIT
sql() {
    "${admin[@]}" -d numbering_tests "$@"
}
sql -c 'CREATE ROLE numbering_runtime NOLOGIN' -v runtime=numbering_runtime -f runtime.sql
sql -c "INSERT INTO offices(code,name,time_zone) VALUES ('N','North','Asia/Tokyo'),('S','South','Pacific/Honolulu');
    INSERT INTO clients(office_id,kind,name) SELECT id,'person',name FROM offices"
create_project() {
    sql -c "BEGIN;
        SET LOCAL ROLE numbering_runtime;
        INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
            SELECT office_id,id,allocate_job_number($1),name,'Survey','Fixture' FROM clients WHERE name='$2';
        SELECT pg_sleep(0.05);
        $3" >/dev/null
}
create_project true North ROLLBACK
create_project false South COMMIT &
left=$!
create_project true North COMMIT &
right=$!
wait "$left"
wait "$right"
sql <<'SQL'
DO $$
BEGIN
    IF (SELECT array_agg(right(job_number,4) ORDER BY right(job_number,4)) FROM projects)
        IS DISTINCT FROM ARRAY['0001','0002']
       OR (SELECT count(DISTINCT office_id) FROM projects) <> 2
       OR (SELECT count(*) FROM projects WHERE job_number LIKE 'P-%') <> 1
       OR (SELECT count(*) FROM job_allocations) <> 2
       OR (SELECT count(*) FROM project_identifiers) <> 2 THEN
        RAISE EXCEPTION 'Shared allocation failed across offices';
    END IF;
END $$;
SET ROLE numbering_runtime;
DO $$
BEGIN
    BEGIN
        PERFORM allocate_job_number_at(true,now());
        RAISE EXCEPTION 'Runtime controlled clock';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM convert_proposal_number(id,version) FROM projects WHERE job_number LIKE 'P-%';
        RAISE EXCEPTION 'Runtime converted proposal';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
SQL
"${admin[@]}" -d postgres -c "DROP DATABASE numbering_tests" -c "CREATE DATABASE numbering_tests TEMPLATE surveyos"
# Exercise the first-insert race repeatedly with fresh, distinct year keys.
for year in {2040..2051}; do
    sql -c "SELECT allocate_job_number_at(true, '$year-06-01T00:00:00Z')" >/dev/null &
    left=$!
    sql -c "SELECT allocate_job_number_at(false, '$year-06-01T00:00:00Z')" >/dev/null &
    right=$!
    wait "$left"
    wait "$right"
done
[[ $(sql -c 'SELECT count(*) FROM annual_job_counters WHERE year BETWEEN 2040 AND 2051 AND last_value=2') == 12 ]]
echo 'Shared annual numbering checks passed'
