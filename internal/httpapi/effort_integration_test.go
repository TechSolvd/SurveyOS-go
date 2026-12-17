//go:build integration

package httpapi

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestEffortRuntime(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Coordinator", "coordinator")
	seed("Billing", "billing")
	worker := seed("Crew", "employee")
	cal := loginRuntime(t, pool, "Coordinator")
	ada := loginRuntime(t, pool, "Crew")
	billing := loginRuntime(t, pool, "Billing")
	c := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Client","billingAddress":"Example"}}`, 0, 201)
	p := cal.command(t, "project.create", `{"input":{"name":"Lot","siteAddress":"Example","service":"Boundary","proposal":false,"estimatedPoints":100,"clientId":"`+c.ID+`","assignments":[{"staffId":"`+worker+`","duty":"crew"}]}}`, 0, 201)
	target := `{"id":"` + p.ID + `",`
	field := target + `"input":{"activity":"field","startedAt":"2024-01-01T10:00:00Z","minutes":60,"billable":true,"note":"private"}}`
	ada.command(t, "time.create", field, 0, 428)
	cal.command(t, "time.create", field, p.Version, 403)
	ada.command(t, "time.create", target+`"input":{"activity":"field","startedAt":"2024-01-01T10:00:00Z","minutes":60}}`, p.Version, 400)
	ada.command(t, "time.create", target+`"input":{"activity":"field","startedAt":"2024-01-01T10:00:00Z","minutes":60,"endedAt":"","billable":true}}`, p.Version, 400)
	p = ada.command(t, "time.create", field, p.Version, 200)
	ada.command(t, "time.create", field, p.Version, 409)
	for _, body := range []string{
		`{"activity":"field","startedAt":"2024-01-01T11:00:00Z","endedAt":"2024-01-01T11:30:00Z","billable":false}`,
		`{"activity":"travel","startedAt":"2024-01-01T11:30:00Z","minutes":20,"billable":true}`,
		`{"activity":"field","startedAt":"2024-01-01T11:50:00Z","minutes":15,"billable":true}`,
	} {
		p = ada.command(t, "time.create", target+`"input":`+body+`}`, p.Version, 200)
	}
	path := "/api/v1/projects/" + p.ID + "?officeId=" + office
	var before work.Detail
	ada.get(t, path, 200, &before)
	require.Len(t, before.TimeEntries, 4)
	require.Equal(t, 11, before.TimeEntries[3].EndedAt.UTC().Hour())
	p = ada.command(t, "time.void", target+`"childId":"`+before.TimeEntries[0].ID+`","input":{"reason":"Wrong job"}}`, p.Version, 200)
	cal.command(t, "project.points", target+`"input":{"collectedPoints":-1}}`, p.Version, 422)
	cal.command(t, "project.points", target+`"input":{"collectedPoints":125}}`, p.Version, 200)
	expected := work.EffortTotals{WorkedMinutes: 110, FieldMinutes: 90, TravelMinutes: 20,
		BillableEffort: work.BillableEffort{BillableMinutes: 80, BillableFieldMinutes: 60}, ByActivity: map[string]int64{"field": 90, "travel": 20}}
	var after, summary work.Detail
	ada.get(t, path, 200, &after)
	require.Equal(t, &expected, after.Effort)
	require.NotNil(t, after.TimeEntries[0].VoidedAt)
	require.Equal(t, int32(125), *after.Job.CollectedPoints)
	require.Equal(t, "research", after.Job.Stage)
	cal.get(t, path, 200, &summary)
	require.Equal(t, &expected, summary.Effort)
	require.Empty(t, summary.TimeEntries)
	var d work.Dashboard
	ada.get(t, "/api/v1/dashboard?officeId="+office, 200, &d)
	require.Equal(t, &expected, d.PersonalEffort)
	billing.get(t, path, 403, nil)
	billPath := "/api/v1/billable-effort?officeId=" + office + "&projectId="
	ada.get(t, billPath+p.ID, 403, nil)
	billing.get(t, billPath+uuid.NewString(), 404, nil)
	var result work.BillableEffort
	billing.get(t, billPath+p.ID, 200, &result)
	require.Equal(t, expected.BillableEffort, result)
}
