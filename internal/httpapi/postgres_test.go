//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/authtest"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/jackc/pgx/v5"
)

// Only the disposable PostgreSQL test container runs this binary. These
// fixtures never commit, and are not a production implementation of Sessions.
type syntheticSessions struct{ tx pgx.Tx }

func (s syntheticSessions) Open(ctx context.Context, id access.Identity, p access.Principal, k, _ [32]byte, _ string) error {
	tag, err := s.tx.Exec(ctx, `INSERT INTO sessions(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
 SELECT DISTINCT $1::bytea,identity_id,staff_id,staff_version,now(),now(),now()+interval '1 hour'
 FROM employee_scope WHERE issuer=$2 AND subject=$3 AND staff_id=$4::text::uuid`, k[:], id.Issuer, id.Subject, p.StaffID)
	if err == nil && tag.RowsAffected() != 1 {
		return access.ErrRejected
	}
	return err
}

func (s syntheticSessions) Revoke(ctx context.Context, k [32]byte, _ string) error {
	_, err := s.tx.Exec(ctx, "UPDATE sessions SET revoked_at=now() WHERE token_hash=$1", k[:])
	return err
}

func TestPostgresEmployee(t *testing.T) {
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, "host=/var/run/postgresql dbname=surveyos user=postgres sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(text string) {
		t.Helper()
		if _, err := tx.Exec(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users DEFAULT VALUES;
 INSERT INTO external_identities(issuer,subject,user_id) SELECT 'https://example.invalid','alice',id FROM users;
 INSERT INTO staff(user_id,display_name) SELECT id,'Alice Test' FROM users;
 INSERT INTO offices(id,code,name,time_zone) VALUES
 ('55555555-5555-4555-8555-555555555555','N','North','America/New_York'),
 ('66666666-6666-4666-8666-666666666666','S','South','America/New_York');
 INSERT INTO memberships (office_id,staff_id) SELECT o.id,s.id FROM offices o CROSS JOIN staff s;
 INSERT INTO role_grants SELECT office_id,staff_id,CASE WHEN o.code='N' THEN 'employee' ELSE 'administrator' END
 FROM memberships JOIN offices o ON o.id=office_id;`)
	provider := authtest.Provider{Code: "ok", Identity: access.Identity{Issuer: "https://example.invalid", Subject: "alice", MFA: true}}
	h, err := New(origin, provider, postgres.New(tx), syntheticSessions{tx}, postgres.New(tx), postgres.New(tx), testWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	path, browser := begin(t, h)
	c := cookie(t, request(t, h, path, browser, "", "", 303), sessionCookie)
	var me Employee
	if err := json.NewDecoder(request(t, h, "/api/v1/me", c, "", "", 200).Body).Decode(&me); err != nil || len(me.Offices) != 2 || me.DisplayName != "Alice Test" {
		t.Fatalf("bad employee projection: %v %v", me, err)
	}
	request(t, h, "/api/v1/dashboard?officeId="+office, c, "", "", 200)
	request(t, h, "/api/v1/dashboard?officeId=66666666-6666-4666-8666-666666666666", c, "", "", 403)
	exec("DELETE FROM role_grants WHERE role_code='employee'")
	request(t, h, "/api/v1/dashboard?officeId="+office, c, "", "", 403)
	request(t, h, "/api/v1/logout", c, origin, me.CsrfToken, 204)
	request(t, h, "/api/v1/me", c, "", "", 401)
	exec("UPDATE users SET disabled_at=now()")
	path, browser = begin(t, h)
	request(t, h, path, browser, "", "", 401)
}
