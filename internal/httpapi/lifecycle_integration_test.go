//go:build integration

package httpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProjectLifecycleHTTP(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Coordinator", "coordinator")
	worker := seed("Crew", "employee")
	cal, ada := loginRuntime(t, pool, "Coordinator"), loginRuntime(t, pool, "Crew")
	client := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Taylor","billingAddress":"North Lane"}}`, 0, 201)
	p := cal.command(t, "project.create", `{"input":{"name":"Corner","clientId":"`+client.ID+`","service":"survey","siteAddress":"North Lane","proposal":false,"assignments":[{"staffId":"`+worker+`","duty":"crew"}]}}`, 0, 201)
	const scope = "?officeId=" + office
	const home = "/api/v1/dashboard" + scope
	const archive = home + "&queue=archive&q=corner"
	detail := "/api/v1/projects/" + p.ID + scope
	target := `{"id":"` + p.ID + `","input":`
	empty := target + `{}}`
	reason := target + `{"reason":"Weather"}}`
	cal.command(t, "project.hold", empty, p.Version, 400)
	cal.command(t, "project.hold", reason, 0, 428)
	ada.command(t, "project.hold", reason, p.Version, 403)
	p = cal.command(t, "project.hold", reason, p.Version, 200)
	var held Dashboard
	cal.get(t, home+"&hold=yes", 200, &held)
	require.NotNil(t, held.HeldCount)
	require.Equal(t, 1, *held.HeldCount)
	require.Len(t, held.Rows, 1)
	require.NotNil(t, held.Rows[0].HoldReason)
	require.Equal(t, "Weather", *held.Rows[0].HoldReason)
	p = cal.command(t, "project.resume", empty, p.Version, 200)
	cal.command(t, "project.archive", empty, p.Version, 409)
	p = cal.command(t, "project.stage", target+`{"stage":"cancelled","reason":"Requested"}}`, p.Version, 200)
	ada.command(t, "project.view", empty, 0, 200)
	p = cal.command(t, "project.archive", empty, p.Version, 200)
	ada.get(t, archive, 403, nil)
	ada.get(t, detail, 404, nil)
	cal.get(t, detail, 404, nil)
	cal.command(t, "task.create", target+`{"title":"Late"}}`, p.Version, 404)
	var page Dashboard
	cal.get(t, archive, 200, &page)
	require.Len(t, page.Rows, 1)
	require.Equal(t, p.ID, page.Rows[0].Id.String())
	require.NotNil(t, page.Rows[0].ArchivedAt)
	ada.command(t, "project.restore", reason, p.Version, 403)
	cal.command(t, "project.restore", empty, p.Version, 400)
	p = cal.command(t, "project.restore", reason, p.Version, 200)
	var restored ProjectDetail
	ada.get(t, detail, 200, &restored)
	require.Equal(t, "cancelled", restored.Job.Stage)
	require.Equal(t, p.Version, restored.Job.Version)
	require.Nil(t, restored.Job.ArchivedAt)
	var dashboard Dashboard
	ada.get(t, home, 200, &dashboard)
	require.NotNil(t, dashboard.Recent)
	require.Empty(t, *dashboard.Recent)
	cal.command(t, "task.create", target+`{"title":"Late"}}`, p.Version, 409)
}
