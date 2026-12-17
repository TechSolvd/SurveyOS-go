//go:build integration

package work_test

import (
	"errors"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func effortProject(f commandFixture, office string, token [32]byte) Result {
	client := f.run(token, workCommand(office, "client.create", Result{}, "", Input{Kind: "person", Name: "Synthetic", BillingAddress: "Test"}), nil)
	return f.run(token, workCommand(office, "project.create", Result{}, "", Input{ClientID: client.ID, Name: "Lot", SiteAddress: "Test", Service: "Boundary", Assignments: []Assignment{{StaffID: f.worker, Duty: "crew"}}}), nil)
}

func TestTimeOwnershipCorrectionsAndRollbacks(t *testing.T) {
	f := setupCommands(t)
	project := effortProject(f, f.north, f.manager)
	input := Input{Activity: "field", StartedAt: "2024-03-10T01:45:00-05:00", EndedAt: "2024-03-10T03:30:00-04:00", Billable: true, Note: "private note"}
	create := workCommand(f.north, "time.create", project, "", input)
	f.run(f.manager, create, access.ErrForbidden)
	f.run(f.second, create, access.ErrNotFound)
	f.run(f.outsider, create, access.ErrForbidden)
	project = f.run(f.employee, create, nil)
	require.Equal(t, project, f.run(f.employee, create, nil))
	original := f.query("SELECT id::text FROM time_entries")
	input.Billable = false
	correct := workCommand(f.north, "time.correct", project, original, input)
	correct.Input.Reason = "Nonbillable"
	project = f.run(f.employee, correct, nil)
	require.Equal(t, project, f.run(f.employee, correct, nil))
	f.check("SELECT count(*)=2 AND count(*) FILTER (WHERE voided_at IS NULL)=1 FROM time_entries")
	f.check("SELECT NOT billable AND replaces_id=$1 FROM time_entries WHERE voided_at IS NULL", original)
	f.check("SELECT count(*)=2 FROM audit_events WHERE action LIKE 'time.%' AND change_facts::text NOT LIKE '%private note%'")
	f.check("SELECT count(*)=3 FROM project_history WHERE project_id=$1", project.ID)
	f.check("SELECT NOT EXISTS(SELECT FROM project_history WHERE reason='Nonbillable')")
	f.check("SELECT void_reason='Nonbillable' FROM time_entries WHERE id=$1", original)
	detail, err := f.store.Project(f.ctx, f.employee, f.north, project.ID)
	require.NoError(t, err)
	require.Len(t, detail.TimeEntries, 2)
	require.Equal(t, int64(45), detail.Effort.WorkedMinutes)
	require.Zero(t, detail.Effort.BillableMinutes)
	f.run(f.employee, workCommand(f.north, "time.void", project, original, Input{Reason: "Again"}), access.ErrConflict)
	active := f.query("SELECT id::text FROM time_entries WHERE voided_at IS NULL")
	future := Input{Activity: "travel", StartedAt: "9999-01-01T00:00:00Z", EndedAt: "9999-01-01T01:00:00Z", Reason: "Wrong time"}
	f.run(f.employee, workCommand(f.north, "time.correct", project, active, future), access.ErrInvalid)
	f.check("SELECT voided_at IS NULL FROM time_entries WHERE id=$1", active)
	f.check("SELECT version=$2 FROM projects WHERE id=$1", project.ID, project.Version)
	project = f.do("project.assign", project, "", Input{Assignments: []Assignment{{StaffID: f.colleague, Duty: "checker"}}})
	f.run(f.employee, correct, access.ErrNotFound)
	f.run(f.second, workCommand(f.north, "time.void", project, active, Input{Reason: "Not mine"}), access.ErrNotFound)
	d, err := f.store.Dashboard(f.ctx, f.employee, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Zero(t, d.PersonalEffort.WorkedMinutes)
	// A second role with office-wide reads cannot restore write or replay access.
	f.exec("INSERT INTO role_grants VALUES ($1,$2,'coordinator')", f.north, f.worker)
	f.run(f.employee, correct, access.ErrNotFound)
	detail, err = f.store.Project(f.ctx, f.employee, f.north, project.ID)
	require.NoError(t, err)
	require.Empty(t, detail.TimeEntries)
	require.Equal(t, int64(45), detail.Effort.WorkedMinutes)

	// Cancellation cannot restore the former assignee's access or transfer ownership.
	project = f.do("project.stage", project, "", Input{Stage: "cancelled", Reason: "Client withdrew"})
	input.Billable = true
	input.Reason = "Client work"
	for _, actor := range [][32]byte{f.employee, f.second} {
		f.run(actor, workCommand(f.north, "time.correct", project, active, input), access.ErrNotFound)
		f.run(actor, workCommand(f.north, "time.void", project, active, Input{Reason: "Duplicate"}), access.ErrNotFound)
	}
	f.check("SELECT voided_at IS NULL AND NOT billable FROM time_entries WHERE id=$1", active)
}

func TestTimeCorrectionsAfterWorkStops(t *testing.T) {
	for _, state := range []string{"held", "complete", "cancelled", "archived"} {
		t.Run(state, func(t *testing.T) {
			f := setupCommands(t)
			p := effortProject(f, f.north, f.manager)
			record := Input{Activity: "field", StartedAt: "2024-01-01T08:00:00Z", EndedAt: "2024-01-01T09:00:00Z", Billable: true}
			p = f.run(f.employee, workCommand(f.north, "time.create", p, "", record), nil)
			original := f.query("SELECT id::text FROM time_entries")
			before := p
			switch state {
			case "held":
				p = f.do("project.hold", p, "", Input{Reason: "Weather"})
			case "complete":
				p = f.do("project.stage", p, "", Input{Stage: "drafting", Reason: "Office only"})
				p = f.do("project.stage", p, "", Input{Stage: "review"})
				p = f.do("project.stage", p, "", Input{Stage: "delivered", Outcome: "approved"})
				p = f.do("project.stage", p, "", Input{Stage: "complete"})
			case "cancelled", "archived":
				p = f.do("project.stage", p, "", Input{Stage: "cancelled", Reason: "Client withdrew"})
				if state == "archived" {
					p = f.do("project.archive", p, "", Input{})
				}
			}
			replacement := record
			replacement.Billable = false
			replacement.Reason = "Internal work"
			correct := workCommand(f.north, "time.correct", p, original, replacement)
			void := Input{Reason: "Wrong job"}
			if state == "archived" {
				f.run(f.employee, correct, access.ErrNotFound)
				f.run(f.employee, workCommand(f.north, "time.void", p, original, void), access.ErrNotFound)
				f.check("SELECT version=$1 AND archived_at IS NOT NULL FROM projects", p.Version)
				f.check("SELECT count(*)=1 AND bool_and(voided_at IS NULL) FROM time_entries")
				return
			}

			// Use a nonoverlapping interval so only the lifecycle guard can reject it.
			record.StartedAt, record.EndedAt = "2024-01-01T09:00:00Z", "2024-01-01T10:00:00Z"
			f.run(f.employee, workCommand(f.north, "time.create", p, "", record), access.ErrConflict)
			f.run(f.employee, workCommand(f.north, "time.correct", before, original, replacement), access.ErrStale)
			f.run(f.second, correct, access.ErrNotFound)
			corrected := f.run(f.employee, correct, nil)
			require.Equal(t, corrected, f.run(f.employee, correct, nil))
			require.Equal(t, p.Version+1, corrected.Version)
			f.check("SELECT void_reason='Internal work' AND billable FROM time_entries WHERE id=$1", original)
			active := f.query("SELECT id::text FROM time_entries WHERE replaces_id=$1 AND voided_at IS NULL AND NOT billable", original)

			f.run(f.employee, workCommand(f.north, "time.void", p, active, void), access.ErrStale)
			remove := workCommand(f.north, "time.void", corrected, active, void)
			f.run(f.second, remove, access.ErrNotFound)
			voided := f.run(f.employee, remove, nil)
			require.Equal(t, voided, f.run(f.employee, remove, nil))
			require.Equal(t, p.Version+2, voided.Version)
			f.check("SELECT count(*)=2 AND bool_and(voided_at IS NOT NULL) FROM time_entries")
			f.check("SELECT void_reason='Wrong job' FROM time_entries WHERE id=$1", active)
			f.check("SELECT count(*)=3 FROM audit_events WHERE action LIKE 'time.%'")
			f.check("SELECT count(*)=2 FROM project_history WHERE project_id=$1 AND version>$2", p.ID, p.Version)
			f.check("SELECT CASE WHEN held_at IS NOT NULL THEN 'held' ELSE stage END=$1 FROM projects", state)
		})
	}
}

func TestTimeRacesAcrossOffices(t *testing.T) {
	for _, action := range []string{"time.create", "time.correct"} {
		t.Run(action, func(t *testing.T) {
			f := setupCommands(t)
			f.exec("INSERT INTO memberships(office_id,staff_id) VALUES ($1,$2)", f.south, f.worker)
			f.exec("INSERT INTO role_grants VALUES ($1,$2,'employee')", f.south, f.worker)
			north := effortProject(f, f.north, f.manager)
			south := effortProject(f, f.south, f.outsider)
			var original string
			if action == "time.correct" {
				north = f.run(f.employee, workCommand(f.north, "time.create", north, "", Input{Activity: "field", StartedAt: "2024-01-01T08:00:00Z", EndedAt: "2024-01-01T09:00:00Z"}), nil)
				original = f.query("SELECT id::text FROM time_entries")
			}
			in := Input{Activity: "travel", StartedAt: "2024-01-01T09:00:00Z", EndedAt: "2024-01-01T10:00:00Z"}
			a := workCommand(f.north, action, north, original, in)
			if action == "time.correct" {
				a.Input.Reason = "Wrong interval"
			}
			b := workCommand(f.south, "time.create", south, "", in)
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, c := range []Command{a, b} {
				go func() {
					<-start
					_, err := f.store.Execute(f.ctx, f.employee, c)
					results <- err
				}()
			}
			close(start)
			e1, e2 := <-results, <-results
			require.True(t, e1 == nil && errors.Is(e2, access.ErrConflict) || e2 == nil && errors.Is(e1, access.ErrConflict), "%v, %v", e1, e2)
			f.check("SELECT count(*)=1 FROM time_entries WHERE started_at='2024-01-01 09:00:00+00' AND voided_at IS NULL")
			if original != "" {
				f.check("SELECT (voided_at IS NULL)=EXISTS(SELECT FROM time_entries WHERE office_id=$2) FROM time_entries WHERE id=$1", original, f.south)
			}
		})
	}
}

func TestEffortFailureAbortsCommand(t *testing.T) {
	f := setupCommands(t)
	project := effortProject(f, f.north, f.manager)
	c := workCommand(f.north, "time.create", project, "", Input{Activity: "review", StartedAt: "2024-04-03T09:00:00Z", EndedAt: "2024-04-03T10:00:00Z"})
	f.exec("ALTER TABLE audit_events ADD CHECK (action<>'time.create')")
	_, err := f.store.Execute(f.ctx, f.employee, c)
	require.Error(t, err)
	f.check("SELECT count(*)=0 FROM time_entries")
	f.check("SELECT count(*)=0 FROM command_receipts WHERE request_key=$1", c.Key)
	f.check("SELECT version=$2 FROM projects WHERE id=$1", project.ID, project.Version)
	f.run(f.employee, workCommand(f.north, "time.void", project, uuid.NewString(), Input{Reason: "Missing"}), access.ErrNotFound)
}
