//go:build integration

package work_test

import (
	"errors"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func visitProject(f commandFixture, office string, token [32]byte, staff ...string) Result {
	client := f.run(token, workCommand(office, "client.create", Result{}, "", Input{Kind: "person", Name: "Pat", BillingAddress: "North Road"}), nil)
	in := Input{ClientID: client.ID, Name: "Site", SiteAddress: "North Road", Service: "Survey"}
	for _, id := range staff {
		in.Assignments = append(in.Assignments, Assignment{StaffID: id, Duty: "crew"})
	}
	return f.run(token, workCommand(office, "project.create", Result{}, "", in), nil)
}

func TestVisitOfficesRace(t *testing.T) {
	f := setupCommands(t)
	f.exec("INSERT INTO memberships(office_id,staff_id) VALUES($1,$2)", f.south, f.worker)
	f.exec("INSERT INTO role_grants VALUES($1,$2,'employee')", f.south, f.worker)
	north := visitProject(f, f.north, f.manager, f.worker, f.colleague)
	south := visitProject(f, f.south, f.outsider, f.foreign, f.worker)
	in := Input{Title: "Survey", Activity: "field", StartsAt: "2030-01-01T09:00:00Z", EndsAt: "2030-01-01T10:00:00Z", StaffIDs: []string{f.worker, f.colleague}}
	n := workCommand(f.north, "visit.create", north, "", in)
	in.StaffIDs = []string{f.foreign, f.worker}
	s := workCommand(f.south, "visit.create", south, "", in)
	start := make(chan struct{})
	results := make(chan error, 2)
	book := func(token [32]byte, c Command) {
		<-start
		_, err := f.store.Execute(f.ctx, token, c)
		results <- err
	}
	go book(f.manager, n)
	go book(f.outsider, s)
	close(start)
	var successes, conflicts int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, access.ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	require.Equal(t, 1, successes)
	require.Equal(t, 1, conflicts)
	f.check("SELECT count(*)=1 FROM schedule_events")
	f.check("SELECT count(*)=2 FROM event_assignments")
	f.check("SELECT count(*)=1 FROM event_history")
	f.check("SELECT count(*)=1 FROM command_receipts WHERE operation='visit.create'")
	f.check("SELECT count(*)=1 FROM projects WHERE version=2")
	// The rejected crew must have no partial reservation. The winner can
	// release both workers with one cancellation and replay safely.
	first, second, token, other := n, s, f.manager, f.outsider
	if f.query("SELECT project_id::text FROM schedule_events") == south.ID {
		first, second, token, other = s, n, f.outsider, f.manager
	}
	created := f.run(token, first, nil)
	event := f.query("SELECT id::text FROM schedule_events")
	f.run(other, second, access.ErrConflict)
	f.run(token, workCommand(first.OfficeID, "visit.status", created, event, Input{Status: "cancelled"}), nil)
	f.run(other, second, nil)
	require.Equal(t, created, f.run(token, first, nil))
	f.check("SELECT count(*)=1 FROM schedule_events WHERE status='cancelled'")
	f.check("SELECT count(*)=4 FROM event_assignments")
}

func TestVisitCalendar(t *testing.T) {
	f := setupCommands(t)
	f.exec("UPDATE offices SET time_zone='America/New_York' WHERE id=$1", f.north)
	project := visitProject(f, f.north, f.manager, f.worker)
	in := Input{Title: "Site", Activity: "field", StaffIDs: []string{f.worker}}
	book := func(from, to string, allDay bool, want error) {
		t.Helper()
		in.StartsAt, in.EndsAt, in.AllDay = from, to, allDay
		r := f.run(f.manager, workCommand(f.north, "visit.create", project, "", in), want)
		if want == nil {
			project = r
		}
	}
	book("2027-03-14T02:15:00-05:00", "2027-03-14T03:45:00-04:00", false, access.ErrInvalid)
	book("2027-03-14T00:00:00-05:00", "2027-03-15T00:00:00-04:00", true, nil)
	book("2027-11-07T00:00:00-04:00", "2027-11-08T00:00:00-05:00", true, nil)
	book("2028-11-05T01:00:00-04:00", "2028-11-05T01:00:00-05:00", false, nil)
	book("2028-11-05T01:00:00-05:00", "2028-11-05T02:00:00-05:00", false, nil)
	page, err := f.store.Visits(f.ctx, f.employee, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Len(t, page.Rows, 4)
	for i, hours := range []time.Duration{23, 25, 1, 1} {
		require.Equal(t, hours*time.Hour, page.Rows[i].EndsAt.Sub(page.Rows[i].StartsAt))
	}
}

func TestVisitAgenda(t *testing.T) {
	f := setupCommands(t)
	project := visitProject(f, f.north, f.manager, f.worker, f.colleague)
	start := time.Now().UTC().Truncate(time.Minute)
	add := func(title string, offset time.Duration, worker string) string {
		t.Helper()
		in := Input{Title: title, Activity: "field", StaffIDs: []string{worker}, StartsAt: start.Add(offset).Format(time.RFC3339), EndsAt: start.Add(offset + time.Hour).Format(time.RFC3339)}
		project = f.do("visit.create", project, "", in)
		return f.query("SELECT id::text FROM schedule_events WHERE title=$1", title)
	}
	add("Past", -2*time.Hour, f.worker)
	add("Current", -30*time.Minute, f.worker)
	c := add("Cancelled", 30*time.Minute, f.worker)
	project = f.do("visit.status", project, c, Input{Status: "cancelled"})
	done := add("Finished", 30*time.Minute, f.worker)
	project = f.do("visit.status", project, done, Input{Status: "completed"})
	one := add("Travel", 2*time.Hour, f.worker)
	two := add("Research", 2*time.Hour, f.colleague)
	d, err := f.store.Dashboard(f.ctx, f.manager, work.Filter{OfficeID: f.north, Queue: "office"})
	require.NoError(t, err)
	require.Len(t, d.OngoingVisits, 1)
	require.Equal(t, "Current", d.OngoingVisits[0].Title)
	require.NotNil(t, d.NextVisit)
	require.Equal(t, min(one, two), d.NextVisit.ID)
	mine, err := f.store.Dashboard(f.ctx, f.second, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Empty(t, mine.OngoingVisits)
	require.NotNil(t, mine.NextVisit)
	require.Equal(t, two, mine.NextVisit.ID)
	f.run(f.manager, workCommand(f.north, "project.stage", project, "", Input{Stage: "cancelled", Reason: "Closing"}), access.ErrConflict)
	f.exec("UPDATE projects SET held_at=now(),hold_reason='Weather' WHERE id=$1", project.ID)
	f.run(f.manager, workCommand(f.north, "visit.status", project, one, Input{Status: "confirmed"}), access.ErrConflict)
	f.do("visit.status", project, one, Input{Status: "cancelled"})
}

func TestVisitAssignmentRemoval(t *testing.T) {
	f := setupCommands(t)
	p := visitProject(f, f.north, f.manager, f.worker, f.colleague)
	in := Input{Title: "Private", Notes: "restricted", Activity: "field", StaffIDs: []string{f.worker, f.colleague}, StartsAt: "2030-01-01T00:00:00Z", EndsAt: "2030-01-01T02:00:00Z"}
	p = f.do("visit.create", p, "", in)
	id := f.query("SELECT id::text FROM schedule_events")
	p = f.do("visit.status", p, id, Input{Status: "confirmed"})
	p = f.do("project.assign", p, "", Input{Assignments: []Assignment{{StaffID: f.worker, Duty: "crew"}, {StaffID: f.colleague, Duty: "manager"}}})
	f.check("SELECT status='confirmed' AND version=2 FROM schedule_events")
	p = f.do("project.assign", p, "", Input{Assignments: []Assignment{{StaffID: f.colleague, Duty: "manager"}}})
	f.check("SELECT status='planned' AND version=3 FROM schedule_events")
	f.check("SELECT count(*)=1 AND bool_and(staff_id=$1) FROM event_assignments", f.colleague)
	f.check("SELECT removed_staff_ids=ARRAY[$1::uuid] FROM event_history WHERE version=3", f.worker)
	f.exec("SELECT revoke_work_access($1,NULL,NULL,$2,true)", f.colleague, uuid.NewString())
	p.Version++
	f.check("SELECT version=$1 FROM projects", p.Version)
	f.check("SELECT count(*)=0 FROM event_assignments")
	f.check("SELECT count(*)=4 FROM event_history")
	for _, status := range []string{"confirmed", "completed"} {
		f.run(f.manager, workCommand(f.north, "visit.status", p, id, Input{Status: status}), access.ErrConflict)
	}
	empty, err := f.store.Visits(f.ctx, f.manager, work.Filter{OfficeID: f.north, Queue: "unstaffed"})
	require.NoError(t, err)
	require.Len(t, empty.Rows, 1)
	require.Empty(t, empty.Rows[0].StaffIDs)
	p = f.do("project.assign", p, "", Input{Assignments: []Assignment{{StaffID: f.worker, Duty: "crew"}}})
	page, err := f.store.Visits(f.ctx, f.employee, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Empty(t, page.Rows)
	in.StaffIDs = []string{f.worker}
	p = f.do("visit.edit", p, id, in)
	f.do("visit.status", p, id, Input{Status: "completed"})
	f.exec("SELECT revoke_work_access($1,$2,NULL,$3,true)", f.worker, f.north, uuid.NewString())
	f.check("SELECT status='completed' FROM schedule_events")
	f.check("SELECT staff_id=$1 FROM event_assignments", f.worker)
}

func TestVisitCursorSurvivesArchive(t *testing.T) {
	f := setupCommands(t)
	jobs := map[string]Result{}
	for _, worker := range []string{f.worker, f.colleague} {
		p := visitProject(f, f.north, f.manager, worker)
		in := Input{Title: "Tie", Activity: "field", StartsAt: "2030-01-01T09:00:00.123456Z", EndsAt: "2030-01-01T10:00:00Z", StaffIDs: []string{worker}}
		p = f.do("visit.create", p, "", in)
		jobs[p.ID] = p
	}
	filter := work.Filter{OfficeID: f.north, Queue: "office", Limit: 1}
	page, err := f.store.Visits(f.ctx, f.manager, filter)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	require.Equal(t, 2, page.Total)
	require.NotEmpty(t, page.NextCursor)
	first := page.Rows[0]
	filter.Cursor = page.NextCursor
	p := f.do("visit.status", jobs[first.ProjectID], first.ID, Input{Status: "completed"})
	p = f.do("project.stage", p, "", Input{Stage: "cancelled", Reason: "Cancelled"})
	f.do("project.archive", p, "", Input{})
	next, err := f.store.Visits(f.ctx, f.manager, filter)
	require.NoError(t, err)
	require.Equal(t, 1, next.Total)
	require.Len(t, next.Rows, 1)
	require.Greater(t, next.Rows[0].ID, first.ID)
	require.Empty(t, next.NextCursor)
	filter.Limit = 2
	_, err = f.store.Visits(f.ctx, f.manager, filter)
	require.ErrorIs(t, err, access.ErrInvalid)
}
