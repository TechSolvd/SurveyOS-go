//go:build integration

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
)

func (b *runtimeBrowser) command(t *testing.T, action, body string, version int64, status int) work.Result {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+"/api/v1/offices/"+office+"/commands/"+action, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", b.base)
	req.Header.Set("X-CSRF-Token", b.token)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	if version > 0 {
		req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, version))
	}
	var result work.Result
	if status >= 400 {
		b.send(t, req, status, &Failure{})
	} else {
		b.send(t, req, status, &result)
	}
	return result
}

func TestRuntimeWorkspace(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Cal Test", "coordinator")
	staff := seed("Ada Test", "employee")
	cal, ada := loginRuntime(t, pool, "Cal Test"), loginRuntime(t, pool, "Ada Test")
	const scope = "?officeId=" + office
	const home = "/api/v1/dashboard" + scope
	ada.get(t, "/api/v1/clients"+scope, 403, nil)
	ada.get(t, home+"&queue=office", 403, nil)
	var workers []Worker
	cal.get(t, "/api/v1/workers"+scope, 200, &workers)
	if len(workers) != 1 || workers[0].StaffId.String() != staff {
		t.Fatal(workers)
	}
	c := cal.command(t, "client.create", `{"input":{"kind":"organization","name":"Fixture","billingAddress":"Test Lane"}}`, 0, 201)
	cal.command(t, "contact.create", `{"id":"`+c.ID+`","input":{"name":"Pat","phone":"555","primary":true}}`, c.Version, 200)
	var clients ClientPage
	cal.get(t, "/api/v1/clients"+scope+"&q=fixture", 200, &clients)
	if len(clients.Rows) != 1 || len(clients.Rows[0].Contacts) != 1 || !clients.Rows[0].Contacts[0].Primary {
		t.Fatal(clients)
	}
	p := cal.command(t, "project.create", `{"input":{"name":"Lot","clientId":"`+c.ID+`","siteAddress":"Test Way","service":"boundary","proposal":true}}`, 0, 201)
	path := "/api/v1/projects/" + p.ID + scope
	ada.get(t, path, 404, nil)
	id := `{"id":"` + p.ID + `",`
	p = cal.command(t, "project.assign", id+`"input":{"assignments":[{"staffId":"`+staff+`","duty":"crew"}]}}`, p.Version, 200)
	p = cal.command(t, "task.create", id+`"input":{"title":"Visit","assigneeId":"`+staff+`","dueAt":"2020-01-01T10:00:00Z"}}`, p.Version, 200)
	var detail ProjectDetail
	if ada.get(t, path, 200, &detail).Get("ETag") == "" {
		t.Fatal("missing project validator")
	}
	if len(detail.Tasks) != 1 || len(detail.History) != 1 || len(detail.Assignments) != 1 || !strings.HasPrefix(detail.Job.JobNumber, "P-") {
		t.Fatal(detail)
	}
	ada.command(t, "project.view", id+`"input":{}}`, 0, 200)
	var page Dashboard
	ada.get(t, home+"&stage=quote&duty=crew&due=overdue&hold=no&q=lot", 200, &page)
	if page.Total != 1 || len(page.Rows) != 1 || page.Overdue == nil || *page.Overdue != 1 || page.Recent == nil || len(*page.Recent) != 1 {
		t.Fatal(page)
	}
	p = ada.command(t, "task.status", id+`"childId":"`+detail.Tasks[0].Id.String()+`","input":{"status":"done"}}`, p.Version, 200)
	p = cal.command(t, "project.assign", id+`"input":{"assignments":[]}}`, p.Version, 200)
	ada.get(t, path, 404, nil)
	var empty Dashboard
	ada.get(t, home, 200, &empty)
	if empty.Rows == nil || empty.Total != 0 || empty.Recent == nil || len(*empty.Recent) != 0 {
		t.Fatal(empty)
	}
	_, err := owner.Exec(t.Context(), `INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
 SELECT $1,$2,allocate_job_number(false),'Lot','boundary','Test Way' FROM generate_series(1,150)`, office, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var large Dashboard
	cal.get(t, home+"&limit=100", 200, &large)
	if len(large.Rows) != 100 {
		t.Fatal(len(large.Rows))
	}
	cal.get(t, home+"&limit=101", 422, nil)
	seen := map[uuid.UUID]bool{}
	next := home
	for {
		var jobs Dashboard
		cal.get(t, next, 200, &jobs)
		if jobs.Total != 151 || len(jobs.Rows) > 25 {
			t.Fatal(jobs.Total)
		}
		for _, job := range jobs.Rows {
			if seen[job.Id] {
				t.Fatal("duplicate job")
			}
			seen[job.Id] = true
		}
		if jobs.NextCursor == nil {
			break
		}
		next = home + "&cursor=" + *jobs.NextCursor
		if len(seen) == 25 {
			cal.get(t, next+"&stage=quote", 422, nil)
		}
	}
	cal.command(t, "project.assign", id+`"input":{"assignments":[{"staffId":"`+staff+`","duty":"crew"}]}}`, p.Version, 200)
	seed("Dee Test", "administrator")
	admin := loginRuntime(t, pool, "Dee Test")
	admin.replace(t, staff, uuid.NewString(), `{"roles":[]}`, 200)
	var after ProjectDetail
	cal.get(t, path, 200, &after)
	var complete bool
	if err := owner.QueryRow(t.Context(), `SELECT count(*)=max(p.version) AND bool_and(a.target_version=h.version AND a.target_id=p.id)
 FROM projects p JOIN project_history h ON h.project_id=p.id JOIN audit_events a ON a.id=h.event_id WHERE p.id=$1`, p.ID).Scan(&complete); err != nil || !complete {
		t.Fatal("missing version history", err)
	}
	if len(after.History) != 1 || len(after.Assignments) != 0 {
		t.Fatal(after)
	}
	if len(seen) != 151 {
		t.Fatal(len(seen))
	}
}
