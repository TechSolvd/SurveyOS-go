// Package postgres resolves employee identities and current office access.
package postgres

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
)

//go:generate sqlc generate -f ../../../sqlc.yaml

// Store resolves active employees and manages office permissions.
type Store struct {
	db      sqlcgen.DBTX
	queries interface {
		Current(context.Context, []byte) ([]sqlcgen.CurrentRow, error)
		Lookup(context.Context, sqlcgen.LookupParams) ([]sqlcgen.LookupRow, error)
	}
}

// New uses the caller's connection pool or transaction.
func New(pool sqlcgen.DBTX) *Store {
	return &Store{db: pool, queries: sqlcgen.New(pool)}
}

// Lookup returns at most one binding for an exact verified issuer and subject.
func (s *Store) Lookup(ctx context.Context, issuer, subject string) ([]access.Binding, error) {
	rows, err := s.queries.Lookup(ctx, sqlcgen.LookupParams{Issuer: issuer, Subject: subject})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	p, err := principal(rows)
	if err != nil {
		return nil, err
	}
	return []access.Binding{{Issuer: issuer, Subject: subject, Principal: p}}, nil
}

// Current rechecks eligibility and expiry without extending the session.
func (s *Store) Current(ctx context.Context, hash [32]byte) (access.Principal, error) {
	rows, err := s.queries.Current(ctx, hash[:])
	if err != nil {
		return access.Principal{}, err
	}
	return principal(rows)
}

// Both queries project the same fields. Never combine grants from different employees.
func principal[T sqlcgen.LookupRow | sqlcgen.CurrentRow](rows []T) (access.Principal, error) {
	if len(rows) == 0 {
		return access.Principal{}, access.ErrRejected
	}
	first := sqlcgen.CurrentRow(rows[0])
	p := access.Principal{
		UserID:      first.UserID,
		StaffID:     first.StaffID,
		DisplayName: first.DisplayName,
		Grants:      make([]access.Grant, 0, len(rows)),
	}
	for _, r := range rows {
		row := sqlcgen.CurrentRow(r)
		if row.UserID != p.UserID || row.StaffID != p.StaffID {
			return access.Principal{}, access.ErrRejected
		}
		p.Grants = append(p.Grants, access.Grant{
			OfficeID:   row.OfficeID,
			OfficeName: row.OfficeName,
			TimeZone:   row.TimeZone,
			Role:       row.RoleCode,
			Permission: row.PermissionCode,
		})
	}
	return p, nil
}
