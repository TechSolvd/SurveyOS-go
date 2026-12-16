//go:build integration

package work_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/command"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type (
	Command    = work.Command
	Assignment = work.Assignment
	Input      = work.Input
	Result     = work.Result
)

var workCommand = work.TestCommandInput

// Clone the disposable, migrated database so race tests can commit transactions
// on independent connections without leaving persistent fixtures or audit rows.
func commandDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	const socket = "host=/var/run/postgresql user=postgres sslmode=disable"
	c, err := pgx.Connect(t.Context(), socket+" dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	name := "work_" + uuid.New().String()[:8]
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

type commandFixture struct {
	ctx                                                   context.Context
	store                                                 *command.Store
	north, south, coordinator, worker, colleague, foreign string
	manager, employee, second, outsider                   [32]byte
	run                                                   func([32]byte, Command, error) Result
	do                                                    func(string, Result, string, Input) Result
	exec                                                  func(string, ...any)
	query                                                 func(string, ...any) string
	check                                                 func(string, ...any)
}

func setupCommands(t *testing.T) commandFixture {
	t.Helper()
	db := commandDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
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
	coordinator, manager := seed(north, "Coordinator", "coordinator")
	worker, employee := seed(north, "Worker", "employee")
	colleague, second := seed(north, "Colleague", "employee")
	foreign, _ := seed(south, "Foreign", "employee")
	_, outsider := seed(south, "Other office", "coordinator")
	store := command.New(db)
	run := func(hash [32]byte, c Command, want error) Result {
		t.Helper()
		result, err := store.Execute(ctx, hash, c)
		if !errors.Is(err, want) {
			t.Fatalf("%s: want %v, got %v", c.Action, want, err)
		}
		return result
	}
	do := func(action string, parent Result, child string, in Input) Result {
		t.Helper()
		return run(manager, workCommand(north, action, parent, child, in), nil)
	}
	query := func(sql string, args ...any) string {
		t.Helper()
		var value string
		if err := db.QueryRow(ctx, sql, args...).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	check := func(sql string, args ...any) {
		t.Helper()
		if query("SELECT ("+sql+")::text", args...) != "true" {
			t.Fatal(sql)
		}
	}
	return commandFixture{ctx: ctx, store: store, north: north, south: south, coordinator: coordinator, worker: worker, colleague: colleague, foreign: foreign,
		manager: manager, employee: employee, second: second, outsider: outsider, run: run, do: do, exec: exec, query: query, check: check}
}

func TestWorkCommands(t *testing.T) {
	f := setupCommands(t)
	ctx, store := f.ctx, f.store
	north, coordinator, worker, colleague, foreign := f.north, f.coordinator, f.worker, f.colleague, f.foreign
	manager, employee, second, outsider := f.manager, f.employee, f.second, f.outsider
	run, do, exec, query, check := f.run, f.do, f.exec, f.query, f.check
	create := workCommand(north, "client.create", Result{}, "", Input{Kind: "organization", Name: "Synthetic", BillingAddress: "123 Example"})
	run(employee, create, access.ErrForbidden)
	run(outsider, create, access.ErrForbidden)
	client := run(manager, create, nil)
	client = do("client.edit", client, "", Input{Kind: "person", Name: "Example", BillingAddress: "Test"})
	client = do("contact.create", client, "", Input{Name: "First", Phone: "555", Primary: true})
	first := query("SELECT id::text FROM contacts")
	client = do("contact.create", client, "", Input{Name: "Second", Email: "test@example.invalid"})
	other := query("SELECT id::text FROM contacts WHERE NOT is_primary")
	run(manager, workCommand(north, "contact.primary", client, uuid.NewString(), Input{}), access.ErrNotFound)
	check("SELECT is_primary FROM contacts WHERE id=$1", first)
	client = do("contact.primary", client, other, Input{})
	check("SELECT NOT is_primary FROM contacts WHERE id=$1", first)
	client = do("contact.edit", client, first, Input{Name: "Edited", Phone: "555", Primary: true})
	client = do("contact.retire", client, first, Input{})
	check("SELECT retired_at IS NOT NULL AND NOT is_primary FROM contacts WHERE id=$1", first)
	run(manager, workCommand(north, "contact.primary", client, first, Input{}), access.ErrNotFound)
	crew := Assignment{StaffID: worker, Duty: "crew"}
	quote := workCommand(north, "project.create", Result{}, "", Input{Proposal: true, ClientID: client.ID, Name: "Test", SiteAddress: "Example", Service: "Survey", TargetDate: "2030-02-01",
		Assignments: []Assignment{crew, {StaffID: worker, Duty: "checker"}, {StaffID: colleague, Duty: "drafter"}}})
	invalid := quote
	invalid.Input.Assignments = []Assignment{crew, {StaffID: foreign, Duty: "crew"}}
	run(manager, invalid, access.ErrNotFound)
	exec("ALTER TABLE audit_events ADD CONSTRAINT reject_work CHECK(false) NOT VALID")
	if _, err := store.Execute(ctx, manager, quote); err == nil {
		t.Fatal("audit failure accepted")
	}
	exec("ALTER TABLE audit_events DROP CONSTRAINT reject_work")
	check("SELECT count(*)=0 FROM job_allocations")
	check("SELECT count(*)=0 FROM command_receipts WHERE operation='project.create'")
	type outcome struct {
		result Result
		err    error
	}
	results := make(chan outcome, 4)
	for range cap(results) {
		go func() { r, err := store.Execute(ctx, manager, quote); results <- outcome{r, err} }()
	}
	var project Result
	for range cap(results) {
		a := <-results
		if a.err != nil || a.result.Version != 1 || project.ID != "" && project != a.result {
			t.Fatalf("concurrent create: %+v %v", a.result, a.err)
		}
		project = a.result
	}
	check("SELECT count(*)=1 FROM project_history")
	check("SELECT count(*)=1 FROM projects WHERE job_number LIKE 'P-%0001' AND stage='quote'")
	check("SELECT count(*)=1 FROM audit_events WHERE action='project.create'")
	mismatch := quote
	mismatch.Input.Proposal = false
	run(manager, mismatch, access.ErrConflict)
	direct := do("project.create", Result{}, "", mismatch.Input)
	check("SELECT length(job_number)=6 AND job_number LIKE '%0002' FROM projects WHERE id=$1", direct.ID)
	do("client.archive", client, "", Input{})
	run(manager, workCommand(north, "project.create", Result{}, "", quote.Input), access.ErrNotFound)
	if run(manager, quote, nil) != project {
		t.Fatal("quote replay changed")
	}
	view := workCommand(north, "project.view", Result{ID: project.ID}, "", Input{})
	if run(employee, view, nil) != project {
		t.Fatal("view changed project")
	}
	run(employee, view, nil)
	check("SELECT count(*)=1 FROM recent_projects")
	task := workCommand(north, "task.create", project, "", Input{Title: "Visit", AssigneeID: worker})
	run(employee, task, access.ErrForbidden)
	project = run(manager, task, nil)
	task.Key = uuid.NewString()
	run(manager, task, access.ErrStale)
	taskID := query("SELECT id::text FROM tasks")
	project = do("task.edit", project, taskID, Input{Title: "Survey", AssigneeID: worker, DueAt: "2030-03-01T09:00:00-05:00"})
	progress := workCommand(north, "task.status", project, taskID, Input{Status: "in_progress"})
	run(employee, progress, access.ErrForbidden)
	project = run(manager, progress, nil)
	done := workCommand(north, "task.status", project, taskID, Input{Status: "done"})
	run(second, done, access.ErrNotFound)
	project = run(employee, done, nil)
	run(manager, workCommand(north, "task.status", project, taskID, Input{Status: "cancelled"}), access.ErrConflict)
	project = do("task.create", project, "", task.Input)
	project = do("project.assign", project, "", Input{Assignments: []Assignment{crew}})
	check("SELECT count(*)=2 FROM tasks WHERE assignee_id=$1", worker)
	run(employee, done, nil)
	do("project.assign", project, "", Input{Assignments: []Assignment{}})
	check("SELECT count(*)=0 FROM recent_projects")
	check("SELECT assignee_id IS NULL AND version=2 FROM tasks WHERE status='open'")
	check("SELECT assignee_id=$1 FROM tasks WHERE status='done'", worker)
	run(employee, done, access.ErrNotFound)
	run(employee, view, access.ErrNotFound)
	exec("INSERT INTO role_grants VALUES ($1,$2,'employee')", north, coordinator)
	dual := Assignment{StaffID: coordinator, Duty: "manager"}
	direct = do("project.assign", direct, "", Input{Assignments: []Assignment{dual}})
	run(manager, workCommand(north, "project.view", Result{ID: direct.ID}, "", Input{}), nil)
	do("project.assign", direct, "", Input{Assignments: []Assignment{}})
	check("SELECT count(*)=1 FROM recent_projects WHERE staff_id=$1 AND project_id=$2", coordinator, direct.ID)
	exec("DELETE FROM role_grants WHERE staff_id=$1 AND role_code='coordinator'", coordinator)
	run(manager, create, access.ErrForbidden)
	run(manager, quote, access.ErrForbidden)
}
