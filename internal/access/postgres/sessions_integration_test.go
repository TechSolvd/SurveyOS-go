//go:build integration

package postgres_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A private copy of the migrated, synthetic database allows testing real
// commits and audit failures without modifying another integration fixture.
func sessionDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	const conn = "host=/var/run/postgresql user=postgres sslmode=disable dbname="
	admin, err := pgxpool.New(t.Context(), conn+"postgres")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	if _, err = admin.Exec(t.Context(), "CREATE DATABASE session_tests TEMPLATE surveyos"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE session_tests"); err != nil {
			t.Error(err)
		}
	})
	pool, err := pgxpool.New(t.Context(), conn+"session_tests")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestSessionLifecycle(t *testing.T) {
	ctx := t.Context()
	db := sessionDatabase(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(query string, args ...any) {
		t.Helper()
		var ok bool
		if err := db.QueryRow(ctx, query, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("failed check %s: %v", query, err)
		}
	}
	exec(`INSERT INTO users DEFAULT VALUES;
	INSERT INTO external_identities(issuer, subject, user_id) SELECT 'https://login.invalid','Alice',id FROM users;
	INSERT INTO staff(user_id,display_name) SELECT id,'Employee' FROM users;
	INSERT INTO offices(code,name,time_zone) VALUES('TEST','Test','UTC');
	INSERT INTO memberships(office_id,staff_id) SELECT offices.id,staff.id FROM offices CROSS JOIN staff;
	INSERT INTO role_grants SELECT office_id,staff_id,'employee' FROM memberships;`)
	s := postgres.NewSessions(db)
	id := access.Identity{Issuer: "https://login.invalid", Subject: "Alice", MFA: true}
	bindings, err := s.Lookup(ctx, id.Issuer, id.Subject)
	if err != nil {
		t.Fatal(err)
	}
	p, err := access.Resolve(id, bindings)
	if err != nil {
		t.Fatal(err)
	}
	first := sha256.Sum256([]byte("first"))
	second := sha256.Sum256([]byte("second"))
	rejected := func(err error) {
		t.Helper()
		if !errors.Is(err, access.ErrRejected) {
			t.Fatalf("expected rejection, got %v", err)
		}
	}
	allowed := func(hash [32]byte) {
		t.Helper()
		got, err := s.Current(ctx, hash)
		if err != nil || got.StaffID != p.StaffID || got.UserID != p.UserID || !got.Allows(p.Grants[0].OfficeID, "dashboard.read") {
			t.Fatalf("expected active session, got %+v, %v", got, err)
		}
	}
	denied := func(hash [32]byte) {
		t.Helper()
		got, err := s.Current(ctx, hash)
		rejected(err)
		if got.StaffID != "" || len(got.Grants) > 0 {
			t.Fatal("denied employee disclosed")
		}
	}
	weak := id
	weak.MFA = false
	rejected(s.Open(ctx, weak, p, first, [32]byte{}, uuid.NewString()))
	foreign := p
	foreign.UserID = uuid.NewString()
	rejected(s.Open(ctx, id, foreign, first, [32]byte{}, uuid.NewString()))
	foreign = p
	foreign.StaffID = uuid.NewString()
	rejected(s.Open(ctx, id, foreign, first, [32]byte{}, uuid.NewString()))
	for _, change := range []string{
		"UPDATE users SET disabled_at=now()",
		"UPDATE staff SET disabled_at=now()",
		"UPDATE external_identities SET revoked_at=now()",
		"UPDATE memberships SET ended_at=now()",
	} {
		exec(change)
		rejected(s.Open(ctx, id, p, first, [32]byte{}, uuid.NewString()))
		exec("UPDATE users SET disabled_at=NULL; UPDATE staff SET disabled_at=NULL; UPDATE external_identities SET revoked_at=NULL; UPDATE memberships SET ended_at=NULL")
	}
	check("SELECT NOT EXISTS (SELECT FROM sessions)")
	request := uuid.NewString()
	if err = s.Open(ctx, id, p, first, [32]byte{}, request); err != nil {
		t.Fatal(err)
	}
	check("SELECT expires_at=created_at+interval '8 hours' AND last_used_at=created_at FROM sessions WHERE token_hash=$1", first[:])
	check("SELECT count(*)=1 FROM audit_events WHERE action='session.open' AND actor_id=$1::text::uuid AND request_id=$2::text::uuid AND outcome='success'", p.StaffID, request)
	if err = s.Open(ctx, id, p, second, first, "invalid-uuid"); err == nil {
		t.Fatal("rotation survived failed audit")
	}
	allowed(first)
	denied(second)
	if err = s.Open(ctx, id, p, second, first, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	denied(first)
	check("SELECT count(*)=1 FROM audit_events WHERE action='session.rotate' AND target_id=$1::text::uuid AND outcome='success'", p.StaffID)
	allowed(second)
	exec("UPDATE sessions SET created_at=now()-interval '1 hour', last_used_at=now()-interval '20 minutes', expires_at=now()+interval '7 hours' WHERE token_hash=$1", second[:])
	allowed(second)
	check("SELECT last_used_at>created_at+interval '59 minutes' AND expires_at=created_at+interval '8 hours' FROM sessions WHERE token_hash=$1", second[:])
	if err = s.Revoke(ctx, second, "invalid-uuid"); err == nil {
		t.Fatal("logout survived failed audit")
	}
	allowed(second)
	// Competing logouts and a later retry revoke exactly once.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.Revoke(ctx, second, uuid.NewString()) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if err := s.Revoke(ctx, second, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	denied(second)
	check("SELECT count(*)=1 FROM audit_events WHERE action='session.revoke' AND outcome='success'")
	for _, change := range []string{
		"UPDATE sessions SET created_at=now()-interval '1 hour', last_used_at=now()-interval '30 minutes', expires_at=now()+interval '7 hours' WHERE token_hash=$1",
		"UPDATE sessions SET created_at=now()-interval '8 hours', last_used_at=now()-interval '1 minute', expires_at=now() WHERE token_hash=$1",
		"UPDATE staff SET version=version+1 WHERE id=(SELECT staff_id FROM sessions WHERE token_hash=$1)",
	} {
		hash := sha256.Sum256([]byte(change))
		if err = s.Open(ctx, id, p, hash, [32]byte{}, uuid.NewString()); err != nil {
			t.Fatal(err)
		}
		exec(change, hash[:])
		denied(hash)
		denied(hash)
	}
}
