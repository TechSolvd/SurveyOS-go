//go:build integration && scale

package httpapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type scaleActor struct {
	subject, officeID, staffID, projectID string
	version, workedMinutes                int64
	assigned                              map[string]bool
	browser                               *runtimeBrowser
}

// The owner provisions only the disposable database. The HTTP workload and
// query plans use the same restricted role as the employee integration tests.
func scaleSeed(t *testing.T, stats *scaleStats) []scaleActor {
	t.Helper()
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	south := uuid.NewString()
	_, err := owner.Exec(t.Context(), `INSERT INTO offices(id,code,name,time_zone) VALUES($1,'S','South','UTC')`, south)
	require.NoError(t, err)
	_, err = owner.Exec(t.Context(), `INSERT INTO clients(office_id,kind,name)
		SELECT id,'organization',name || ' Synthetic Client' FROM offices`)
	require.NoError(t, err)

	actors := make([]scaleActor, 25)
	for i := range actors {
		a := &actors[i]
		a.subject = fmt.Sprintf("Synthetic crew %02d", i+1)
		a.officeID = office
		a.staffID = seed(a.subject, "employee")
		if i%2 == 1 {
			a.officeID = south
			// runtimeFixtures starts everyone in North. Move the employee's
			// only grant to South before creating any assignments or sessions.
			_, err = owner.Exec(t.Context(), `INSERT INTO memberships(office_id,staff_id) VALUES($1,$2)`, south, a.staffID)
			require.NoError(t, err)
			_, err = owner.Exec(t.Context(), `UPDATE role_grants SET office_id=$1 WHERE staff_id=$2`, south, a.staffID)
			require.NoError(t, err)
			_, err = owner.Exec(t.Context(), `DELETE FROM memberships WHERE office_id=$1 AND staff_id=$2`, office, a.staffID)
			require.NoError(t, err)
		}
		scaleJobs(t, owner, a)
	}

	_, err = owner.Exec(t.Context(), "ANALYZE")
	require.NoError(t, err)
	var offices, staff, jobs, entries int
	var version string
	err = owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM offices), (SELECT count(*) FROM staff),
		(SELECT count(*) FROM projects WHERE stage='research' AND archived_at IS NULL),
		(SELECT count(*) FROM time_entries),current_setting('server_version')`).Scan(&offices, &staff, &jobs, &entries, &version)
	require.NoError(t, err)
	require.Equal(t, []int{2, 25, 10000, 100000}, []int{offices, staff, jobs, entries})
	t.Logf("PostgreSQL %s, offices=%d employees=%d active jobs=%d time entries=%d", version, offices, staff, jobs, entries)
	scalePlans(t, pool, actors[0])
	scaleLogin(t, pool, actors, stats)
	return actors
}

func scaleJobs(t *testing.T, owner *pgxpool.Pool, a *scaleActor) {
	t.Helper()
	// Use both years for every employee, well below 9,999 allocations
	// per year. Let the normal allocation and direct-job triggers run.
	rows, err := owner.Query(t.Context(), `WITH jobs AS (
		INSERT INTO projects(office_id,client_id,job_number,name,service,site_address,created_at,stage_entered_at)
		SELECT c.office_id,c.id,allocate_job_number_at(false,issued),'Lot ' || n,'Boundary','Synthetic site',issued,issued
		FROM clients c CROSS JOIN generate_series(1,400) n
		CROSS JOIN LATERAL (SELECT CASE WHEN n<=200 THEN timestamptz '2018-06-01 UTC'
			ELSE timestamptz '2019-06-01 UTC' END AS issued) dates
		WHERE c.office_id=$1 RETURNING office_id,id,version,job_number
	), assigned AS (
		INSERT INTO project_assignments(office_id,project_id,staff_id,duty)
		SELECT office_id,id,$2,'crew' FROM jobs RETURNING project_id
	)
	SELECT j.id::text,j.version FROM jobs j JOIN assigned a ON a.project_id=j.id ORDER BY j.job_number`, a.officeID, a.staffID)
	require.NoError(t, err)
	defer rows.Close()
	a.assigned = make(map[string]bool)
	for rows.Next() {
		require.NoError(t, rows.Scan(&a.projectID, &a.version))
		a.assigned[a.projectID] = true
	}
	require.NoError(t, rows.Err())
	require.Len(t, a.assigned, 400)

	// Ten successive one-minute intervals per project, unique within
	// the employee's history and disjoint from the timed workload.
	tag, err := owner.Exec(t.Context(), `WITH slots AS (
		SELECT office_id,project_id,staff_id,timestamptz '2020-01-01 UTC' +
			row_number() OVER (ORDER BY project_id,n) * interval '1 minute' AS start_at
		FROM project_assignments CROSS JOIN generate_series(1,10) n WHERE staff_id=$1
	)
	INSERT INTO time_entries(office_id,project_id,staff_id,activity,started_at,ended_at,billable)
	SELECT office_id,project_id,staff_id,'field',start_at,start_at + interval '1 minute',true FROM slots`, a.staffID)
	require.NoError(t, err)
	a.workedMinutes = tag.RowsAffected()
	require.Equal(t, int64(4000), a.workedMinutes)
}

// Representative employee dashboard effort aggregation and time-entry
// overlap probe. Keep diagnostics outside both warmup and measurement.
func scalePlans(t *testing.T, pool *pgxpool.Pool, a scaleActor) {
	t.Helper()
	plan := func(label, query string, args ...any) {
		t.Helper()
		rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS) "+query, args...)
		require.NoError(t, err)
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)
		t.Logf("%s:\n%s", label, strings.Join(lines, "\n"))
	}
	plan("Dashboard personal effort", `SELECT e.activity,e.billable,
		sum((extract(epoch FROM (e.ended_at-e.started_at))/60)::bigint)::bigint
		FROM time_entries e JOIN projects p ON p.office_id=e.office_id AND p.id=e.project_id
		WHERE e.office_id=$1 AND p.archived_at IS NULL AND e.voided_at IS NULL AND e.staff_id=$2
		AND EXISTS(SELECT FROM project_assignments a WHERE a.office_id=e.office_id
			AND a.project_id=e.project_id AND a.staff_id=e.staff_id)
		GROUP BY e.activity,e.billable`, a.officeID, a.staffID)
	plan("Time entry overlap", `SELECT EXISTS(SELECT FROM time_entries
		WHERE staff_id=$1 AND voided_at IS NULL AND started_at<timestamptz '2024-01-01 00:01 UTC'
			AND ended_at>timestamptz '2024-01-01 00:00 UTC')`, a.staffID)
}
