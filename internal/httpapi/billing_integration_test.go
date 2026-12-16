//go:build integration

package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const billingPath = "/api/v1/billing?officeId=" + office

func billingFixture(t *testing.T) (*pgxpool.Pool, *runtimeBrowser, *runtimeBrowser, work.Result) {
	t.Helper()
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	seed("Cal", "coordinator")
	seed("Blair", "billing")
	cal := loginRuntime(t, pool, "Cal")
	blair := loginRuntime(t, pool, "Blair")
	client := cal.command(t, "client.create", `{"input":{"kind":"organization","name":"Test Billing","billingAddress":"Test Lane"}}`, 0, 201)
	project := cal.command(t, "project.create", `{"input":{"clientId":"`+client.ID+`","proposal":false,"service":"Boundary","siteAddress":"Site","name":"Survey"}}`, 0, 201)
	return owner, cal, blair, project
}

func (b *runtimeBrowser) billing(t *testing.T) billing.Overview {
	t.Helper()
	var overview billing.Overview
	b.get(t, billingPath, 200, &overview)
	return overview
}

func TestBillingLedger(t *testing.T) {
	owner, cal, b, job := billingFixture(t)
	cal.get(t, billingPath, 403, nil)
	b.get(t, billingPath+"&officeId="+office, 400, nil)
	b.get(t, "/api/v1/billing?officeId="+uuid.NewString(), 403, nil)
	b.get(t, "/api/v1/dashboard?officeId="+office, 403, nil)
	draft := `{"id":"` + job.ID + `","input":{"invoiceNumber":"bill-1","recipient":"Client","amount":"500.00"}}`
	cal.command(t, "invoice.create", draft, job.Version, 403)
	b.command(t, "invoice.create", draft, 0, 428)
	b.command(t, "invoice.create", strings.Replace(draft, "500.00", "500.001", 1), job.Version, 422)
	b.command(t, "invoice.create", strings.Replace(draft, `"amount"`, `"recordedBy":"actor","amount"`, 1), job.Version, 400)
	invoice := b.command(t, "invoice.create", draft, job.Version, 201)
	b.command(t, "invoice.create", strings.Replace(draft, "bill-1", "BILL-1", 1), job.Version, 409)
	voided := b.command(t, "invoice.create", strings.Replace(draft, "bill-1", "bill-2", 1), job.Version, 201)
	b.command(t, "invoice.void", `{"id":"`+voided.ID+`","input":{"reason":"Duplicate"}}`, voided.Version, 200)
	b.command(t, "invoice.create", strings.NewReplacer("bill-1", "bill-3", "500.00", "600").Replace(draft), job.Version, 201)
	overview := b.billing(t)
	require.Len(t, overview.Jobs, 1)
	require.Equal(t, "Test Lane", overview.Jobs[0].BillingAddress)
	require.Len(t, overview.Invoices, 3)
	require.Equal(t, "BILL-1", overview.Invoices[0].InvoiceNumber)
	require.Equal(t, "0.00", overview.Performance.Issued)
	require.Zero(t, overview.Performance.Decided)
	prefix := `{"id":"` + invoice.ID + `",`
	pay := prefix + `"input":{"amount":"200","reference":"A","paidOn":"2022-02-20"}}`
	send := prefix + `"input":{"issuedOn":"2022-02-01","dueOn":"2022-02-10"}}`
	cancel := prefix + `"input":{"reason":"Incorrect total"}}`
	b.command(t, "payment.record", pay, invoice.Version, 409)
	b.command(t, "invoice.send", strings.Replace(send, "2022-02-01", "2022-02-11", 1), invoice.Version, 422)
	invoice = b.command(t, "invoice.send", send, invoice.Version, 200)
	b.command(t, "invoice.send", send, invoice.Version, 409)
	_, err := owner.Exec(t.Context(), `UPDATE invoices SET amount=1 WHERE id=$1`, invoice.ID)
	require.Error(t, err)
	invoice = b.command(t, "payment.record", pay, invoice.Version, 201)
	b.command(t, "payment.record", pay, invoice.Version, 409)
	b.command(t, "invoice.void", cancel, invoice.Version, 409)
	overview = b.billing(t)
	require.Equal(t, "500.00", overview.Performance.Issued)
	require.Equal(t, "200.00", overview.Performance.Collected)
	require.Equal(t, "300.00", overview.Performance.Outstanding)
	require.Equal(t, "partial", overview.Invoices[0].PaymentStatus)
	require.True(t, overview.Invoices[0].Overdue)
	require.Equal(t, "300.00", overview.Invoices[0].Balance)
	final := prefix + `"input":{"amount":"300","reference":"B","paidOn":"2022-02-21"}}`
	b.command(t, "payment.record", strings.Replace(final, `"300"`, `"300.01"`, 1), invoice.Version, 409)
	invoice = b.command(t, "payment.record", final, invoice.Version, 201)
	paid := b.billing(t).Invoices[0]
	require.Equal(t, "paid", paid.PaymentStatus)
	require.False(t, paid.Overdue)
	require.Equal(t, "0.00", paid.Balance)
	require.Len(t, paid.Payments, 2)
	reverse := func(id string) string { return prefix + `"childId":"` + id + `","input":{"reason":"Returned"}}` }
	invoice = b.command(t, "payment.reverse", reverse(paid.Payments[1].ID), invoice.Version, 200)
	b.command(t, "payment.reverse", reverse(paid.Payments[1].ID), invoice.Version, 409)
	restored := b.billing(t).Invoices[0]
	require.True(t, restored.Overdue)
	require.Equal(t, "300.00", restored.Balance)
	require.NotNil(t, restored.Payments[1].ReversedAt)
	require.Equal(t, "Returned", *restored.Payments[1].ReversalReason)
	invoice = b.command(t, "payment.reverse", reverse(paid.Payments[0].ID), invoice.Version, 200)
	b.command(t, "invoice.void", cancel, invoice.Version, 200)
	overview = b.billing(t)
	require.Equal(t, "0.00", overview.Performance.Issued)
	require.Equal(t, "0.00", overview.Performance.Outstanding)
	require.Equal(t, "0.00", overview.Performance.Collected)
	require.Equal(t, "void", overview.Invoices[0].Status)
}

