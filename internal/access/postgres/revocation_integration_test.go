//go:build integration

package postgres

import (
	"crypto/sha256"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

func TestPostgresWorkRevocation(t *testing.T) {
	pool := adminDatabase(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	north, south := uuid.NewString(), uuid.NewString()
	manager, worker := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO offices(id,code,name,time_zone)
          VALUES ($1,'N','North','UTC'),($2,'S','South','UTC')`, north, south)
	for _, id := range []string{manager, worker} {
		exec("INSERT INTO users(id) VALUES ($1)", id)
		exec("INSERT INTO staff(id,user_id,display_name) VALUES ($1,$1,'Synthetic')", id)
		exec("INSERT INTO external_identities(id,issuer,subject,user_id) VALUES ($1,'https://e2.invalid',$2,$1)", id, id)
	}
	exec("INSERT INTO memberships(office_id,staff_id) VALUES ($1,$2),($1,$3),($4,$3)", north, manager, worker, south)
	exec("INSERT INTO role_grants VALUES ($1,$2,'administrator'),($1,$3,'employee'),($4,$3,'employee')", north, manager, worker, south)
	token := sha256.Sum256([]byte(manager))
	exec(`INSERT INTO sessions(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
          VALUES ($1,$2,$2,1,now(),now(),now()+interval '1 hour')`, token[:], manager)
	for _, office := range []string{north, south} {
		exec("INSERT INTO clients(id,office_id,kind,name) VALUES ($1,$1,'person','Fixture')", office)
		exec(`INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
            VALUES ($1,$1,$1,allocate_job_number(true),'Fixture','Survey','Example')`, office)
		exec("INSERT INTO project_assignments VALUES ($1,$1,$2,'manager'),($1,$1,$2,'crew')", office, worker)
		exec(`INSERT INTO tasks(office_id,project_id,title,assignee_id,status)
            SELECT $1,$1,'Fixture',$2,unnest(ARRAY['open','in_progress','done','cancelled'])`, office, worker)
		exec("INSERT INTO recent_projects(office_id,staff_id,project_id) VALUES ($1,$2,$1)", office, worker)
	}
	check := func(office string, revoked bool) {
		t.Helper()
		var valid bool
		err := pool.QueryRow(ctx, `SELECT
            (SELECT count(*) FROM project_assignments WHERE office_id=$1) = CASE WHEN $2 THEN 0 ELSE 2 END
            AND (SELECT count(*) FROM recent_projects WHERE office_id=$1) = CASE WHEN $2 THEN 0 ELSE 1 END
            AND (SELECT count(*) FROM tasks WHERE office_id=$1 AND status IN ('open','in_progress')
                AND (assignee_id IS NULL)=$2 AND version=CASE WHEN $2 THEN 2 ELSE 1 END)=2
            AND (SELECT count(*) FROM tasks WHERE office_id=$1 AND status IN ('done','cancelled')
                AND assignee_id IS NOT NULL AND version=1)=2
            AND (SELECT version FROM projects WHERE id=$1)=CASE WHEN $2 THEN 2 ELSE 1 END
            AND (SELECT count(*) FROM project_history h JOIN audit_events a ON h.event_id=a.id
                WHERE h.project_id=$1 AND a.action='work.revoke' AND a.actor_id=$3 AND a.target_version=2
                  AND jsonb_array_length(a.change_facts->'duties')=2 AND jsonb_array_length(a.change_facts->'tasks')=2)
                =CASE WHEN $2 THEN 1 ELSE 0 END`, office, revoked, manager).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("wrong state for office %s after revocation=%v: %v", office, revoked, err)
		}
	}
	replace := func(version int64, roles ...string) error {
		_, err := New(pool).ChangeRoles(ctx, token, access.ChangeRoles{OfficeID: north, StaffID: worker, RequestID: uuid.NewString(), Key: uuid.NewString(), Version: version, Roles: roles})
		return err
	}
	if err := replace(1, "employee", "billing"); err != nil {
		t.Fatal(err)
	}
	check(north, false)
	exec("ALTER TABLE audit_events ADD CONSTRAINT fail_grant_audit CHECK(action<>'grants.replace') NOT VALID")
	if err := replace(2, "billing"); err == nil {
		t.Fatal("missing audit accepted")
	}
	check(north, false)
	exec("ALTER TABLE audit_events DROP CONSTRAINT fail_grant_audit")
	if err := replace(2, "billing"); err != nil {
		t.Fatal(err)
	}
	check(north, true)
	check(south, false)
	if err := replace(3, "employee", "billing"); err != nil {
		t.Fatal(err)
	}
	check(north, true)
}
