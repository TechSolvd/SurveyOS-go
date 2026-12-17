package work

import (
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

func workCommand(office, action string, target Result, child string, input Input) Command {
	return Command{OfficeID: office, Action: action, ID: target.ID, Version: target.Version, ChildID: child,
		Key: uuid.NewString(), RequestID: uuid.NewString(), Input: input}
}

// TestCommandInput shares the command fixture with external integration tests.
var TestCommandInput = workCommand

func TestCommandDigest(t *testing.T) {
	crew := Assignment{StaffID: uuid.NewString(), Duty: "crew"}
	checker := Assignment{StaffID: crew.StaffID, Duty: "checker"}
	c := workCommand(uuid.NewString(), "project.assign", Result{ID: uuid.NewString(), Version: 1}, "", Input{Assignments: []Assignment{crew, checker}})
	d, err := commandDigest(c)
	if err != nil {
		t.Fatal(err)
	}
	if c.Input.Assignments[0] != crew {
		t.Fatal("caller data changed")
	}
	c.RequestID = uuid.NewString()
	c.Input.Assignments = []Assignment{checker, crew}
	if again, err := commandDigest(c); err != nil || again != d {
		t.Fatal("canonical replay changed")
	}
	for _, change := range []func(*Command){
		func(c *Command) { c.ID = uuid.NewString() }, func(c *Command) { c.OfficeID = uuid.NewString() },
		func(c *Command) { c.Version++ }, func(c *Command) { c.Input.Assignments = []Assignment{} },
	} {
		other := c
		change(&other)
		if changed, err := commandDigest(other); err != nil || changed == d {
			t.Fatal("unbound command field")
		}
	}
}

func TestCommandValidation(t *testing.T) {
	office := uuid.NewString()
	p := Result{ID: uuid.NewString(), Version: 1}
	worker := Assignment{StaffID: uuid.NewString(), Duty: "crew"}
	negative := int32(-1)
	quote := Input{ClientID: uuid.NewString(), Name: "Survey", Service: "Boundary", SiteAddress: "Site", EstimatedPoints: &negative}
	for _, c := range []Command{
		workCommand(office, "client.create", Result{}, "", Input{Kind: "person", Name: strings.Repeat("X", 1025), BillingAddress: "Test"}),
		workCommand(office, "task.create", p, "", Input{Title: "Study", AssigneeID: "invalid"}),
		workCommand(office, "project.assign", p, "", Input{}),
		workCommand(office, "project.assign", p, "", Input{Assignments: []Assignment{worker, worker}}),
		workCommand(office, "project.assign", p, "", Input{Assignments: []Assignment{{StaffID: worker.StaffID, Duty: "owner"}}}),
		workCommand(office, "project.create", Result{}, "", quote),
		workCommand(office, "task.create", p, "", Input{Title: "Study", DueAt: "2026-03-01T09:00:00"}),
		workCommand(office, "task.create", p, "", Input{Title: "Study", DueAt: "2026-03-01T09:00:00+23:00"}),
		workCommand(office, "task.create", p, "", Input{Title: "Study", DueAt: "0000-12-31T23:30:00-01:00"}),
		workCommand(office, "task.edit", p, uuid.NewString(), Input{Title: "Study", DueAt: "2026-03-01T09:00:00.1234567Z"}),
		workCommand(office, "task.create", p, "", Input{Title: " "}),
		workCommand(office, "task.status", p, uuid.NewString(), Input{Status: "unknown"}),
		workCommand(office, "client.create", Result{}, "", Input{Kind: "user", Name: "Employee", BillingAddress: "Test"}),
		workCommand(office, "contact.create", p, "", Input{Name: "Employee"}),
		workCommand(office, "contact.edit", p, "", Input{Name: "Employee", Phone: "555"}),
		workCommand(office, "client.archive", p, uuid.NewString(), Input{}),
		workCommand(office, "project.view", p, "", Input{}),
		workCommand(office, "project.accept", p, "", Input{}),
	} {
		if _, err := commandDigest(c); err != access.ErrInvalid {
			t.Errorf("accepted invalid %s", c.Action)
		}
	}
}

func TestSearchCodePointLimit(t *testing.T) {
	for _, resource := range []string{"billing", "dashboard", "clients"} {
		for _, q := range []string{strings.Repeat("é", 200), strings.Repeat("🗺", 200)} {
			if _, err := pageOffset(Filter{Q: q}, "staff", resource); err != nil {
				t.Errorf("%s: rejected 200 Unicode characters: %v", resource, err)
			}
			if _, err := pageOffset(Filter{Q: q + "a"}, "staff", resource); err != access.ErrInvalid {
				t.Errorf("%s: accepted 201 characters", resource)
			}
		}
	}
}
