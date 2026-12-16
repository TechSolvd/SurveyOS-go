//go:build integration

package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The owner provisions synthetic identities, offices and local storage only.
// Every workflow, including revocation, goes through the restricted TLS server.
func TestEmployeeReleaseJourney(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("North desk", "coordinator")
	worker := seed("Survey crew", "employee")
	southDesk := seed("South desk", "employee")
	seed("Accounts", "billing")
	seed("Personnel", "administrator")
	seed("Review", "auditor")
	t.Setenv("SURVEYOS_STORAGE_ROOT", t.TempDir())
	_, err := owner.Exec(t.Context(), "INSERT INTO storage_backends(id,name,kind,bucket,enabled,is_primary) VALUES(gen_random_uuid(),'Release','local','private',true,true)")
	require.NoError(t, err)
	north := loginRuntime(t, pool, "North desk")
	south := loginRuntime(t, pool, "South desk")
	crew := loginRuntime(t, pool, "Survey crew")
	accounts := loginRuntime(t, pool, "Accounts")
	admin := loginRuntime(t, pool, "Personnel")
	audit := loginRuntime(t, pool, "Review")

	// Add a second membership to two existing sessions. A coordinator in
	// South must still be an unassigned employee when working in North.
	southID := uuid.NewString()
	_, err = owner.Exec(t.Context(), `WITH o AS (INSERT INTO offices(id,code,name,time_zone)
 VALUES($1,'S','South','UTC') RETURNING id), members AS
 (INSERT INTO memberships(office_id,staff_id)
 SELECT o.id,s.id FROM o CROSS JOIN staff s WHERE s.id IN ($2,$3)
 RETURNING office_id,staff_id)
 INSERT INTO role_grants SELECT office_id,staff_id,CASE WHEN staff_id=$2 THEN 'employee' ELSE 'coordinator' END FROM members`, southID, worker, southDesk)
	require.NoError(t, err)
	var me Employee
	crew.get(t, "/api/v1/me", 200, &me)
	require.Len(t, me.Offices, 2)
	client := releaseCreate(t, south, southID, "client.create", `{"input":{"name":"South client","kind":"person","billingAddress":"South Road"}}`, uuid.NewString(), 201)
	direct := releaseCreate(t, south, southID, "project.create", `{"input":{"name":"South job","service":"Boundary","proposal":false,"siteAddress":"South Road","clientId":"`+client.ID+`","assignments":[{"staffId":"`+worker+`","duty":"crew"}]}}`, uuid.NewString(), 201)
	southPath := "/api/v1/projects/" + direct.ID + "?officeId=" + southID
	var active work.Detail
	crew.get(t, southPath, 200, &active)
	require.Equal(t, "research", active.Job.Stage)
	require.Regexp(t, `^[0-9]{6}$`, active.Job.JobNumber)
	north.get(t, southPath, 403, nil)
	crew.get(t, "/api/v1/projects/"+direct.ID+"?officeId="+office, 404, nil)

	// Convert a lead, preserve its quote number, and bind only scanned evidence.
	lead := north.command(t, "lead.create", `{"input":{"prospectName":"North client","service":"Survey","phone":"555","siteAddress":"North Road"}}`, 0, 201)
	leadBody := `{"id":"` + lead.ID + `","input":`
	lead = north.command(t, "lead.status", leadBody+`{"status":"qualified"}}`, lead.Version, 200)
	project := north.command(t, "lead.convert", leadBody+`{"name":"North job","proposal":true,"kind":"person","clientName":"North client","billingAddress":"North Road"}}`, lead.Version, 201)
	const scope = "?officeId=" + office
	path := "/api/v1/projects/" + project.ID + scope
	crew.get(t, path, 404, nil)
	south.get(t, path, 404, nil)
	target := `{"id":"` + project.ID + `",`
	apply := func(actor *runtimeBrowser, action, child, input string) {
		t.Helper()
		body := target
		if child != "" {
			body += `"childId":"` + child + `",`
		}
		result := actor.command(t, action, body+`"input":`+input+`}`, project.Version, 200)
		require.Equal(t, project.ID, result.ID)
		require.Equal(t, project.Version+1, result.Version)
		project = result
	}
	detail := func(actor *runtimeBrowser) work.Detail {
		t.Helper()
		var d work.Detail
		actor.get(t, path, 200, &d)
		require.Equal(t, project.Version, d.Job.Version)
		return d
	}
	apply(north, "project.assign", "", `{"assignments":[{"staffId":"`+worker+`","duty":"crew"}]}`)
	apply(north, "proposal.draft", "", `{"terms":{"recipient":"North client","scope":"Boundary","deliverables":"Plat","timeline":"One week","fee":"500.00","deposit":"0","validUntil":"2099-12-31"}}`)
	quote := detail(north)
	require.Len(t, quote.Proposals, 1)
	require.Regexp(t, `^P-[0-9]{6}$`, quote.Job.JobNumber)
	revision := quote.Proposals[0].ID
	apply(north, "proposal.send", revision, `{}`)
	sent := detail(north).Proposals[0].SentAt
	require.NotNil(t, sent)
	evidence, bytes := uploadProposalEvidence(t, north, project)
	project.Version = evidence.Version
	decision := `{"outcome":"accepted","decisionMaker":"North client","decidedAt":"` + sent.UTC().Format(time.RFC3339Nano) + `","evidenceVersionId":"` + evidence.Id + `"}`
	north.command(t, "proposal.decide", target+`"childId":"`+revision+`","input":`+decision+`}`, project.Version, 409)
	cleanScan(t, documentScanner(t, owner), bytes)
	apply(north, "proposal.decide", revision, decision)
	accepted := detail(crew)
	require.Empty(t, accepted.Proposals)
	require.Equal(t, "research", accepted.Job.Stage)
	require.Equal(t, strings.TrimPrefix(quote.Job.JobNumber, "P-"), accepted.Job.JobNumber)
	require.NotEqual(t, active.Job.JobNumber, accepted.Job.JobNumber)
	crew.get(t, "/api/v1/offices/"+office+"/projects/"+project.ID+"/documents/proposal", 403, nil)

	// One project version covers field scheduling, actual effort and manual QA.
	apply(north, "project.stage", "", `{"stage":"field"}`)
	apply(north, "visit.create", "", `{"title":"Locate corners","activity":"field","startsAt":"2024-01-02T09:00:00Z","endsAt":"2024-01-02T10:00:00Z","staffIds":["`+worker+`"],"notes":"Coordinator only"}`)
	field := detail(crew)
	require.Len(t, field.Visits, 1)
	require.Nil(t, field.Visits[0].Notes)
	apply(north, "visit.status", field.Visits[0].ID, `{"status":"confirmed"}`)
	apply(north, "visit.status", field.Visits[0].ID, `{"status":"completed"}`)
	apply(crew, "time.create", "", `{"activity":"field","startedAt":"2024-01-02T09:00:00Z","minutes":45,"billable":true}`)
	apply(north, "project.production", "", `{"record":{"recordType":"research","topic":"Corners","source":"Field book","status":"complete","checkedById":"`+worker+`"}}`)
	summary := detail(crew)
	require.NotNil(t, summary.Production)
	require.NotNil(t, summary.Production.Readiness)
	require.Equal(t, "100", *summary.Production.Readiness)
	var effort work.BillableEffort
	accounts.get(t, "/api/v1/billable-effort"+scope+"&projectId="+project.ID, 200, &effort)
	require.EqualValues(t, 45, effort.BillableFieldMinutes)
	crew.get(t, "/api/v1/billing"+scope, 403, nil)
	issueBody := `{"input":{"kind":"question","module":"Field","priority":"normal","title":"Confirm bearing","description":"Review field book","projectId":"` + project.ID + `"}}`
	key := uuid.NewString()
	issue := releaseCreate(t, crew, office, "issue.create", issueBody, key, 201)
	issueTarget := `{"id":"` + issue.ID + `","input":`
	issue = north.command(t, "issue.assign", issueTarget+`{"assigneeId":"`+worker+`"}}`, issue.Version, 200)
	issue = north.command(t, "issue.status", issueTarget+`{"status":"in_progress"}}`, issue.Version, 200)
	north.command(t, "issue.status", issueTarget+`{"status":"resolved","resolution":"Field book verified"}}`, issue.Version, 200)
	var issues work.IssuePage
	crew.get(t, "/api/v1/issues"+scope+"&queue=closed", 200, &issues)
	require.Len(t, issues.Rows, 1)
	require.Len(t, issues.Rows[0].History, 4)

	// A sent, unpaid invoice blocks archive until reconciliation.
	apply(north, "project.hold", "", `{"reason":"Weather"}`)
	apply(north, "project.resume", "", `{}`)
	apply(north, "project.stage", "", `{"stage":"drafting"}`)
	apply(north, "project.stage", "", `{"stage":"review"}`)
	apply(north, "project.stage", "", `{"stage":"delivered","outcome":"approved"}`)
	apply(north, "project.stage", "", `{"stage":"complete"}`)
	invoice := accounts.command(t, "invoice.create", target+`"input":{"invoiceNumber":"N-1","recipient":"North client","amount":"500.00"}}`, project.Version, 201)
	invoiceTarget := `{"id":"` + invoice.ID + `","input":`
	invoice = accounts.command(t, "invoice.send", invoiceTarget+`{"issuedOn":"2024-01-03","dueOn":"2024-02-03"}}`, invoice.Version, 200)
	north.command(t, "project.archive", target+`"input":{}}`, project.Version, 409)
	accounts.command(t, "payment.record", invoiceTarget+`{"reference":"R1","paidOn":"2024-01-04","amount":"500.00"}}`, invoice.Version, 201)
	totals := accounts.billing(t).Performance
	require.Equal(t, "500.00", totals.Contracted)
	require.Equal(t, totals.Contracted, totals.Collected)
	require.Equal(t, "0.00", totals.Outstanding)
	apply(north, "project.archive", "", `{}`)
	crew.get(t, path, 404, nil)
	apply(north, "project.restore", "", `{"reason":"Check historical records"}`)
	require.Equal(t, "complete", detail(crew).Job.Stage)
	crew.command(t, "project.view", target+`"input":{}}`, 0, 200)

	// Re-login after each personnel change. Removing North must expire the
	// current session but never remove South's assignment. Regranting office
	// membership alone cannot recover the project, recents or old receipts.
	admin.replace(t, worker, uuid.NewString(), `{"roles":[]}`, 200)
	crew.get(t, path, 401, nil)
	crew.get(t, southPath, 401, nil)
	releaseLogin(t, crew, 1)
	crew.get(t, southPath, 200, nil)
	crew.get(t, path, 403, nil)
	releaseReinstate(t, admin, worker)
	crew.get(t, "/api/v1/me", 401, nil)
	releaseLogin(t, crew, 2)
	crew.get(t, path, 404, nil)
	crew.get(t, southPath, 200, nil)
	releaseCreate(t, crew, office, "issue.create", issueBody, key, 404)
	var home work.Dashboard
	crew.get(t, "/api/v1/dashboard"+scope, 200, &home)
	require.Empty(t, home.Recent)
	require.Empty(t, home.Rows)
	var hidden work.IssuePage
	crew.get(t, "/api/v1/issues"+scope, 200, &hidden)
	require.Zero(t, hidden.Total)

	// The strict response decoder also rejects raw audit facts or identities.
	audit.get(t, "/api/v1/audit?officeId="+southID, 403, nil)
	var events []AuditEvent
	audit.get(t, "/api/v1/audit"+scope, 200, &events)
	successes := map[string]int{}
	for _, event := range events {
		if event.Outcome == "success" {
			successes[event.Action]++
		}
	}
	require.Equal(t, 2, successes["grants.replace"])
	require.Equal(t, 1, successes["payment.record"])
	require.Equal(t, 1, successes["project.archive"])
	require.Equal(t, 1, successes["project.restore"])
}

