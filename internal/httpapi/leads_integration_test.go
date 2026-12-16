//go:build integration

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Use the same TLS transport and restricted database role as the employee
// service. The named resource and generic command must share one receipt.
func TestLeadJourney(t *testing.T) {
	owner, runtime := runtimeDatabase(t)
	// Historical offsets with seconds cannot be decoded as RFC3339.
	cfg := runtime.Config()
	cfg.ConnConfig.RuntimeParams["timezone"] = "America/New_York"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	seed := runtimeFixtures(t, owner)
	actor := seed("Cal Test", "coordinator")
	seed("Ada Test", "employee")
	worker := seed("Pat Test", "employee")
	cal := loginRuntime(t, pool, "Cal Test")
	ada := loginRuntime(t, pool, "Ada Test")
	const officeQuery = "?officeId=" + office
	const queue = "/api/v1/leads" + officeQuery
	const home = "/api/v1/dashboard" + officeQuery
	const command = "/api/v1/offices/" + office + "/commands/"
	ada.get(t, queue, 403, nil)
	var mine Dashboard
	ada.get(t, home, 200, &mine)
	if mine.DueLeadCount != nil || mine.LeadReminders != nil {
		t.Fatal("lead reminders disclosed")
	}
	post := func(b *runtimeBrowser, path, body, key, csrf string, v int64, want int) (work.Result, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", b.base)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if v > 0 {
			req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, v))
		}
		var r work.Result
		var out any
		if want < 300 {
			out = &r
		}
		hdr := b.send(t, req, want, out)
		return r, hdr
	}
	body := `{"input":{"prospectName":"First","email":"test@example.invalid","ownerId":"` + worker + `","estimatedFee":"25.40","service":"Topo","priority":"high","nextFollowupAt":"2020-01-02T01:00:00Z"}}`
	post(ada, command+"lead.create", body, uuid.NewString(), ada.token, 0, 403)
	post(cal, command+"lead.create", body, uuid.NewString(), "", 0, 403)
	l := cal.command(t, "lead.create", body, 0, 201)
	id := `{"id":"` + l.ID + `","input":`
	post(cal, command+"lead.archive", id+`{}}`, uuid.NewString(), cal.token, l.Version, 409)
	post(cal, command+"lead.status", id+`{"status":"qualified"}}`, uuid.NewString(), cal.token, l.Version, 409)
	l = cal.command(t, "lead.followup", id+`{"channel":"phone","happenedAt":"1800-01-02T10:00:00Z","outcome":"called","nextFollowupAt":"2020-01-03T10:00:00Z"}}`, l.Version, 200)
	var contacted LeadPage
	cal.get(t, queue, 200, &contacted)
	if contacted.Total != 1 || len(contacted.Rows) != 1 {
		t.Fatal(contacted)
	}
	row := contacted.Rows[0]
	if row.Status != "contacted" || row.OwnerName == nil || *row.OwnerName != "Pat Test" || row.EstimatedFee == nil || *row.EstimatedFee != "25.40" || len(row.Followups) != 1 || !row.Followups[0].HappenedAt.Equal(time.Date(1800, 1, 2, 10, 0, 0, 0, time.UTC)) || row.Followups[0].StaffId.String() != actor || row.Followups[0].NextFollowupAt == nil {
		t.Fatal(row)
	}
	if _, err := owner.Exec(t.Context(), "DELETE FROM role_grants WHERE staff_id=$1 AND role_code='employee'", worker); err != nil {
		t.Fatal(err)
	}
	var revoked LeadPage
	cal.get(t, queue, 200, &revoked)
	if len(revoked.Rows) != 1 || revoked.Rows[0].OwnerId == nil || revoked.Rows[0].OwnerId.String() != worker || revoked.Rows[0].OwnerName != nil {
		t.Fatal("former owner must retain the link without appearing eligible", revoked)
	}
	l = cal.command(t, "lead.status", id+`{"status":"needs_details"}}`, l.Version, 200)
	l = cal.command(t, "lead.edit", id+`{"prospectName":"Corrected","service":"Topo","phone":"555","county":"North","siteAddress":"Lot 1","nextFollowupAt":"2020-01-03T10:00:00Z"}}`, l.Version, 200)
	l = cal.command(t, "lead.status", id+`{"status":"qualified"}}`, l.Version, 200)
	var dash Dashboard
	cal.get(t, home, 200, &dash)
	if dash.DueLeadCount == nil || *dash.DueLeadCount != 1 || dash.LeadReminders == nil || len(*dash.LeadReminders) != 1 || (*dash.LeadReminders)[0].Id.String() != l.ID {
		t.Fatal(dash)
	}
	path := "/api/v1/leads/" + l.ID + "/conversion" + officeQuery
	const input = `{"name":"Job","proposal":true,"kind":"person","clientName":"Pat","billingAddress":"Billing Lane"}`
	const conversion = `{"input":` + input + `}`
	key := uuid.NewString()
	post(cal, path, conversion, key, "", l.Version, 403)
	post(cal, path, conversion, key, cal.token, 0, 428)
	post(cal, path, id+input+"}", key, cal.token, l.Version, 400)
	post(cal, path+"&officeId="+office, conversion, key, cal.token, l.Version, 400)
	post(cal, path+"&officeId=%zz", conversion, key, cal.token, l.Version, 400)
	post(ada, path, conversion, key, ada.token, l.Version, 403)
	p, headers := post(cal, path, conversion, key, cal.token, l.Version, 201)
	loc := "/api/v1/projects/" + p.ID + officeQuery
	if headers.Get("Location") != loc {
		t.Fatal(headers)
	}
	replay, h := post(cal, command+"lead.convert", id+input+"}", key, cal.token, l.Version, 201)
	if replay != p || h.Get("Location") != loc {
		t.Fatal("replay changed conversion")
	}
	post(cal, path, strings.Replace(conversion, "Job", "Other", 1), key, cal.token, l.Version, 409)
	var detail ProjectDetail
	cal.get(t, loc, 200, &detail)
	if detail.Job.LeadId == nil || detail.Job.LeadId.String() != l.ID || detail.Job.Stage != "quote" || !strings.HasPrefix(detail.Job.JobNumber, "P-") || detail.Job.SiteAddress != "Lot 1" {
		t.Fatal(detail)
	}
	// A converted quote uses the same category permissions as a direct project.
	documents := "/api/v1/offices/" + office + "/projects/" + p.ID + "/documents/"
	var history DocumentHistory
	cal.get(t, documents+"proposal", 200, &history)
	if history.Versions == nil || len(history.Versions) != 0 || detail.DocumentVersionCount == nil || *detail.DocumentVersionCount != 0 {
		t.Fatal("expected empty document history on the new quote")
	}
	ada.get(t, documents+"proposal", 403, nil)
	cal.get(t, documents+"billing", 403, nil)
	var terminal LeadPage
	cal.get(t, queue+"&queue=terminal", 200, &terminal)
	if len(terminal.Rows) != 1 {
		t.Fatal(terminal)
	}
	row = terminal.Rows[0]
	if row.OriginalInquiry.ProspectName != "First" || row.ProspectName != "Corrected" || row.ProjectId == nil || row.ProjectId.String() != p.ID || row.NextFollowupAt != nil || len(row.Followups) != 1 {
		t.Fatal(row)
	}
	cal.command(t, "lead.archive", id+"{}}", row.Version, 200)
	var archived LeadPage
	cal.get(t, queue+"&queue=archived", 200, &archived)
	if len(archived.Rows) != 1 || archived.Rows[0].ProjectId == nil || archived.Rows[0].ProjectId.String() != p.ID || archived.Rows[0].ArchivedAt == nil {
		t.Fatal(archived)
	}
	var empty LeadPage
	cal.get(t, queue+"&queue=due", 200, &empty)
	if empty.Total != 0 || empty.Rows == nil || len(empty.Rows) != 0 {
		t.Fatal(empty)
	}
	var check bool
	if err := owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM clients)=1 AND (SELECT count(*) FROM job_allocations)=1 AND
 (SELECT count(*) FROM audit_events WHERE request_id=$1 AND outcome='success' AND action IN ('lead.convert','project.create','client.create'))=3`, headers.Get("X-Request-ID")).Scan(&check); err != nil || !check {
		t.Fatal("conversion side effects", err)
	}
}

func TestLeadQueue(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Co Test", "coordinator")
	b := loginRuntime(t, pool, "Co Test")
	const u = "/api/v1/leads?officeId=" + office
	// The oldest low-priority item must not precede a newer high-priority one.
	// Give the tied normal entries enough rows to force a page boundary.
	_, err := owner.Exec(t.Context(), `INSERT INTO offices(code,name,time_zone) VALUES('S','South','UTC');
 INSERT INTO leads(office_id,original_inquiry,prospect_name,phone,service,priority,next_followup_at,status,archived_at)
 SELECT id,'{"prospectName":"A","service":"B"}',label,'555','Topo',priority,due::timestamptz,status,archived::timestamptz
 FROM offices JOIN (VALUES
 ('N','High late','high','2020-01-03','new',NULL),
 ('N','High early','high','1800-01-02T10:00:00Z','new',NULL),
 ('N','Low early','low','2019-01-01','new',NULL),
 ('N','No reminder','high',NULL,'new',NULL),
 ('N','Not yet','high','2099-01-01','new',NULL),
 ('N','Lost','high',NULL,'lost',NULL),
 ('N','Archived','high',NULL,'lost','2020-01-01'),
 ('S','Foreign','high','2018-01-01','new',NULL)
 ) AS v(office,label,priority,due,status,archived) ON offices.code=v.office;
 INSERT INTO leads(office_id,original_inquiry,prospect_name,phone,service,next_followup_at)
 SELECT id,'{"prospectName":"A","service":"B"}','Normal','555','Topo','2019-01-01' FROM offices,generate_series(1,25) WHERE code='N'`)
	if err != nil {
		t.Fatal(err)
	}
	var first, second LeadPage
	b.get(t, u+"&queue=due", 200, &first)
	if first.Total != 28 || len(first.Rows) != 25 || first.NextCursor == nil || first.Rows[0].ProspectName != "High early" || first.Rows[1].ProspectName != "High late" {
		t.Fatal("unexpected due page", first.Total)
	}
	cursor := "&cursor=" + *first.NextCursor
	b.get(t, u+"&queue=open"+cursor, 422, nil)
	// Simulate the clock advancing past a high-priority reminder.
	if _, err := owner.Exec(t.Context(), `UPDATE leads SET next_followup_at=$1::timestamptz+interval '1 microsecond' WHERE prospect_name='Not yet'`, first.AsOf); err != nil {
		t.Fatal(err)
	}
	b.get(t, u+"&queue=due"+cursor, 200, &second)
	if !second.AsOf.Equal(first.AsOf) {
		t.Fatal("due cutoff changed")
	}
	b.get(t, u+"&queue=due&cursor=0"+*first.NextCursor, 422, nil)
	if second.Total != 28 || len(second.Rows) != 3 || second.NextCursor != nil || second.Rows[2].ProspectName != "Low early" {
		t.Fatal("unexpected second page")
	}
	seen := map[uuid.UUID]bool{}
	for _, l := range append(first.Rows, second.Rows...) {
		if seen[l.Id] || l.NextFollowupAt == nil || l.NextFollowupAt.After(first.AsOf) || l.Status != "new" || l.ProspectName == "Foreign" {
			t.Fatal(l)
		}
		seen[l.Id] = true
	}
	var dash Dashboard
	b.get(t, "/api/v1/dashboard?officeId="+office, 200, &dash)
	if dash.DueLeadCount == nil || *dash.DueLeadCount != 29 || dash.LeadReminders == nil || len(*dash.LeadReminders) != 5 {
		t.Fatal("missing scoped reminders")
	}
	var refreshed LeadPage
	b.get(t, u+"&queue=due", 200, &refreshed)
	if refreshed.Total != 29 || len(refreshed.Rows) < 5 {
		t.Fatal("fresh queue missed newly due lead")
	}
	for i, r := range *dash.LeadReminders {
		if r.Id != refreshed.Rows[i].Id || refreshed.Rows[i].NextFollowupAt == nil || !r.NextFollowupAt.Equal(*refreshed.Rows[i].NextFollowupAt) {
			t.Fatal("inconsistent preview")
		}
	}

	// Removing the page boundary itself must not hide the next tied lead.
	if _, err := owner.Exec(t.Context(), "UPDATE leads SET next_followup_at=NULL WHERE id=$1", first.Rows[24].Id); err != nil {
		t.Fatal(err)
	}
	var after LeadPage
	b.get(t, u+"&queue=due"+cursor, 200, &after)
	if after.Total != 27 || len(after.Rows) != len(second.Rows) {
		t.Fatal("unseen reminder skipped", after.Total, len(after.Rows))
	}
	for i, row := range after.Rows {
		if row.Id != second.Rows[i].Id {
			t.Fatal("continuation shifted")
		}
	}

	// Null reminders follow all timed leads in their priority group.
	if _, err := owner.Exec(t.Context(), "UPDATE leads SET next_followup_at=CASE WHEN prospect_name IN ('High early','High late') THEN next_followup_at END, priority='normal' WHERE status='new'"); err != nil {
		t.Fatal(err)
	}
	var open, rest LeadPage
	b.get(t, u, 200, &open)
	if open.NextCursor == nil || len(open.Rows) != 25 || open.Rows[0].ProspectName != "High early" ||
		open.Rows[1].ProspectName != "High late" || open.Rows[2].NextFollowupAt != nil || open.Rows[24].NextFollowupAt != nil {
		t.Fatal("expected timed reminders followed by undated leads and an open cursor")
	}
	b.get(t, u+"&cursor="+*open.NextCursor, 200, &rest)
	if len(rest.Rows) != 5 || rest.NextCursor != nil || rest.Rows[0].Id.String() <= open.Rows[24].Id.String() {
		t.Fatal("invalid continuation across null dates")
	}
}
