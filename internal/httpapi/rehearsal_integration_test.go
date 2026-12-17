//go:build integration

package httpapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// The integration archive contains the pinned migration runner, migrations,
// operator procedures and fixtures alongside this test binary.
func exerciseDir(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	return filepath.Dir(exe)
}

func exerciseDB(t *testing.T, db string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), "host=/var/run/postgresql user=postgres sslmode=disable dbname="+db)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// Compare full rows in stable order, including links, dates, checksums,
// grant scope and immutable audit fields. Only synthetic hashes leave SQL.
type tableProof struct {
	Count  int64
	Digest string
}

func proof(t *testing.T, pool *pgxpool.Pool, tables ...string) map[string]tableProof {
	t.Helper()
	result := make(map[string]tableProof, len(tables))
	for _, table := range tables {
		var p tableProof
		err := pool.QueryRow(t.Context(), `SELECT count(*),
   encode(sha256(convert_to(COALESCE(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r))::text,'[]'),'UTF8')),'hex')
   FROM `+pgx.Identifier{table}.Sanitize()+` r`).Scan(&p.Count, &p.Digest)
		require.NoError(t, err, table)
		result[table] = p
	}
	return result
}

func disableAfterBackup(t *testing.T, db, staff, request string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "psql", "-X", "-U", "postgres", "-h", "/var/run/postgresql", "-d", db,
		"-v", "ON_ERROR_STOP=1", "-v", "operation=disable", "-v", "staff_id="+staff,
		"-v", "expected_version=1", "-v", "request_id="+request, "-f", filepath.Join(exerciseDir(t), "operator", "apply.sql"))
	require.NoError(t, cmd.Run())
}

// The synthetic operator request represents a separately retained denial
// received after the snapshot. Do not authenticate against the destination
// until the restored authorization state matches the post-cutoff source.
func recoverySubject(t *testing.T, f *vaultFixture, project string) string {
	t.Helper()
	worker := uuid.NewString()
	f.exec(`WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
 binding AS (INSERT INTO external_identities(issuer,subject,user_id) SELECT 'https://login.invalid','Recovery Employee',id FROM u),
 person AS (INSERT INTO staff(id,user_id,display_name) SELECT $1,id,'Recovery Employee' FROM u RETURNING id),
 member AS (INSERT INTO memberships(office_id,staff_id) SELECT $2,id FROM person RETURNING office_id,staff_id)
 INSERT INTO role_grants SELECT office_id,staff_id,'employee' FROM member`, worker, office)
	f.exec("INSERT INTO project_assignments VALUES($1,$2,$3,'crew')", office, project, worker)
	f.exec("INSERT INTO tasks(office_id,project_id,title,assignee_id) VALUES($1,$2,'Check site',$3)", office, project, worker)
	f.exec("INSERT INTO recent_projects(office_id,project_id,staff_id) VALUES($1,$2,$3)", office, project, worker)
	f.exec(`WITH visit AS (INSERT INTO schedule_events(project_id,title,kind,status,starts_at,ends_at,all_day)
 VALUES ($1,'Check site','field','confirmed',now(),now()+interval '1 hour',false) RETURNING id)
 INSERT INTO event_assignments SELECT id,$2 FROM visit`, project, worker)
	f.exec(`INSERT INTO time_entries(office_id,project_id,staff_id,activity,started_at,ended_at,billable)
 VALUES($1,$2,$3,'research','2020-01-02 12:00Z','2020-01-02 12:15Z',true)`, office, project, worker)
	f.exec(`WITH invoice AS (INSERT INTO invoices(office_id,project_id,invoice_number,amount,billing_recipient,status,issued_on,due_on)
 VALUES ($1,$2,'RECOVERY',500,'Fixture','sent','2020-01-01','2020-01-15') RETURNING id)
 INSERT INTO payments(invoice_id,amount,paid_on,reference,recorded_by) SELECT id,200,'2020-01-03','RECOVERY',$3 FROM invoice`, office, project, f.admin)
	f.exec(`INSERT INTO research_items(project_id,topic,status) VALUES($1,'Intake','in_progress')`, project)
	f.exec(`INSERT INTO issues(office_id,project_id,reported_by,module,kind,priority,title,description)
 VALUES($1,$2,$3,'Research','question','normal','Fixture','Sample')`, office, project, worker)
	loginRuntime(t, f.service.Pool, "Recovery Employee")
	f.check("SELECT count(*)=2 FROM sessions WHERE revoked_at IS NULL")
	return worker
}

