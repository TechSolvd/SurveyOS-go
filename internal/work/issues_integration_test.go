//go:build integration

package work_test

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/stretchr/testify/require"
)

func TestIssueAccessAndReceipts(t *testing.T) {
	f := setupCommands(t)
	p := visitProject(f, f.north, f.manager, f.worker, f.colleague)
	in := Input{ProjectID: p.ID, Title: "Private issue", Description: "Private description", Kind: "data", Priority: "urgent", Module: "Research"}
	create := workCommand(f.north, "issue.create", Result{}, "", in)
	f.run(f.outsider, create, access.ErrForbidden)
	f.run(f.outsider, workCommand(f.south, "issue.create", Result{}, "", in), access.ErrNotFound)
	f.exec("ALTER TABLE issue_changes ADD CONSTRAINT reject_history CHECK (false) NOT VALID")
	_, err := f.store.Execute(f.ctx, f.employee, create)
	require.Error(t, err)
	f.exec("ALTER TABLE issue_changes DROP CONSTRAINT reject_history")
	f.check("NOT EXISTS(SELECT FROM issues) AND NOT EXISTS(SELECT FROM audit_events WHERE action='issue.create') AND NOT EXISTS(SELECT FROM command_receipts WHERE operation='issue.create')")
	report := f.run(f.employee, create, nil)
	require.Equal(t, report, f.run(f.employee, create, nil))
	mismatch := create
	mismatch.Input.Title = "Changed"
	f.run(f.employee, mismatch, access.ErrConflict)
	f.run(f.outsider, workCommand(f.south, "issue.assign", report, "", Input{AssigneeID: f.foreign}), access.ErrNotFound)
	first := f.do("issue.assign", report, "", Input{AssigneeID: f.colleague})
	// Assignment is never a grant to read a coworker's private report.
	page, err := f.store.Issues(f.ctx, f.second, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Empty(t, page.Rows)
	f.exec("DELETE FROM role_grants WHERE staff_id=$1 AND role_code='employee'", f.colleague)
	f.run(f.manager, workCommand(f.north, "issue.status", first, "", Input{Status: "in_progress"}), access.ErrConflict)
	second := f.do("issue.assign", first, "", Input{AssigneeID: f.worker})
	f.check("SELECT change_facts->>'previousAssigneeId'=$1 AND change_facts->>'assigneeId'=$2 FROM audit_events WHERE action='issue.assign' AND target_version=$3", f.colleague, f.worker, second.Version)
	progress := f.do("issue.status", second, "", Input{Status: "in_progress"})
	resolve := workCommand(f.north, "issue.status", progress, "", Input{Status: "resolved", Resolution: "Private explanation"})
	start := make(chan struct{})
	errors := make(chan error, 2)
	for range 2 {
		go func() { <-start; _, err := f.store.Execute(f.ctx, f.manager, resolve); errors <- err }()
	}
	close(start)
	require.NoError(t, <-errors)
	require.NoError(t, <-errors)
	f.check("SELECT count(*)=5 AND bool_and(change_facts::text NOT LIKE '%Private%') FROM audit_events WHERE target_id=$1", report.ID)
	f.check("SELECT count(*)=5 AND max(version)=5 FROM issue_changes WHERE issue_id=$1", report.ID)
	f.check("SELECT change_facts->>'previousStatus'='in_progress' AND change_facts->>'status'='resolved' FROM audit_events WHERE target_id=$1 AND target_version=5", report.ID)
	p = f.do("project.assign", p, "", Input{Assignments: []Assignment{}})
	f.run(f.employee, create, access.ErrNotFound)
	f.do("project.stage", p, "", Input{Stage: "cancelled", Reason: "Test"})
}

func TestIssuePaging(t *testing.T) {
	f := setupCommands(t)
	for range 26 {
		f.run(f.employee, workCommand(f.north, "issue.create", Result{}, "", Input{Title: "Issue", Description: "Description", Kind: "bug", Priority: "high", Module: "Schedule"}), nil)
	}
	filter := work.Filter{OfficeID: f.north, Queue: "active"}
	page, err := f.store.Issues(f.ctx, f.employee, filter)
	require.NoError(t, err)
	require.Len(t, page.Rows, 25)
	require.Equal(t, 26, page.ActiveCount)
	require.NotEmpty(t, page.NextCursor)
	filter.Cursor = page.NextCursor
	next, err := f.store.Issues(f.ctx, f.employee, filter)
	require.NoError(t, err)
	require.Len(t, next.Rows, 1)
	require.Empty(t, next.NextCursor)
	require.Equal(t, 26, next.Total)
	for _, r := range page.Rows {
		require.NotEqual(t, r.ID, next.Rows[0].ID)
	}
	_, err = f.store.Issues(f.ctx, f.second, filter)
	require.ErrorIs(t, err, access.ErrInvalid)
	filter.Queue = "all"
	_, err = f.store.Issues(f.ctx, f.employee, filter)
	require.ErrorIs(t, err, access.ErrInvalid)
}

func TestArchivePreservesIssueTriage(t *testing.T) {
	f := setupCommands(t)
	p := visitProject(f, f.north, f.manager, f.worker)
	in := Input{ProjectID: p.ID, Title: "Data issue", Description: "Check references", Kind: "data", Priority: "normal", Module: "Research"}
	report := f.run(f.employee, workCommand(f.north, "issue.create", Result{}, "", in), nil)
	p = f.do("project.stage", p, "", Input{Stage: "cancelled", Reason: "Withdrawn"})
	p = f.do("project.archive", p, "", Input{})
	filter := work.Filter{OfficeID: f.north, Queue: "active"}
	own, err := f.store.Issues(f.ctx, f.employee, filter)
	require.NoError(t, err)
	require.Empty(t, own.Rows)
	f.run(f.manager, workCommand(f.north, "issue.create", Result{}, "", in), access.ErrNotFound)
	page, err := f.store.Issues(f.ctx, f.manager, filter)
	require.NoError(t, err)
	require.Equal(t, 1, page.ActiveCount)
	require.Len(t, page.Rows, 1)
	require.NotNil(t, page.Rows[0].ArchivedStaffIDs)
	require.Equal(t, []string{f.worker}, *page.Rows[0].ArchivedStaffIDs)
	f.run(f.manager, workCommand(f.north, "issue.assign", report, "", Input{AssigneeID: f.colleague}), access.ErrNotFound)
	report = f.do("issue.assign", report, "", Input{AssigneeID: f.worker})
	report = f.do("issue.status", report, "", Input{Status: "in_progress"})
	report = f.do("issue.status", report, "", Input{Status: "resolved", Resolution: "Checked"})
	f.do("issue.status", report, "", Input{Status: "closed"})
	page, err = f.store.Issues(f.ctx, f.manager, filter)
	require.NoError(t, err)
	require.Zero(t, page.ActiveCount)
	f.do("project.restore", p, "", Input{Reason: "Read history"})
	own, err = f.store.Issues(f.ctx, f.employee, work.Filter{OfficeID: f.north})
	require.NoError(t, err)
	require.Len(t, own.Rows, 1)
	require.Equal(t, "closed", own.Rows[0].Status)
}
