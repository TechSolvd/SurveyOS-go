#!/usr/bin/env bash

# Offline contract tests for E1 F01 N01 N02: identity resolution and role
# permission checks in github.com/TechSolvd/SurveyOS-go/internal/access.
#
# Only the approved contract is used: Resolve(Identity, []Binding) and
# Principal.Allows(officeID, permission). All identities are synthetic. The
# module is copied without Git metadata into a temporary directory and tested
# with the module proxy disabled, so no credentials or network are involved.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cp "$root/go.mod" "$work/go.mod"
[[ ! -f "$root/go.sum" ]] || cp "$root/go.sum" "$work/go.sum"
cp -R "$root/internal" "$work/internal"

cat >"$work/employee_contract_test.go" <<'EOF'
package contract_test

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

const iss = "https://idp.example.invalid"

func grant(office, role, perm string) access.Grant {
	return access.Grant{OfficeID: office, OfficeName: "Office " + office, Role: role, Permission: perm}
}

func binding(issuer, subject string, g ...access.Grant) access.Binding {
	return access.Binding{
		Issuer:  issuer,
		Subject: subject,
		Principal: access.Principal{
			UserID:      "user-" + subject,
			StaffID:     "staff-" + subject,
			DisplayName: "Synthetic " + subject,
			Grants:      g,
		},
	}
}

func active() []access.Grant {
	return []access.Grant{grant("o1", "employee", "dashboard.read")}
}

func TestResolveSuccess(t *testing.T) {
	grants := []access.Grant{
		grant("o1", "employee", "dashboard.read"),
		grant("o2", "auditor", "audit.read"),
	}
	bindings := []access.Binding{
		binding(iss, "other", active()...),
		binding(iss, "alice", grants...),
		binding("https://other.example.invalid", "alice", active()...),
	}
	p, err := access.Resolve(access.Identity{Issuer: iss, Subject: "alice", MFA: true}, bindings)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.UserID != "user-alice" || p.StaffID != "staff-alice" || p.DisplayName != "Synthetic alice" {
		t.Fatalf("wrong principal: %+v", p)
	}
	if len(p.Grants) != 2 || p.Grants[0] != grants[0] || p.Grants[1] != grants[1] {
		t.Fatalf("wrong grants: %+v", p.Grants)
	}
}

