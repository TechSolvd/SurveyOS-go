package billing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Overview struct {
	Jobs        []Job       `json:"jobs"`
	Invoices    []Invoice   `json:"invoices"`
	Performance Performance `json:"performance"`
	NextCursor  string      `json:"nextCursor,omitempty"`
}

type Job struct {
	ID             string `json:"id"`
	JobNumber      string `json:"jobNumber"`
	Name           string `json:"name"`
	ClientName     string `json:"clientName"`
	BillingAddress string `json:"billingAddress"`
	Version        int64  `json:"version"`
	Archived       bool   `json:"archived"`
}

type Invoice struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	InvoiceNumber string    `json:"invoiceNumber"`
	Recipient     string    `json:"recipient"`
	Notes         *string   `json:"notes,omitempty"`
	Amount        string    `json:"amount"`
	Status        string    `json:"status"`
	IssuedOn      *string   `json:"issuedOn,omitempty"`
	DueOn         *string   `json:"dueOn,omitempty"`
	VoidReason    *string   `json:"voidReason,omitempty"`
	Version       int64     `json:"version"`
	Collected     string    `json:"collected"`
	Balance       string    `json:"balance"`
	PaymentStatus string    `json:"paymentStatus"`
	Overdue       bool      `json:"overdue"`
	Payments      []Payment `json:"payments"`
}

type Payment struct {
	ID             string     `json:"id"`
	Amount         string     `json:"amount"`
	PaidOn         string     `json:"paidOn"`
	Reference      string     `json:"reference"`
	RecordedBy     string     `json:"recordedBy"`
	ReversedAt     *time.Time `json:"reversedAt,omitempty"`
	ReversedBy     *string    `json:"reversedBy,omitempty"`
	ReversalReason *string    `json:"reversalReason,omitempty"`
}

type Performance struct {
	OpenQuoted  string `json:"openQuoted"`
	Contracted  string `json:"contracted"`
	Issued      string `json:"issued"`
	Collected   string `json:"collected"`
	Outstanding string `json:"outstanding"`
	Won         int64  `json:"won"`
	Decided     int64  `json:"decided"`
}

// Read returns one page of jobs with their invoice ledgers, and a separate
// office-wide performance rollup. The caller supplies an authorized snapshot.
func Read(ctx context.Context, tx pgx.Tx, office, q string, offset, limit int) (Overview, bool, error) {
	var result Overview
	rows, err := tx.Query(ctx, `SELECT p.id::text,p.job_number,p.name,c.name,COALESCE(c.billing_address,''),p.version,p.archived_at IS NOT NULL
 FROM projects p JOIN clients c ON c.office_id=p.office_id AND c.id=p.client_id
 WHERE p.office_id=$1 AND ($2='' OR strpos(lower(p.job_number),lower($2))>0 OR strpos(lower(p.name),lower($2))>0
  OR strpos(lower(c.name),lower($2))>0 OR EXISTS(SELECT FROM invoices i WHERE i.project_id=p.id AND strpos(lower(i.invoice_number),lower($2))>0))
 ORDER BY p.job_number,p.id LIMIT $3 OFFSET $4`, office, q, limit+1, offset)
	if err != nil {
		return Overview{}, false, err
	}
	result.Jobs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
	if err != nil {
		return Overview{}, false, err
	}
	more := len(result.Jobs) > limit
	if more {
		result.Jobs = result.Jobs[:limit]
	}
	ids := make([]string, len(result.Jobs))
	for i, job := range result.Jobs {
		ids[i] = job.ID
	}
	rows, err = tx.Query(ctx, `SELECT i.id::text,i.project_id::text,i.invoice_number,i.billing_recipient,i.notes,
 round(i.amount,2)::text,i.status,to_char(i.issued_on,'YYYY-MM-DD'),to_char(i.due_on,'YYYY-MM-DD'),
 i.void_reason,i.version,round(i.collected,2)::text,round(i.balance,2)::text,
 CASE WHEN i.status<>'sent' THEN 'none' WHEN i.balance=0 THEN 'paid' WHEN i.collected>0 THEN 'partial' ELSE 'unpaid' END,
 i.balance>0 AND i.due_on < (transaction_timestamp() AT TIME ZONE o.time_zone)::date,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',p.id,'amount',round(p.amount,2)::text,
 'paidOn',p.paid_on,'reference',p.reference,'recordedBy',p.recorded_by,
 'reversedAt',p.reversed_at,'reversedBy',p.reversed_by,'reversalReason',p.reversal_reason)
 ORDER BY p.paid_on,p.id) FROM payments p WHERE p.invoice_id=i.id),'[]'::jsonb)
 FROM invoice_balances i JOIN offices o ON o.id=i.office_id
 WHERE i.office_id=$1 AND i.project_id=ANY($2::text[]::uuid[])
 ORDER BY i.project_id,i.invoice_number,i.id`, office, ids)
	if err != nil {
		return Overview{}, false, err
	}
	result.Invoices, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Invoice])
	if err != nil {
		return Overview{}, false, err
	}
	result.Performance, err = performance(ctx, tx, office)
	if err != nil {
		return Overview{}, false, err
	}
	return result, more, nil
}

// Avoid joined fanout by aggregating each independent financial fact once.
// Latest decisions intentionally exclude subsequent drafts and open offers.
func performance(ctx context.Context, tx pgx.Tx, office string) (Performance, error) {
	var result Performance
	err := tx.QueryRow(ctx, `WITH revisions AS (
   SELECT r.project_id,r.revision,r.fee,r.status,r.valid_until,(transaction_timestamp() AT TIME ZONE o.time_zone)::date today
   FROM proposal_revisions r JOIN projects p ON p.id=r.project_id JOIN offices o ON o.id=p.office_id
   WHERE p.office_id=$1
 ), offers AS (
   SELECT COALESCE(sum(fee) FILTER (WHERE status='sent' AND valid_until>=today),0) quoted,
          COALESCE(sum(fee) FILTER (WHERE status='accepted'),0) contracted FROM revisions
 ), decisions AS (
   SELECT DISTINCT ON(project_id) status FROM revisions
   WHERE status IN ('accepted','rejected') ORDER BY project_id,revision DESC
 ), outcomes AS (
   SELECT count(*) FILTER(WHERE status='accepted') won,count(*) decided FROM decisions
 ), receipts AS (
   SELECT COALESCE(sum(amount),0) issued,COALESCE(sum(collected),0) collected,
          COALESCE(sum(balance),0) outstanding FROM invoice_balances WHERE office_id=$1 AND status='sent'
 )
 SELECT round(quoted,2)::text,round(contracted,2)::text,round(issued,2)::text,
 round(collected,2)::text,round(outstanding,2)::text,won,decided FROM offers,receipts,outcomes`, office).Scan(
		&result.OpenQuoted, &result.Contracted, &result.Issued, &result.Collected, &result.Outstanding, &result.Won, &result.Decided)
	return result, err
}
