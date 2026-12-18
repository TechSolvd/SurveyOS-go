//go:build integration

package work_test

import (
	"fmt"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProjectArchiveBillingAndHistory(t *testing.T) {
	f := sentProposal(t)
	f.exec("INSERT INTO role_grants VALUES($1,$2,'billing')", f.north, f.coordinator)
	hold := workCommand(f.north, "project.hold", f.project, "", Input{Reason: "Client paused"})
	f.run(f.employee, hold, access.ErrForbidden)
	p := f.run(f.manager, hold, nil)
	f.run(f.manager, workCommand(f.north, "proposal.decide", p, f.offer.ID, f.decision), access.ErrConflict)
	p = f.do("project.resume", p, "", Input{})
	p = f.do("proposal.decide", p, f.offer.ID, f.decision)
	p = f.do("project.stage", p, "", Input{Stage: "drafting", Reason: "Office only"})
	p = f.do("project.stage", p, "", Input{Stage: "review"})
	p = f.do("project.stage", p, "", Input{Stage: "delivered", Outcome: "approved"})
	p = f.do("project.stage", p, "", Input{Stage: "complete"})
	view := workCommand(f.north, "project.view", Result{ID: p.ID}, "", Input{})
	f.run(f.employee, view, nil)
	f.run(f.manager, view, nil)
	invoice := f.do("invoice.create", p, "", Input{InvoiceNumber: "A1", Amount: "100.00", Recipient: "Taylor"})
	archive := workCommand(f.north, "project.archive", p, "", Input{})
	f.run(f.manager, archive, access.ErrConflict)
	invoice = f.do("invoice.send", invoice, "", Input{IssuedOn: "2025-01-01", DueOn: "2025-01-31"})
	invoice = f.do("payment.record", invoice, "", Input{Amount: "25", Reference: "First", PaidOn: "2025-01-02"})
	f.run(f.manager, archive, access.ErrConflict)
	f.check("SELECT count(*)=2 FROM recent_projects")
	invoice = f.do("payment.record", invoice, "", Input{Amount: "75", Reference: "Last", PaidOn: "2025-01-03"})
	f.exec("ALTER TABLE audit_events ADD CONSTRAINT fail_archive CHECK(action <> 'project.archive') NOT VALID")
	_, err := f.store.Execute(f.ctx, f.manager, archive)
	require.Error(t, err)
	f.exec("ALTER TABLE audit_events DROP CONSTRAINT fail_archive")
	f.check("SELECT archived_at IS NULL AND version=$1 FROM projects", p.Version)
	f.check("SELECT count(*)=2 FROM recent_projects")
	p = f.run(f.manager, archive, nil)
	require.Equal(t, p, f.run(f.manager, archive, nil))
	f.check("SELECT count(*)=0 FROM recent_projects")
	f.run(f.employee, view, access.ErrNotFound)
	f.run(f.manager, workCommand(f.north, "payment.reverse", invoice, f.query("SELECT id::text FROM payments WHERE reference='Last'"), Input{Reason: "Test"}), access.ErrNotFound)
	billing, err := f.store.Billing(f.ctx, f.manager, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Equal(t, "100.00", billing.Performance.Collected)
	require.Equal(t, "0.00", billing.Performance.Outstanding)
	require.Len(t, billing.Invoices, 1)
	require.Len(t, billing.Invoices[0].Payments, 2)
	scope := work.Filter{OfficeID: f.north, Q: f.offer.Number}
	active, err := f.store.Dashboard(f.ctx, f.manager, scope)
	require.NoError(t, err)
	require.Zero(t, active.Total)
	scope.Queue = "archive"
	_, err = f.store.Dashboard(f.ctx, f.employee, scope)
	require.ErrorIs(t, err, access.ErrForbidden)
	archived, err := f.store.Dashboard(f.ctx, f.manager, scope)
	require.NoError(t, err)
	require.Len(t, archived.Rows, 1)
	require.NotNil(t, archived.Rows[0].ArchivedAt)
	require.Equal(t, p.ID, archived.Rows[0].ID)
	scope.OfficeID = f.south
	south, err := f.store.Dashboard(f.ctx, f.outsider, scope)
	require.NoError(t, err)
	require.Empty(t, south.Rows)
	f.run(f.outsider, workCommand(f.south, "project.restore", p, "", Input{Reason: "Wrong office"}), access.ErrNotFound)
	f.run(f.manager, workCommand(f.north, "project.restore", p, "", Input{}), access.ErrInvalid)
	f.exec("SELECT revoke_work_access($1,$2,NULL,$3,true)", f.worker, f.north, uuid.NewString())
	f.run(f.manager, workCommand(f.north, "project.restore", p, "", Input{Reason: "Reopen records"}), access.ErrStale)
	p.Version++
	p = f.do("project.restore", p, "", Input{Reason: "Reopen records"})
	f.run(f.employee, view, access.ErrNotFound)
	f.check("SELECT stage='complete' AND archived_at IS NULL FROM projects")
	f.check("SELECT NOT archived AND reason='Reopen records' FROM project_history WHERE version=$1", p.Version)
	f.check("SELECT count(*)=0 FROM recent_projects")
	f.check("SELECT count(*)=1 FROM proposal_revisions WHERE status='accepted'")
	f.check("SELECT count(*)=max(version) FROM project_history")
	f.run(f.manager, workCommand(f.north, "project.hold", p, "", Input{Reason: "Late"}), access.ErrConflict)
}

func TestHoldDashboardCounts(t *testing.T) {
	f := setupCommands(t)
	p := visitProject(f, f.north, f.manager, f.worker, f.colleague)
	f.exec("INSERT INTO role_grants VALUES($1,$2,'billing')", f.north, f.coordinator)
	f.exec("INSERT INTO project_assignments VALUES($1,$2,$3,'researcher')", f.north, p.ID, f.worker)
	p = f.run(f.employee, workCommand(f.north, "time.create", p, "", Input{Activity: "field", StartedAt: "2024-01-01T08:00:00Z", EndedAt: "2024-01-01T09:00:00Z"}), nil)
	p = f.run(f.second, workCommand(f.north, "time.create", p, "", Input{Activity: "travel", StartedAt: "2024-01-01T08:00:00Z", EndedAt: "2024-01-01T08:30:00Z"}), nil)
	p = f.do("task.create", p, "", Input{Title: "Prepare", AssigneeID: f.worker, DueAt: "2024-01-01T08:00:00Z"})
	p = f.do("task.create", p, "", Input{Title: "Check", AssigneeID: f.colleague, DueAt: "2099-01-01T08:00:00Z"})
	for i, crew := range [][]string{{f.worker}, {f.colleague}, {f.colleague, f.worker}} {
		p = f.do("visit.create", p, "", Input{Title: "Visit", Activity: "field", StaffIDs: crew,
			StartsAt: fmt.Sprintf("2030-01-0%dT08:00:00Z", i+1), EndsAt: fmt.Sprintf("2030-01-0%dT09:00:00Z", i+1)})
	}
	pre, err := f.store.Project(f.ctx, f.manager, f.north, p.ID)
	require.NoError(t, err)
	require.False(t, pre.Job.Held)
	hold := workCommand(f.north, "project.hold", p, "", Input{Reason: "Access unavailable"})
	p = f.run(f.manager, hold, nil)
	require.Equal(t, p, f.run(f.manager, hold, nil))
	f.run(f.manager, workCommand(f.north, "project.stage", p, "", Input{Stage: "field"}), access.ErrConflict)
	f.run(f.manager, workCommand(f.north, "task.create", p, "", Input{Title: "Additional work"}), access.ErrConflict)
	f.run(f.employee, workCommand(f.north, "time.create", p, "", Input{Activity: "travel", StartedAt: "2024-02-01T08:00:00Z", EndedAt: "2024-02-01T08:30:00Z"}), access.ErrConflict)
	invoice := f.do("invoice.create", p, "", Input{InvoiceNumber: "A1", Amount: "100.00", Recipient: "Pat"})
	invoice = f.do("invoice.send", invoice, "", Input{IssuedOn: "2025-01-01", DueOn: "2025-01-31"})
	for _, ref := range []string{"First", "Last"} {
		invoice = f.do("payment.record", invoice, "", Input{Amount: "25", Reference: ref, PaidOn: "2025-01-02"})
	}
	for _, test := range []struct {
		hash            [32]byte
		count, upcoming int
		minutes         int64
	}{{f.manager, 3, 1, 90}, {f.employee, 2, 0, 60}} {
		page, err := f.store.Dashboard(f.ctx, test.hash, work.Filter{OfficeID: f.north, Hold: "yes"})
		require.NoError(t, err)
		require.Equal(t, 1, page.Total)
		require.Equal(t, 1, page.HeldCount)
		require.Equal(t, 1, page.Overdue)
		require.Equal(t, test.upcoming, page.Upcoming)
		require.Equal(t, test.count, page.OpenVisits)
		detail, err := f.store.Project(f.ctx, test.hash, f.north, p.ID)
		require.NoError(t, err)
		require.Len(t, detail.Visits, page.OpenVisits)
		require.Len(t, detail.Tasks, page.Overdue+page.Upcoming)
		require.Equal(t, page.OpenVisits, detail.Job.OpenVisits)
		require.Equal(t, test.minutes, detail.Effort.WorkedMinutes)
		require.Equal(t, test.hash == f.manager, detail.Job.HoldReason != nil)
		for _, v := range detail.Visits {
			require.True(t, v.Held)
		}
	}
	f.check("SELECT collected=50 AND balance=50 FROM invoice_balances WHERE id=$1", invoice.ID)
	f.check("SELECT NOT (change_facts::text LIKE '%Access unavailable%') FROM audit_events WHERE action='project.hold'")
	p = f.do("project.resume", p, "", Input{})
	resumed, err := f.store.Project(f.ctx, f.manager, f.north, p.ID)
	require.NoError(t, err)
	require.False(t, resumed.Job.Held)
	require.Equal(t, pre.Job.Stage, resumed.Job.Stage)
	require.Equal(t, pre.Job.StageEnteredAt, resumed.Job.StageEnteredAt)
	require.Equal(t, pre.History, resumed.History)
	require.Nil(t, resumed.Job.HoldReason)
	for _, v := range resumed.Visits {
		require.False(t, v.Held)
	}
}

func TestArchiveInvoiceRace(t *testing.T) {
	f := setupCommands(t)
	f.exec("INSERT INTO role_grants VALUES($1,$2,'billing')", f.north, f.colleague)
	p := visitProject(f, f.north, f.manager, f.worker)
	p = f.do("project.stage", p, "", Input{Stage: "cancelled", Reason: "Cancelled by owner"})
	archive := workCommand(f.north, "project.archive", p, "", Input{})
	bill := workCommand(f.north, "invoice.create", p, "", Input{InvoiceNumber: "A1", Amount: "100", Recipient: "Pat"})
	start := make(chan struct{})
	closed, invoiced := make(chan error, 1), make(chan error, 1)
	go func() { <-start; _, err := f.store.Execute(f.ctx, f.manager, archive); closed <- err }()
	go func() { <-start; _, err := f.store.Execute(f.ctx, f.second, bill); invoiced <- err }()
	close(start)
	archiveErr, invoiceErr := <-closed, <-invoiced
	if archiveErr == nil {
		require.ErrorIs(t, invoiceErr, access.ErrNotFound)
		f.check("(SELECT archived_at IS NOT NULL FROM projects) AND NOT EXISTS(SELECT FROM invoices)")
	} else {
		require.ErrorIs(t, archiveErr, access.ErrConflict)
		require.NoError(t, invoiceErr)
		f.check("(SELECT archived_at IS NULL FROM projects) AND (SELECT status='draft' FROM invoices)")
	}
}

func TestCancelDuringHold(t *testing.T) {
	f := sentProposal(t)
	p := f.do("project.hold", f.project, "", Input{Reason: "Weather"})
	cancel := workCommand(f.north, "project.stage", p, "", Input{Stage: "cancelled", Reason: "Client withdrew"})
	f.run(f.employee, cancel, access.ErrForbidden)
	result := f.run(f.manager, cancel, nil)
	require.Equal(t, p.Version+1, result.Version)
	require.Equal(t, result, f.run(f.manager, cancel, nil))
	f.check("SELECT stage='cancelled' AND held_at IS NULL AND hold_reason IS NULL FROM projects WHERE id=$1", p.ID)
	f.check("SELECT status='superseded' FROM proposal_revisions WHERE id=$1", f.offer.ID)
	f.check("SELECT held FROM project_history WHERE project_id=$1 AND version=$2", p.ID, p.Version)
	f.check("SELECT NOT held AND stage='cancelled' FROM project_history WHERE project_id=$1 AND version=$2", p.ID, result.Version)
}

func TestCancelTaskDuringHold(t *testing.T) {
	for _, state := range []string{"open", "in_progress"} {
		t.Run(state, func(t *testing.T) {
			f := setupCommands(t)
			p := visitProject(f, f.north, f.manager, f.worker)
			task := Input{Title: "Survey", AssigneeID: f.worker}
			p = f.do("task.create", p, "", task)
			id := f.query("SELECT id::text FROM tasks")
			progress := Input{Status: "in_progress"}
			if state == "in_progress" {
				p = f.do("task.status", p, id, progress)
			}
			cancel := Input{Status: "cancelled"}
			stale := workCommand(f.north, "task.status", p, id, cancel)
			p = f.do("project.hold", p, "", Input{Reason: "Weather"})
			stop := Input{Stage: "cancelled", Reason: "Withdrawn"}
			f.run(f.manager, workCommand(f.north, "project.stage", p, "", stop), access.ErrConflict)
			f.run(f.manager, stale, access.ErrStale)
			f.run(f.manager, workCommand(f.north, "task.status", p, id, progress), access.ErrConflict)
			f.run(f.employee, workCommand(f.north, "task.status", p, id, Input{Status: "done"}), access.ErrConflict)
			f.run(f.manager, workCommand(f.north, "task.edit", p, id, task), access.ErrConflict)
			cmd := workCommand(f.north, "task.status", p, id, cancel)
			f.run(f.employee, cmd, access.ErrForbidden)
			result := f.run(f.manager, cmd, nil)
			require.Equal(t, result, f.run(f.manager, cmd, nil))
			require.Equal(t, p.Version+1, result.Version)
			f.check("SELECT status='cancelled' FROM tasks WHERE id=$1", id)
			f.check("SELECT held AND stage='research' FROM project_history WHERE project_id=$1 AND version=$2", p.ID, result.Version)
			f.run(f.manager, workCommand(f.north, "task.status", result, id, cancel), access.ErrConflict)
			f.do("project.stage", result, "", stop)
			f.check("SELECT stage='cancelled' AND held_at IS NULL FROM projects WHERE id=$1", p.ID)
		})
	}
}
