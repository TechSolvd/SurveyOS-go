//go:build integration

package httpapi

import (
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVisitHTTP(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Cal", "coordinator")
	worker := seed("Ada", "employee")
	other := seed("Pat", "employee")
	seed("Admin", "administrator")
	cal, ada, pat := loginRuntime(t, pool, "Cal"), loginRuntime(t, pool, "Ada"), loginRuntime(t, pool, "Pat")
	client := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Fixture","billingAddress":"East Road"}}`, 0, 201)
	project := cal.command(t, "project.create", `{"input":{"name":"Site","clientId":"`+client.ID+`","service":"survey","siteAddress":"East","proposal":false,"assignments":[{"staffId":"`+worker+`","duty":"crew"},{"staffId":"`+other+`","duty":"checker"}]}}`, 0, 201)
	const scope = "?officeId=" + office
	const visits = "/api/v1/visits" + scope
	detail := "/api/v1/projects/" + project.ID + scope
	base := `{"id":"` + project.ID + `",`
	first := base + `"input":{"title":"Boundary","activity":"field","startsAt":"2030-01-01T09:00:00Z","endsAt":"2030-01-01T10:00:00Z","staffIds":["` + worker + `"],"notes":"Private","location":"Lot"}}`
	cal.command(t, "visit.create", first, 0, 428)
	ada.command(t, "visit.create", first, project.Version, 403)
	cal.command(t, "visit.create", strings.Replace(first, "staffIds", "StaffIds", 1), project.Version, 400)
	cal.command(t, "visit.create", strings.Replace(first, worker, uuid.NewString(), 1), project.Version, 404)
	before := project.Version
	project = cal.command(t, "visit.create", first, before, 200)
	cal.command(t, "visit.create", first, before, 412)
	cal.command(t, "visit.create", first, project.Version, 409)
	second := strings.NewReplacer("09:00", "10:00", "10:00", "11:00", "Boundary", "Travel").Replace(first)
	project = cal.command(t, "visit.create", second, project.Version, 200)
	var restricted ProjectDetail
	pat.get(t, detail, 200, &restricted)
	require.Nil(t, restricted.Visits)
	ada.get(t, visits+"&queue=office", 403, nil)
	ada.get(t, visits+"&queue=unstaffed", 403, nil)
	ada.get(t, visits+"&limit=101", 422, nil)
	var page VisitPage
	rangePath := visits + "&from=2030-01-01T09:30:00Z&until=2030-01-01T10:30:00Z&limit=1"
	ada.get(t, rangePath, 200, &page)
	require.Equal(t, 2, page.Total)
	require.Len(t, page.Rows, 1)
	require.Equal(t, "Boundary", page.Rows[0].Title)
	require.Nil(t, page.Rows[0].Notes)
	require.NotNil(t, page.NextCursor)
	cursor := "&cursor=" + url.QueryEscape(*page.NextCursor)
	ada.get(t, visits+cursor, 422, nil)
	var rest VisitPage
	ada.get(t, rangePath+cursor, 200, &rest)
	require.Len(t, rest.Rows, 1)
	require.Equal(t, "Travel", rest.Rows[0].Title)
	require.Nil(t, rest.NextCursor)
	var full VisitPage
	cal.get(t, visits+"&projectId="+project.ID+"&from=2030-01-01T10:00:00Z", 200, &full)
	require.Len(t, full.Rows, 1)
	require.NotNil(t, full.Rows[0].Notes)
	require.Equal(t, "Private", *full.Rows[0].Notes)
	child := base + `"childId":"` + page.Rows[0].Id.String() + `",`
	edit := strings.Replace(first, base, child, 1)
	cal.command(t, "visit.edit", strings.Replace(edit, "10:00:00", "10:10:00", 1), project.Version, 409)
	project = cal.command(t, "visit.edit", strings.Replace(edit, "Boundary", "Stakeout", 1), project.Version, 200)
	project = cal.command(t, "visit.status", child+`"input":{"status":"confirmed"}}`, project.Version, 200)
	admin := loginRuntime(t, pool, "Admin")
	admin.replace(t, worker, uuid.NewString(), `{"roles":[]}`, 200)
	ada.get(t, visits, 401, nil)
	var queue VisitPage
	cal.get(t, visits+"&queue=unstaffed", 200, &queue)
	require.Len(t, queue.Rows, 2)
	require.Equal(t, "planned", queue.Rows[0].Status)
	require.Empty(t, queue.Rows[0].StaffIds)
	var after ProjectDetail
	cal.get(t, detail, 200, &after)
	require.Equal(t, project.Version+1, after.Job.Version)
	require.NotNil(t, after.Visits)
	require.Len(t, *after.Visits, 2)
}
