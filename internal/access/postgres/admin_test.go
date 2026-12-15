package postgres

import (
	"errors"
	"slices"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

func TestRoleDigest(t *testing.T) {
	cmd := access.ChangeRoles{OfficeID: uuid.NewString(), StaffID: uuid.NewString(), RequestID: uuid.NewString(), Key: uuid.NewString(), Version: 1, Roles: []string{"employee", "auditor"}}
	input := cmd
	digest, err := roleDigest(&cmd)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(input.Roles, []string{"employee", "auditor"}) || !slices.IsSorted(cmd.Roles) {
		t.Fatal("roles were not independently normalized")
	}
	replay := cmd
	replay.RequestID = uuid.NewString()
	if got, err := roleDigest(&replay); err != nil || got != digest {
		t.Fatal("request correlation changed replay hash")
	}

	for _, change := range []func(*access.ChangeRoles){
		func(c *access.ChangeRoles) { c.OfficeID = uuid.NewString() },
		func(c *access.ChangeRoles) { c.StaffID = uuid.NewString() },
		func(c *access.ChangeRoles) { c.Version++ },
		func(c *access.ChangeRoles) { c.Roles = []string{} },
	} {
		c := cmd
		change(&c)
		if got, err := roleDigest(&c); err != nil || got == digest {
			t.Fatal("changed input matched original digest")
		}
	}
	for _, invalid := range []func(*access.ChangeRoles){
		func(c *access.ChangeRoles) { c.Key = uuid.Nil.String() },
		func(c *access.ChangeRoles) { c.Key = uuid.NewSHA1(uuid.Nil, []byte("test")).String() },
		func(c *access.ChangeRoles) { c.OfficeID = uuid.Nil.String() },
		func(c *access.ChangeRoles) { c.StaffID = "unknown" },
		func(c *access.ChangeRoles) { c.RequestID = "" },
		func(c *access.ChangeRoles) { c.Version = 0 },
		func(c *access.ChangeRoles) { c.Roles = nil },
		func(c *access.ChangeRoles) { c.Roles = []string{"administrator", "administrator"} },
		func(c *access.ChangeRoles) { c.Roles = []string{"employee", "invalid"} },
	} {
		c := cmd
		invalid(&c)
		if _, err := roleDigest(&c); !errors.Is(err, access.ErrInvalid) {
			t.Fatal("accepted invalid input")
		}
	}
}
