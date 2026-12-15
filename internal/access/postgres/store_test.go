package postgres

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
)

type stub struct {
	lookup sqlcgen.LookupParams
	hash   []byte
	rows   []sqlcgen.CurrentRow
	err    error
}

func (s *stub) Current(_ context.Context, hash []byte) ([]sqlcgen.CurrentRow, error) {
	s.hash = hash
	return s.rows, s.err
}

func (s *stub) Lookup(_ context.Context, params sqlcgen.LookupParams) ([]sqlcgen.LookupRow, error) {
	s.lookup = params
	var rows []sqlcgen.LookupRow
	for _, row := range s.rows {
		rows = append(rows, sqlcgen.LookupRow(row))
	}
	return rows, s.err
}

func TestLookupAndCurrent(t *testing.T) {
	db := &stub{rows: []sqlcgen.CurrentRow{
		{UserID: "local", StaffID: "staff", DisplayName: "Ada", OfficeID: "n", OfficeName: "North", RoleCode: "employee", PermissionCode: "dashboard.read"},
		{UserID: "local", StaffID: "staff", DisplayName: "Ada", OfficeID: "s", OfficeName: "South", RoleCode: "billing", PermissionCode: "billing.read"},
	}}
	store := &Store{queries: db}
	ctx := t.Context()
	digest := [32]byte{1, 2, 3}

	bindings, err := store.Lookup(ctx, "https://workforce.invalid", "Case")
	if err != nil || len(bindings) != 1 {
		t.Fatalf("lookup %v, %v", bindings, err)
	}
	got := bindings[0]
	if db.lookup.Issuer != "https://workforce.invalid" || db.lookup.Subject != "Case" || got.Issuer != db.lookup.Issuer || got.Subject != db.lookup.Subject {
		t.Fatal("Changed external identifier")
	}
	current, err := store.Current(ctx, digest)
	if err != nil || !bytes.Equal(db.hash, digest[:]) {
		t.Fatalf("current %v", err)
	}
	for _, p := range []access.Principal{got.Principal, current} {
		if p.UserID != "local" || p.StaffID != "staff" || p.DisplayName != "Ada" || len(p.Grants) != 2 ||
			p.Grants[0] != (access.Grant{OfficeID: "n", OfficeName: "North", Role: "employee", Permission: "dashboard.read"}) ||
			p.Grants[1] != (access.Grant{OfficeID: "s", OfficeName: "South", Role: "billing", Permission: "billing.read"}) {
			t.Fatalf("unexpected principal %+v", p)
		}
	}

	db.rows[1].StaffID = "another"
	if _, err := store.Current(ctx, digest); !errors.Is(err, access.ErrRejected) {
		t.Fatal("mixed employee grants accepted")
	}
	if _, err := store.Lookup(ctx, got.Issuer, got.Subject); !errors.Is(err, access.ErrRejected) {
		t.Fatal("ambiguous identity accepted")
	}

	db.rows = nil
	if _, err := store.Current(ctx, digest); !errors.Is(err, access.ErrRejected) {
		t.Fatal("empty result kept session active")
	}
	if bindings, err := store.Lookup(ctx, got.Issuer, got.Subject); err != nil || len(bindings) != 0 {
		t.Fatal("empty result returned binding")
	}

	db.err = errors.New("database unavailable")
	if _, err := store.Current(ctx, digest); !errors.Is(err, db.err) {
		t.Fatal("lost current error")
	}
	if _, err := store.Lookup(ctx, got.Issuer, got.Subject); !errors.Is(err, db.err) {
		t.Fatal("lost lookup error")
	}
}