func releaseCreate(t *testing.T, b *runtimeBrowser, officeID, action, body, key string, status int) work.Result {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+"/api/v1/offices/"+officeID+"/commands/"+action, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Origin", b.base)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("X-CSRF-Token", b.token)
	var result work.Result
	if status == 201 {
		b.send(t, req, status, &result)
	} else {
		b.send(t, req, status, &Failure{})
	}
	return result
}

func releaseLogin(t *testing.T, b *runtimeBrowser, offices int) {
	t.Helper()
	login := b.get(t, "/auth/login", 302, nil)
	target, err := url.Parse(login.Get("Location"))
	require.NoError(t, err)
	b.get(t, "/auth/callback?code=ok&state="+url.QueryEscape(target.Query().Get("state")), 303, nil)
	var me Employee
	b.get(t, "/api/v1/me", 200, &me)
	require.Len(t, me.Offices, offices)
	require.Equal(t, "Survey crew", me.DisplayName)
	require.NotEmpty(t, me.CsrfToken)
	b.token = me.CsrfToken
}

func releaseReinstate(t *testing.T, b *runtimeBrowser, worker string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, b.base+"/api/v1/offices/"+office+"/members/"+worker+"/roles", strings.NewReader(`{"roles":["employee"]}`))
	require.NoError(t, err)
	req.Header.Set("Origin", b.base)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("X-CSRF-Token", b.token)
	req.Header.Set("If-Match", `"2"`)
	var result RoleResult
	b.send(t, req, 200, &result)
	require.EqualValues(t, 3, result.Version)
}
