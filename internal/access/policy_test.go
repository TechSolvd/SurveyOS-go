package access

import (
	"reflect"
	"slices"
	"testing"
)

func policyFixture() (Identity, Binding) {
	id := Identity{Issuer: "https://id.example.invalid", Subject: "ada", MFA: true}
	return id, Binding{
		Issuer: id.Issuer, Subject: id.Subject,
		Principal: Principal{
			UserID: "u1", StaffID: "s1", DisplayName: "Ada",
			Grants: []Grant{{OfficeID: "n", OfficeName: "North", Role: "employee", Permission: "dashboard.read"}},
		},
	}
}

func TestResolveRejectsInvalidBindings(t *testing.T) {
	id, valid := policyFixture()
	disabled := valid
	disabled.Disabled = true
	noUser, noStaff := valid, valid
	noUser.Principal.UserID = " \t"
	noStaff.Principal.StaffID = "\u2003"
	for name, bindings := range map[string][]Binding{
		"disabled":           {disabled},
		"disabled duplicate": {valid, disabled},
		"invalid duplicate":  {noStaff, valid},
		"blank user":         {noUser},
		"blank staff":        {noStaff},
	} {
		t.Run(name, func(t *testing.T) {
			checkRejected(t, id, bindings)
		})
	}
	id.Subject, valid.Subject = " ", " "
	checkRejected(t, id, []Binding{valid})
}

func checkRejected(t *testing.T, id Identity, bindings []Binding) {
	t.Helper()
	got, err := Resolve(id, bindings)
	if err != ErrRejected || !reflect.DeepEqual(got, Principal{}) {
		t.Fatalf("Resolve returned %+v, %v, want zero principal and ErrRejected", got, err)
	}
}

func TestGrantEligibility(t *testing.T) {
	id, b := policyFixture()
	for _, g := range []Grant{
		{OfficeID: " ", Role: "employee", Permission: "dashboard.read"},
		{OfficeID: "n", Role: "root", Permission: "dashboard.read"},
		{OfficeID: "n", Role: "employee", Permission: "dashboard.write"},
		{OfficeID: "n", Role: "administrator", Permission: "audit.read"},
	} {
		b.Principal.Grants = []Grant{g}
		if b.Principal.Allows(g.OfficeID, g.Permission) {
			t.Errorf("allowed invalid grant %+v", g)
		}
		checkRejected(t, id, []Binding{b})
	}
}

func TestResolveFiltersWithoutSharingGrants(t *testing.T) {
	id, b := policyFixture()
	north := b.Principal.Grants[0]
	south := Grant{OfficeID: "s", OfficeName: "South", Role: "billing", Permission: "billing.read"}
	invalid := north
	invalid.Role = "auditor"
	b.Principal.Grants = []Grant{invalid, north, {}, south}
	bindings := []Binding{b}
	original := slices.Clone(b.Principal.Grants)

	got, err := Resolve(id, bindings)
	if err != nil || !slices.Equal(got.Grants, []Grant{north, south}) {
		t.Fatalf("Resolve returned %+v, %v", got, err)
	}
	if !got.Allows("s", "billing.read") || got.Allows("n", "billing.read") {
		t.Fatal("billing access must be limited to South")
	}
	got.Grants[0].Role = "administrator"
	if !slices.Equal(bindings[0].Principal.Grants, original) {
		t.Fatal("resolution or changes to the result modified the binding")
	}
}
