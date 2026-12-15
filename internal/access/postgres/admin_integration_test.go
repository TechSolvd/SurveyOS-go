//go:build integration

package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Clone the disposable, migrated database so race tests can commit transactions
// on independent connections without leaving persistent fixtures or audit rows.
func adminDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	const socket = "host=/var/run/postgresql user=postgres sslmode=disable"
	c, err := pgx.Connect(t.Context(), socket+" dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	name := "admin_" + uuid.New().String()[:8]
	if _, err := c.Exec(t.Context(), "CREATE DATABASE "+name+" TEMPLATE surveyos"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := c.Exec(context.Background(), "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	})
	pool, err := pgxpool.New(t.Context(), socket+" dbname="+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestPostgresAdmin(t *testing.T) {
	db := adminDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	north, south := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO offices(id,code,name,time_zone) VALUES ($1,'N','North','UTC'), ($2,'S','South','UTC')`, north, south)
	seed := func(office, name, role string) (string, [32]byte) {
		t.Helper()
		id, user, binding := uuid.NewString(), uuid.NewString(), uuid.NewString()
		token := sha256.Sum256([]byte(id))
		exec(`INSERT INTO users(id) VALUES ($1)`, user)
		exec(`INSERT INTO staff(id,user_id,display_name) VALUES ($1,$2,$3)`, id, user, name)
		exec(`INSERT INTO external_identities(id,user_id,issuer,subject) VALUES ($1,$2,'https://example.invalid',$3)`, binding, user, id)
		exec(`INSERT INTO memberships(office_id,staff_id) VALUES ($1,$2)`, office, id)
		exec(`INSERT INTO role_grants VALUES ($1,$2,$3)`, office, id, role)
		exec(`INSERT INTO sessions(token_hash,identity_id,staff_id,staff_version,created_at,last_used_at,expires_at)
          VALUES ($1,$2,$3,1,now(),now(),now()+interval '1 hour')`, token[:], binding, id)
		return id, token
	}
	admin, manager := seed(north, "Dee", "administrator")
	employee, reader := seed(north, "Ada", "employee")
	_, auditor := seed(north, "Auditor", "auditor")
	foreign, _ := seed(south, "Ari", "employee")
	store := New(db)
	command := func(target string, version int64, roles ...string) access.ChangeRoles {
		return access.ChangeRoles{OfficeID: north, StaffID: target, Version: version, RequestID: uuid.NewString(), Key: uuid.NewString(), Roles: append([]string{}, roles...)}
	}
	denied := func(token [32]byte, c access.ChangeRoles, want error) {
		t.Helper()
		if _, err := store.ChangeRoles(ctx, token, c); !errors.Is(err, want) {
			t.Fatalf("want %v, got %v", want, err)
		}
	}
	members := func() []access.Member {
		t.Helper()
		rows, err := store.Members(ctx, manager, north)
		if err != nil || len(rows) != 3 || rows[0].StaffID != employee {
			t.Fatalf("members: %+v %v", rows, err)
		}
		return rows
	}
	events := func() []access.Event {
		t.Helper()
		rows, err := store.Events(ctx, auditor, north)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	check := func(v int64, roles ...string) {
		t.Helper()
		m := members()[0]
		if m.Version != v || !slices.Equal(roles, m.Roles) {
			t.Fatalf("unexpected scope: %+v", m)
		}
	}
	check(1, "employee")
	if _, err := store.Members(ctx, reader, north); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("employee read grants: %v", err)
	}
	if _, err := store.Members(ctx, manager, south); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("foreign office: %v", err)
	}
	if _, err := store.Events(ctx, manager, north); !errors.Is(err, access.ErrForbidden) {
		t.Fatalf("admin read audit: %v", err)
	}
	denied(manager, command(admin, 1, "administrator", "employee"), access.ErrForbidden)
	denied(manager, command(admin, 1), access.ErrConflict)
	denied(manager, command(foreign, 1, "billing"), access.ErrNotFound)
	denied(manager, command(employee, 1, "unknown"), access.ErrInvalid)
	denied(manager, command(employee, 1, "employee", "employee"), access.ErrInvalid)
	denied(manager, command(employee, 2, "employee"), access.ErrStale)
	denied(reader, command(employee, 1, "billing"), access.ErrForbidden)
	if len(events()) != 0 {
		t.Fatal("unsuccessful command left success audit")
	}

	replace := command(employee, 1, "employee", "billing")
	race := func(hashes [2][32]byte, commands [2]access.ChangeRoles, version int64) (error, error) {
		t.Helper()
		start := make(chan struct{})
		results := make(chan error, 2)
		for i := range 2 {
			conn, err := db.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Release()
			go func() {
				<-start
				v, err := New(conn).ChangeRoles(ctx, hashes[i], commands[i])
				if err == nil && v != version {
					err = errors.New("wrong version")
				}
				results <- err
			}()
		}
		close(start)
		return <-results, <-results
	}
	first, second := race([2][32]byte{manager, manager}, [2]access.ChangeRoles{replace, replace}, 2)
	if first != nil || second != nil {
		t.Fatalf("duplicate replay: %v / %v", first, second)
	}
	check(2, "billing", "employee")
	if _, err := store.Current(ctx, reader); !errors.Is(err, access.ErrRejected) {
		t.Fatalf("active session survived role change: %v", err)
	}
	exec("UPDATE staff SET disabled_at=now() WHERE id=$1", employee)
	if v, err := store.ChangeRoles(ctx, manager, replace); err != nil || v != 2 {
		t.Fatalf("receipt after disable: %v %v", v, err)
	}
	denied(manager, command(employee, 2), access.ErrNotFound)
	exec("UPDATE staff SET disabled_at=NULL WHERE id=$1", employee)
	foreignReplay := replace
	foreignReplay.StaffID = foreign
	denied(manager, foreignReplay, access.ErrConflict)
	modified := replace
	modified.Roles = []string{"billing"}
	denied(manager, modified, access.ErrConflict)
	if rows := events(); len(rows) != 1 || rows[0].Outcome != "success" || rows[0].Action != "grants.replace" {
		t.Fatalf("audit: %+v", rows)
	}

	exec("ALTER TABLE audit_events ADD CONSTRAINT fail_audit CHECK (false) NOT VALID")
	end := command(employee, 2)
	if _, err := store.ChangeRoles(ctx, manager, end); err == nil {
		t.Fatal("missing audit accepted")
	}
	check(2, "billing", "employee")
	exec("ALTER TABLE audit_events DROP CONSTRAINT fail_audit")
	exec("ALTER TABLE command_receipts ADD CONSTRAINT fail_receipt CHECK (false) NOT VALID")
	if _, err := store.ChangeRoles(ctx, manager, end); err == nil {
		t.Fatal("missing receipt accepted")
	}
	if len(events()) != 1 {
		t.Fatal("failed receipt left audit")
	}
	check(2, "billing", "employee")
	exec("ALTER TABLE command_receipts DROP CONSTRAINT fail_receipt")
	if v, err := store.ChangeRoles(ctx, manager, end); err != nil || v != 3 {
		t.Fatalf("end membership: %d %v", v, err)
	}
	check(3)
	if !members()[0].Ended {
		t.Fatal("ended membership indistinguishable from ungranted")
	}
	replace.RequestID = uuid.NewString()
	replace.Roles = []string{"billing", "employee"}
	if v, err := store.ChangeRoles(ctx, manager, replace); err != nil || v != 2 {
		t.Fatalf("late replay: %d %v", v, err)
	}
	check(3)
	if !members()[0].Ended {
		t.Fatal("ended membership indistinguishable from ungranted")
	}
	if v, err := store.ChangeRoles(ctx, manager, command(employee, 3, "employee")); err != nil || v != 4 {
		t.Fatalf("reinstate: %d %v", v, err)
	}
	check(4, "employee")
	if members()[0].Ended {
		t.Fatal("reinstated membership still ended")
	}
	if len(events()) != 3 {
		t.Fatal("duplicate or missing audit")
	}
	var receipts int
	err := db.QueryRow(ctx, `SELECT count(*) FROM command_receipts WHERE staff_id = $1 AND expires_at BETWEEN now() + interval '23 hours 59 minutes' AND now() + interval '24 hours'`, admin).Scan(&receipts)
	if err != nil || receipts != 3 {
		t.Fatalf("unexpected receipts %d %v", receipts, err)
	}
	exec(`UPDATE command_receipts SET expires_at = now() WHERE request_key = $1`, replace.Key)
	denied(manager, replace, access.ErrStale)
	exec(`INSERT INTO audit_events(request_id,office_id,action,target_kind,outcome) VALUES(gen_random_uuid(),$1,'private','staff','success')`, south)
	if len(events()) != 3 {
		t.Fatal("foreign audit event disclosed")
	}
	if _, err := store.Events(ctx, auditor, south); !errors.Is(err, access.ErrForbidden) {
		t.Fatal("foreign audit request allowed")
	}
	exec(`INSERT INTO audit_events(request_id,office_id,action,target_kind,outcome,occurred_at)
      SELECT gen_random_uuid(),$1,'event.'||n,'staff','success',now()+n*interval '1 second' FROM generate_series(1,26) AS n`, north)
	if rows := events(); len(rows) != 25 || rows[0].Action != "event.26" || rows[24].Action != "event.2" {
		t.Fatalf("audit ordering or limit: %+v", rows)
	}
	noChange, stillActive := seed(north, "Same roles", "employee")
	exec("INSERT INTO role_grants VALUES ($1,$2,'billing')", north, noChange)
	if v, err := store.ChangeRoles(ctx, manager, command(noChange, 1, "employee", "billing")); err != nil || v != 1 {
		t.Fatalf("unchanged roles advanced version: %v %v", v, err)
	}
	if _, err := store.Current(ctx, stillActive); err != nil {
		t.Fatal("unchanged roles revoked session", err)
	}
	alternate, altHash := seed(north, "Second admin", "administrator")
	first, second = race([2][32]byte{manager, altHash}, [2]access.ChangeRoles{command(admin, 1), command(alternate, 1)}, 2)
	if first == nil {
		first, second = second, first
	}
	if !errors.Is(first, access.ErrConflict) || second != nil {
		t.Fatalf("last-admin race %v / %v", first, second)
	}
	exec(`UPDATE sessions SET revoked_at=now() WHERE token_hash=$1`, manager[:])
	denied(manager, end, access.ErrRejected)
	for _, sql := range []string{"TRUNCATE audit_events", "UPDATE audit_events SET action='changed'", "DELETE FROM audit_events"} {
		if _, err := db.Exec(ctx, sql); err == nil {
			t.Fatalf("audit mutation accepted: %s", sql)
		}
	}
}
