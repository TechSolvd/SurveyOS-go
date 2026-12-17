//go:build integration && scale

package httpapi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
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
func scaleSeed(t *testing.T, stats *scaleStats, plans *scalePlans) []scaleActor {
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
	t.Logf("PostgreSQL %s", version)
	t.Logf("offices=%d employees=%d active jobs=%d time entries=%d", offices, staff, jobs, entries)
	config := pool.Config()
	config.ConnConfig.Tracer = plans
	plans.pool, err = pgxpool.NewWithConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(plans.pool.Close)
	scaleLogin(t, plans.pool, actors, stats)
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

// Keep only the four read queries of interest. Session lookups, command
// receipts, audit data and credentials never enter the diagnostic output.
type scalePlans struct {
	pool    *pgxpool.Pool
	queries sync.Map
}

func (p *scalePlans) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	var name string
	switch {
	case strings.HasPrefix(data.SQL, "WITH visible AS") && strings.Contains(data.SQL, "FROM matched v ORDER BY"):
		name = "Dashboard rows"
	case strings.HasPrefix(data.SQL, "WITH visible AS") && strings.Contains(data.SQL, "FROM matched"):
		name = "Dashboard totals"
	case strings.HasPrefix(data.SQL, "SELECT e.activity,e.billable,sum("):
		name = "Dashboard personal effort"
	case strings.HasPrefix(data.SQL, "SELECT $3::timestamptz>statement_timestamp(), EXISTS("):
		name = "Time entry overlap"
	default:
		return ctx
	}
	if _, captured := p.queries.Load(name); !captured {
		// The dashboard reuses the same map for totals, paging and recent jobs.
		data.Args = slices.Clone(data.Args)
		if len(data.Args) == 1 {
			if named, ok := data.Args[0].(pgx.NamedArgs); ok {
				data.Args[0] = maps.Clone(named)
			}
		}
		p.queries.LoadOrStore(name, data)
	}
	return ctx
}

func (*scalePlans) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Replay only reads with their original bindings after measurement. These
// are fresh plans on the populated database, not cached plans or latencies.
func (p *scalePlans) explain(t *testing.T) {
	t.Helper()
	tx, err := p.pool.BeginTx(t.Context(), pgx.TxOptions{AccessMode: pgx.ReadOnly})
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	for _, name := range []string{"Dashboard rows", "Dashboard totals", "Dashboard personal effort", "Time entry overlap"} {
		captured, ok := p.queries.Load(name)
		require.True(t, ok, "missing workload query: %s", name)
		query := captured.(pgx.TraceQueryStartData)
		rows, err := tx.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS) "+query.SQL, query.Args...)
		require.NoError(t, err)
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)
		t.Logf("%s:\n%s", name, strings.Join(lines, "\n"))
	}
}
