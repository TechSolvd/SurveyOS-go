package access

import "strings"

// Grant associates one role and permission with a single office.
type Grant struct {
	OfficeID, OfficeName, Role, Permission, TimeZone string
}

// Principal identifies a local staff member and their office grants.
type Principal struct {
	UserID, StaffID, DisplayName string
	Grants                       []Grant
}

// Binding links a provisioned workforce identity to a local principal.
type Binding struct {
	Issuer, Subject string
	Disabled        bool
	Principal       Principal
}

// Resolve requires MFA and exactly one enabled binding with no other matches.
// It returns an independent copy of eligible grants or ErrRejected on denial.
func Resolve(id Identity, bindings []Binding) (Principal, error) {
	if !id.MFA || strings.TrimSpace(id.Issuer) == "" || strings.TrimSpace(id.Subject) == "" {
		return Principal{}, ErrRejected
	}

	var match *Binding
	for i := range bindings {
		b := &bindings[i]
		if b.Issuer != id.Issuer || b.Subject != id.Subject {
			continue
		}
		if match != nil || b.Disabled {
			return Principal{}, ErrRejected
		}
		match = b
	}
	if match == nil {
		return Principal{}, ErrRejected
	}

	p := match.Principal
	if strings.TrimSpace(p.UserID) == "" || strings.TrimSpace(p.StaffID) == "" {
		return Principal{}, ErrRejected
	}
	p.Grants = nil
	for _, g := range match.Principal.Grants {
		if g.eligible() {
			p.Grants = append(p.Grants, g)
		}
	}
	if len(p.Grants) == 0 {
		return Principal{}, ErrRejected
	}
	return p, nil
}

// Allows checks for an eligible grant matching both office and permission.
func (p Principal) Allows(officeID, permission string) bool {
	for _, g := range p.Grants {
		if g.OfficeID == officeID && g.Permission == permission && g.eligible() {
			return true
		}
	}
	return false
}

func (g Grant) eligible() bool {
	if strings.TrimSpace(g.OfficeID) == "" {
		return false
	}
	switch g.Role {
	case "employee", "coordinator":
		return g.Permission == "dashboard.read"
	case "administrator":
		return g.Permission == "grants.manage"
	case "auditor":
		return g.Permission == "audit.read"
	case "billing":
		return g.Permission == "billing.read"
	default:
		return false
	}
}