func TestConcurrentBillingReceipts(t *testing.T) {
	owner, _, b, job := billingFixture(t)
	invoice := b.command(t, "invoice.create", `{"id":"`+job.ID+`","input":{"invoiceNumber":"AB","recipient":"Client","amount":"500.00"}}`, job.Version, 201)
	invoice = b.command(t, "invoice.send", `{"id":"`+invoice.ID+`","input":{"issuedOn":"2022-02-01","dueOn":"2022-02-10"}}`, invoice.Version, 200)
	request := func(reference, key string) *http.Request {
		body := `{"id":"` + invoice.ID + `","input":{"amount":"300","reference":"` + reference + `","paidOn":"2022-02-20"}}`
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+"/api/v1/offices/"+office+"/commands/payment.record", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", b.base)
		req.Header.Set("X-CSRF-Token", b.token)
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, invoice.Version))
		return req
	}
	start := make(chan struct{})
	result := make(chan int, 2)
	keys := map[string]string{"A": uuid.NewString(), "B": uuid.NewString()}
	for ref, key := range keys {
		req := request(ref, key)
		go func() {
			<-start
			response, err := b.client.Do(req)
			if err != nil {
				result <- 0
				return
			}
			response.Body.Close()
			result <- response.StatusCode
		}()
	}
	close(start)
	require.ElementsMatch(t, []int{201, 412}, []int{<-result, <-result})
	current := b.billing(t).Invoices[0]
	require.Equal(t, "200.00", current.Balance)
	require.Len(t, current.Payments, 1)
	ref := current.Payments[0].Reference
	var replay work.Result
	b.send(t, request(ref, keys[ref]), 201, &replay)
	require.Equal(t, current.Version, replay.Version)
	b.send(t, request("different", keys[ref]), 409, &Failure{})
	var count int
	require.NoError(t, owner.QueryRow(t.Context(), `SELECT count(*) FROM command_receipts WHERE operation='payment.record' AND status_code=201`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action='payment.record' AND outcome='success'`).Scan(&count))
	require.Equal(t, 1, count)
	require.Len(t, b.billing(t).Invoices[0].Payments, 1)
}

func TestBillingPageScope(t *testing.T) {
	owner, _, b, job := billingFixture(t)
	_, err := owner.Exec(t.Context(), `INSERT INTO projects(office_id,client_id,job_number,name,service,site_address)
 SELECT office_id,client_id,allocate_job_number(false),'Parcel','Boundary','Site' FROM projects,generate_series(1,25) WHERE projects.id=$1`, job.ID)
	require.NoError(t, err)
	page := b.billing(t)
	require.Len(t, page.Jobs, 25)
	require.NotEmpty(t, page.NextCursor)
	cursor := "&cursor=" + url.QueryEscape(page.NextCursor)
	b.get(t, billingPath+"&q=Parcel"+cursor, 422, nil)
	var next billing.Overview
	b.get(t, billingPath+cursor, 200, &next)
	require.Len(t, next.Jobs, 1)
	require.Empty(t, next.NextCursor)
}

func TestBillingPerformance(t *testing.T) {
	owner, cal, b, direct := billingFixture(t)
	var client, actor string
	ctx := t.Context()
	require.NoError(t, owner.QueryRow(ctx, `SELECT p.client_id::text,s.id::text FROM projects p CROSS JOIN staff s
  WHERE p.id=$1 AND s.display_name='Cal'`, direct.ID).Scan(&client, &actor))
	backend := uuid.NewString()
	_, err := owner.Exec(ctx, `INSERT INTO storage_backends(id,name,kind,bucket) VALUES($1,'Files','local','billing')`, backend)
	require.NoError(t, err)
	offer := func(fee string, outcomes ...string) work.Result {
		t.Helper()
		project := cal.command(t, "project.create", `{"input":{"clientId":"`+client+`","proposal":true,"name":"Survey","service":"Field","siteAddress":"Lane"}}`, 0, 201)
		for _, outcome := range outcomes {
			body := `{"id":"` + project.ID + `","input":{"terms":{"scope":"Scope","deliverables":"Drawing","recipient":"Customer","timeline":"Two weeks","fee":"` + fee + `","deposit":"0","validUntil":"9999-12-31"}}}`
			project = cal.command(t, "proposal.draft", body, project.Version, 200)
			if outcome == "draft" {
				continue
			}
			var revision string
			require.NoError(t, owner.QueryRow(ctx, `SELECT id::text FROM proposal_revisions WHERE project_id=$1 AND status='draft'`, project.ID).Scan(&revision))
			action := `{"id":"` + project.ID + `","childId":"` + revision + `","input":`
			project = cal.command(t, "proposal.send", action+`{}}`, project.Version, 200)
			if outcome == "sent" {
				continue
			}
			var sent time.Time
			require.NoError(t, owner.QueryRow(ctx, `SELECT sent_at FROM proposal_revisions WHERE id=$1`, revision).Scan(&sent))
			var version string
			require.NoError(t, owner.QueryRow(ctx, `WITH doc AS (
      INSERT INTO documents(office_id,project_id,category,title) VALUES($1,$2,'proposal','Signed') RETURNING id)
      INSERT INTO document_versions(document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by,state,scanned_at)
      SELECT id,1,'test.pdf','application/pdf',$3,gen_random_uuid()::text,decode(repeat('00',32),'hex'),1,$4,'ready',now()
      FROM doc RETURNING id::text`, office, project.ID, backend, actor).Scan(&version))
			project = cal.command(t, "proposal.decide", action+`{"outcome":"`+outcome+`","decisionMaker":"Taylor","decidedAt":"`+
				sent.UTC().Format(time.RFC3339Nano)+`","evidenceVersionId":"`+version+`"}}`, project.Version, 200)
		}
		return project
	}
	offer("100", "draft")
	offer("200", "sent")
	won := offer("300", "rejected", "accepted")
	offer("400", "rejected")
	_, err = owner.Exec(ctx, `INSERT INTO project_assignments(office_id,project_id,staff_id,duty)
  SELECT $1,$2,id,'crew' FROM staff`, office, won.ID)
	require.NoError(t, err)
	for _, number := range []string{"I1", "I2"} {
		invoice := b.command(t, "invoice.create", `{"id":"`+won.ID+`","input":{"invoiceNumber":"`+number+`","recipient":"Client","amount":"500.00"}}`, won.Version, 201)
		prefix := `{"id":"` + invoice.ID + `","input":`
		invoice = b.command(t, "invoice.send", prefix+`{"issuedOn":"2022-02-01","dueOn":"2022-02-10"}}`, invoice.Version, 200)
		for _, ref := range []string{"one", "two"} {
			invoice = b.command(t, "payment.record", prefix+`{"amount":"10.25","reference":"`+ref+`","paidOn":"2022-02-02"}}`, invoice.Version, 201)
		}
	}
	var overview billing.Overview
	b.get(t, billingPath+"&q=I1", 200, &overview)
	require.Len(t, overview.Jobs, 1)
	require.Len(t, overview.Invoices, 2)
	require.Equal(t, billing.Performance{OpenQuoted: "200.00", Contracted: "300.00", Issued: "1000.00",
		Collected: "41.00", Outstanding: "959.00", Won: 1, Decided: 2}, overview.Performance)
	// A failed report may never look like zero activity.
	_, err = owner.Exec(ctx, `REVOKE SELECT ON invoice_balances FROM e1_http_runtime`)
	require.NoError(t, err)
	b.get(t, billingPath, 503, &Failure{})
}
