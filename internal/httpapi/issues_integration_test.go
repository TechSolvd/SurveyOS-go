//go:build integration

package httpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIssueHTTP(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Coordinator", "coordinator")
	worker := seed("Employee", "employee")
	other := seed("Other", "employee")
	cal := loginRuntime(t, pool, "Coordinator")
	ada := loginRuntime(t, pool, "Employee")
	pat := loginRuntime(t, pool, "Other")
	client := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Sensitive Customer","billingAddress":"North Lane"}}`, 0, 201)
	p := cal.command(t, "project.create", `{"input":{"name":"Private project","clientId":"`+client.ID+`","service":"survey","siteAddress":"North Lane","proposal":false,"assignments":[{"staffId":"`+worker+`","duty":"crew"},{"staffId":"`+worker+`","duty":"researcher"}]}}`, 0, 201)
	const path = "/api/v1/issues?officeId=" + office
	const report = `{"input":{"module":"Research","kind":"question","priority":"normal","title":"Where is readiness?","description":"Help with checks","reproduction":"Select research","expected":"Checklist","actual":"Nothing"`
	for _, extra := range []string{`"session":"token"`, `"url":"https://example.invalid"`, `"reportedBy":"other"`, `"attachment":"private"`, `"clientId":"name"`, `"Module":"duplicate"`} {
		ada.command(t, "issue.create", report+","+extra+`}}`, 0, 400)
	}
	linked := report + `,"projectId":"` + p.ID + `"}}`
	pat.command(t, "issue.create", linked, 0, 404)
	ada.command(t, "issue.create", linked, 1, 400)
	issue := ada.command(t, "issue.create", linked, 0, 201)
	pat.command(t, "issue.create", report+`}}`, 0, 201)
	var own IssuePage
	ada.get(t, path, 200, &own)
	require.Equal(t, 1, own.ActiveCount)
	require.Len(t, own.Rows, 1)
	require.Equal(t, worker, own.Rows[0].ReportedBy.String())
	require.Equal(t, "Employee", own.Rows[0].ReporterName)
	require.NotNil(t, own.Rows[0].JobNumber)
	require.Len(t, own.Rows[0].History, 1)
	var all IssuePage
	cal.get(t, path+"&queue=active", 200, &all)
	require.Equal(t, 2, all.Total)
	require.Equal(t, 2, all.ActiveCount)
	var onlyJob IssuePage
	cal.get(t, path+"&projectId="+p.ID, 200, &onlyJob)
	require.Equal(t, 1, onlyJob.ActiveCount)
	require.Equal(t, 1, onlyJob.Total)
	prefix := `{"id":"` + issue.ID + `","input":`
	progress := prefix + `{"status":"in_progress"}}`
	cal.command(t, "issue.status", progress, issue.Version, 409)
	assign := prefix + `{"assigneeId":"` + worker + `"}}`
	ada.command(t, "issue.assign", assign, issue.Version, 403)
	cal.command(t, "issue.assign", assign, 0, 428)
	cal.command(t, "issue.assign", prefix+`{"assigneeId":"`+other+`"}}`, issue.Version, 404)
	issue = cal.command(t, "issue.assign", assign, issue.Version, 200)
	cal.command(t, "issue.status", progress, issue.Version-1, 412)
	issue = cal.command(t, "issue.status", progress, issue.Version, 200)
	cal.command(t, "issue.status", prefix+`{"status":"resolved"}}`, issue.Version, 422)
	issue = cal.command(t, "issue.status", prefix+`{"status":"resolved","resolution":"Use the readiness panel"}}`, issue.Version, 200)
	issue = cal.command(t, "issue.status", prefix+`{"status":"closed"}}`, issue.Version, 200)
	var closed IssuePage
	cal.get(t, path+"&queue=closed", 200, &closed)
	require.Equal(t, 1, closed.Total)
	require.Equal(t, 1, closed.ActiveCount)
	require.Len(t, closed.Rows, 1)
	row := closed.Rows[0]
	require.Equal(t, issue.ID, row.Id.String())
	require.Equal(t, issue.Version, row.Version)
	require.Len(t, row.History, 5)
	require.NotNil(t, row.Resolution)
	require.Equal(t, "Use the readiness panel", *row.Resolution)
	require.Equal(t, row.Resolution, row.History[3].Resolution)
	require.NotNil(t, row.AssigneeName)
	require.Equal(t, "Employee", *row.AssigneeName)
	cal.command(t, "project.assign", `{"id":"`+p.ID+`","input":{"assignments":[]}}`, p.Version, 200)
	var revoked IssuePage
	ada.get(t, path, 200, &revoked)
	require.Empty(t, revoked.Rows)
	require.Zero(t, revoked.Total)
	require.Zero(t, revoked.ActiveCount)
}
