//go:build integration

package httpapi

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/stretchr/testify/require"
)

func TestProductionRuntime(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Cal", "coordinator")
	worker := seed("Ada", "employee")
	other := seed("Not assigned", "employee")
	cal, ada := loginRuntime(t, pool, "Cal"), loginRuntime(t, pool, "Ada")
	c := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Client","billingAddress":"Test"}}`, 0, 201)
	p := cal.command(t, "project.create", `{"input":{"name":"Lot","siteAddress":"Lane","service":"Boundary","proposal":false,"clientId":"`+c.ID+`","assignments":[{"staffId":"`+worker+`","duty":"checker"}]}}`, 0, 201)
	path := "/api/v1/projects/" + p.ID + "?officeId=" + office
	read := func() *production.Summary {
		t.Helper()
		var d work.Detail
		ada.get(t, path, 200, &d)
		require.NotNil(t, d.Production)
		return d.Production
	}
	envelope := func(raw string) string { return `{"id":"` + p.ID + `","input":{"record":` + raw + `}}` }
	apply := func(raw string, status int) {
		t.Helper()
		result := cal.command(t, "project.production", envelope(raw), p.Version, status)
		if status == 200 {
			require.Equal(t, p.Version+1, result.Version)
			p = result
		}
	}
	research := `{"recordType":"research","topic":"Deeds","status":"complete","source":"Register","checkedById":"` + worker + `"}`
	require.Nil(t, read().Readiness)
	ada.command(t, "project.production", envelope(research), p.Version, 403)
	apply(`{"recordType":"research","topic":"Deeds","status":"complete","source":"Register","checkedById":"`+other+`"}`, 404)
	apply(`{"recordType":"research","topic":"QA","status":"not_applicable"}`, 200)
	require.Nil(t, read().Readiness)
	apply(`{"recordType":"research","topic":"Deeds","status":"in_progress"}`, 200)
	apply(research, 200)
	apply(`{"recordType":"research","topic":"Plats","status":"needs_review"}`, 200)
	result := read()
	require.Len(t, result.Records, 3)
	require.Equal(t, "50", *result.Readiness)
	apply(`{"recordType":"limits","lotSqft":"10000","allowedPercent":"20","source":"Plan"}`, 200)
	apply(`{"recordType":"surface","category":"Roof","description":"Building","areaSqft":"1500","included":true}`, 200)
	apply(`{"recordType":"surface","category":"Paving","description":"Path","areaSqft":"600","included":true}`, 200)
	apply(`{"recordType":"surface","category":"Paving","description":"Patio","areaSqft":"100","included":false}`, 200)
	result = read()
	require.Equal(t, &production.AreaTotals{LotSqft: "10000", Allowance: "2000", UsedSqft: "2100", RemainingSqft: "-100", UsagePercent: "105", LotPercent: "21"}, result.Area)
	apply(`{"recordType":"limits","lotSqft":"10000","allowedSqft":"0","source":"Plan"}`, 200)
	require.Empty(t, read().Area.UsagePercent)
	apply(`{"recordType":"limits","lotSqft":"10000","source":"Plan"}`, 200)
	require.Empty(t, read().Area.RemainingSqft)
	apply(`{"recordType":"limits","lotSqft":"10000","allowedSqft":"0","allowedPercent":"15","source":"Plan"}`, 422)
	apply(`{"recordType":"note","kind":"Plat","position":2,"body":"Second"}`, 200)
	apply(`{"recordType":"note","kind":"Plat","position":1,"body":"First"}`, 200)
	apply(`{"recordType":"legend","code":"A","label":"Corner"}`, 200)
	var notes []string
	for _, r := range read().Records {
		if r.RecordType == "note" {
			notes = append(notes, r.Body)
		}
		if r.Description == "Patio" {
			apply(`{"recordType":"include","surfaceId":"`+r.ID+`","included":true}`, 200)
		}
	}
	require.Equal(t, []string{"First", "Second"}, notes)
	require.Equal(t, "2200", read().Area.UsedSqft)
}