func reconciled(t *testing.T, pool *pgxpool.Pool, worker, request string) bool {
	t.Helper()
	var good bool
	err := pool.QueryRow(t.Context(), `SELECT
    NOT EXISTS(SELECT FROM role_grants WHERE staff_id=$1)
    AND NOT EXISTS(SELECT FROM memberships WHERE staff_id=$1 AND ended_at IS NULL)
    AND NOT EXISTS(SELECT FROM employee_scope WHERE staff_id=$1)
    AND EXISTS(SELECT FROM staff s JOIN users u ON u.id=s.user_id JOIN external_identities e ON e.user_id=u.id
      WHERE s.id=$1 AND s.disabled_at IS NOT NULL AND u.disabled_at IS NOT NULL AND e.revoked_at IS NOT NULL)
    AND NOT EXISTS(SELECT FROM storage_administrators)
    AND NOT EXISTS(SELECT FROM project_assignments WHERE staff_id=$1)
    AND NOT EXISTS(SELECT FROM tasks WHERE assignee_id=$1)
    AND NOT EXISTS(SELECT FROM recent_projects WHERE staff_id=$1)
    AND NOT EXISTS(SELECT FROM event_assignments WHERE staff_id=$1)
    AND EXISTS(SELECT FROM schedule_events WHERE status='planned')
    AND EXISTS(SELECT FROM time_entries WHERE staff_id=$1 AND voided_at IS NULL)
    AND EXISTS(SELECT FROM audit_events WHERE request_id=$2 AND action='operator.disable' AND target_id=$1)
    AND EXISTS(SELECT FROM project_history h JOIN audit_events a ON h.event_id=a.id
      JOIN projects p ON p.id=h.project_id AND p.version=h.version
      WHERE a.request_id=$2 AND a.action='work.revoke' AND a.target_id=p.id AND a.target_version=p.version)`, worker, request).Scan(&good)
	require.NoError(t, err)
	return good
}

// The key is ephemeral and never part of the archive. Real recovery requires
// independent, protected key custody and a provider's immutable inventory.
func snapshotCipher(t *testing.T) cipher.AEAD {
	t.Helper()
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	aead, err := cipher.NewGCMWithRandomNonce(block)
	require.NoError(t, err)
	return aead
}

func TestEmployeeUpgradeRecovery(t *testing.T) {
	ctx := t.Context()
	admin := exerciseDB(t, "postgres")
	create := func(db, template string) {
		t.Helper()
		_, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()+" TEMPLATE "+pgx.Identifier{template}.Sanitize())
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{db}.Sanitize())
			require.NoError(t, err)
		})
	}
	const db = "e12_upgrade"
	create(db, "template0")
	base := exerciseDir(t)
	goose := func(action, version string) error {
		cmd := exec.CommandContext(ctx, filepath.Join(base, "goose"), "-dir", filepath.Join(base, "migrations"), action, version)
		cmd.Env = append(os.Environ(), "GOOSE_DRIVER=postgres", "GOOSE_DBSTRING=host=/var/run/postgresql user=postgres dbname="+db+" sslmode=disable")
		return cmd.Run()
	}
	fixture := func(target, seed string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "psql", "-X", "-U", "postgres", "-h", "/var/run/postgresql", "-d", target,
			"-v", "ON_ERROR_STOP=1", "-v", "seed="+seed, "-f", filepath.Join(base, "tests", "lead_upgrade.sql"))
		require.NoError(t, cmd.Run())
	}
	require.NoError(t, goose("up-to", "7"))
	fixture(db, "1")
	require.NoError(t, goose("up-to", "10"))
	fixture(db, "0")
	create("e12_baseline", db)
	original := exerciseDB(t, "e12_baseline")
	upgraded := exerciseDB(t, db)
	tables := []string{"projects", "project_identifiers", "job_allocations", "audit_events", "project_history", "memberships", "documents", "document_versions"}
	before := proof(t, original, tables...)
	check := func(version int) {
		t.Helper()
		var current int
		require.NoError(t, upgraded.QueryRow(ctx, "SELECT version_id FROM goose_db_version ORDER BY id DESC LIMIT 1").Scan(&current))
		require.Equal(t, version, current)
		require.Equal(t, before, proof(t, upgraded, tables...))
		fixture(db, "0")
	}
	started := time.Now()
	// Simulate an installation where the migration owner grants PUBLIC
	// access by default. Employee data must stay private across upgrades.
	_, err := upgraded.Exec(ctx, "ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO PUBLIC")
	require.NoError(t, err)
	require.NoError(t, goose("up-to", "15"))
	// Simulate a name collision late in migration 16. Earlier statements
	// from the failed migration must roll back together with the version row.
	_, err = upgraded.Exec(ctx, "CREATE TABLE issue_changes (fixture boolean)")
	require.NoError(t, err)
	require.Error(t, goose("up-to", "16"))
	check(15)
	var clean bool
	require.NoError(t, upgraded.QueryRow(ctx, "SELECT to_regclass('public.issues') IS NULL").Scan(&clean))
	require.True(t, clean)
	_, err = upgraded.Exec(ctx, "DROP TABLE issue_changes")
	require.NoError(t, err)
	require.NoError(t, goose("up-to", "16"))
	check(16)
	var exposed []string
	require.NoError(t, upgraded.QueryRow(ctx, `SELECT ARRAY(
        SELECT relname::text FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) a
        WHERE relnamespace='public'::regnamespace AND relkind IN ('r','v')
          AND a.grantee=0 ORDER BY relname)`).Scan(&exposed))
	require.Empty(t, exposed, "employee tables and views granted to PUBLIC")
	// Only this disposable copy has no new writes. Never use a destructive
	// schema downgrade as a production binary rollback procedure.
	require.NoError(t, goose("down-to", "10"))
	check(10)
	require.NoError(t, goose("up-to", "16"))
	check(16)
	t.Logf("Synthetic schema upgrade, failed migration rollback, retry and down/up round trip took %s", time.Since(started))
}