func TestResolveFailsClosed(t *testing.T) {
	disabled := binding(iss, "dis", active()...)
	disabled.Disabled = true
	cases := []struct {
		name     string
		id       access.Identity
		bindings []access.Binding
	}{
		{"missing MFA", access.Identity{Issuer: iss, Subject: "a"}, []access.Binding{binding(iss, "a", active()...)}},
		{"disabled", access.Identity{Issuer: iss, Subject: "dis", MFA: true}, []access.Binding{disabled}},
		{"unknown subject", access.Identity{Issuer: iss, Subject: "zed", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"unknown issuer", access.Identity{Issuer: "https://x.example.invalid", Subject: "a", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"issuer case differs", access.Identity{Issuer: "HTTPS://IDP.EXAMPLE.INVALID", Subject: "a", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"subject case differs", access.Identity{Issuer: iss, Subject: "A", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"subject has whitespace", access.Identity{Issuer: iss, Subject: "a ", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"no bindings", access.Identity{Issuer: iss, Subject: "a", MFA: true}, nil},
		{"ambiguous", access.Identity{Issuer: iss, Subject: "a", MFA: true}, []access.Binding{binding(iss, "a", active()...), binding(iss, "a", active()...)}},
		{"empty issuer", access.Identity{Subject: "a", MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"empty subject", access.Identity{Issuer: iss, MFA: true}, []access.Binding{binding(iss, "a", active()...)}},
		{"empty identifiers match empty binding", access.Identity{MFA: true}, []access.Binding{binding("", "", active()...)}},
		{"empty subject matches empty binding", access.Identity{Issuer: iss, MFA: true}, []access.Binding{binding(iss, "", active()...)}},
		{"empty issuer matches empty binding", access.Identity{Subject: "a", MFA: true}, []access.Binding{binding("", "a", active()...)}},
		{"nil grants", access.Identity{Issuer: iss, Subject: "a", MFA: true}, []access.Binding{binding(iss, "a")}},
		{"empty grants", access.Identity{Issuer: iss, Subject: "a", MFA: true}, []access.Binding{binding(iss, "a", []access.Grant{}...)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := access.Resolve(c.id, c.bindings)
			if err == nil {
				t.Fatalf("expected error, got principal %+v", p)
			}
			if p.UserID != "" || p.StaffID != "" || len(p.Grants) != 0 {
				t.Fatalf("error must not return access: %+v", p)
			}
		})
	}
}

func TestResolveDoesNotAuthorizeOnFailure(t *testing.T) {
	p, err := access.Resolve(access.Identity{Issuer: iss, Subject: "a"}, []access.Binding{binding(iss, "a", active()...)})
	if err == nil {
		t.Fatal("expected error")
	}
	if p.Allows("o1", "dashboard.read") {
		t.Fatal("failed resolution must not allow access")
	}
}

func TestAllowsRolePermissionMatrix(t *testing.T) {
	roles := []string{"employee", "coordinator", "administrator", "auditor", "billing"}
	perms := []string{"dashboard.read", "grants.manage", "audit.read", "billing.read"}
	allowed := map[string]string{
		"employee":      "dashboard.read",
		"coordinator":   "dashboard.read",
		"administrator": "grants.manage",
		"auditor":       "audit.read",
		"billing":       "billing.read",
	}
	for _, role := range roles {
		for _, perm := range perms {
			p := access.Principal{Grants: []access.Grant{grant("o1", role, perm)}}
			want := allowed[role] == perm
			if got := p.Allows("o1", perm); got != want {
				t.Errorf("role %q permission %q: got %v, want %v", role, perm, got, want)
			}
		}
	}
}

func TestAllowsOfficeAndUnknownValues(t *testing.T) {
	p := access.Principal{Grants: []access.Grant{
		grant("o1", "employee", "dashboard.read"),
		grant("o2", "auditor", "audit.read"),
	}}
	cases := []struct {
		name         string
		office, perm string
		want         bool
	}{
		{"granted office one", "o1", "dashboard.read", true},
		{"granted office two", "o2", "audit.read", true},
		{"permission granted in other office", "o1", "audit.read", false},
		{"permission granted in other office reversed", "o2", "dashboard.read", false},
		{"unknown office", "o3", "dashboard.read", false},
		{"office prefix", "o", "dashboard.read", false},
		{"office case", "O1", "dashboard.read", false},
		{"empty office", "", "dashboard.read", false},
		{"empty permission", "o1", "", false},
		{"permission case", "o1", "Dashboard.Read", false},
		{"permission prefix", "o1", "dashboard", false},
		{"unknown permission", "o1", "dashboard.write", false},
		{"ungranted known permission", "o1", "billing.read", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.Allows(c.office, c.perm); got != c.want {
				t.Fatalf("Allows(%q, %q) = %v, want %v", c.office, c.perm, got, c.want)
			}
		})
	}
}

func TestAllowsDeniesUnknownRoles(t *testing.T) {
	for _, role := range []string{"", "root", "Employee", "employee ", "owner"} {
		for _, perm := range []string{"dashboard.read", "grants.manage", "audit.read", "billing.read", "other"} {
			p := access.Principal{Grants: []access.Grant{grant("o1", role, perm)}}
			if p.Allows("o1", perm) {
				t.Errorf("unknown role %q must not allow %q", role, perm)
			}
		}
	}
}

func TestAllowsWithoutGrants(t *testing.T) {
	var zero access.Principal
	if zero.Allows("o1", "dashboard.read") || zero.Allows("", "") {
		t.Fatal("principal without grants must deny everything")
	}
	empty := access.Principal{Grants: []access.Grant{}}
	if empty.Allows("o1", "dashboard.read") {
		t.Fatal("principal with empty grants must deny everything")
	}
}
EOF

cd "$work"
export GOPROXY=off GOFLAGS= GOWORK=off
exec go test -count=1 .
