package work

import (
	"context"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

type ProposalTerms struct {
	Recipient    string `json:"recipient"`
	Scope        string `json:"scope"`
	Deliverables string `json:"deliverables"`
	Timeline     string `json:"timeline"`
	Fee          string `json:"fee"`
	Deposit      string `json:"deposit"`
	ValidUntil   string `json:"validUntil"`
	Assumptions  string `json:"assumptions,omitempty"`
	Exclusions   string `json:"exclusions,omitempty"`
}

type Proposal struct {
	ID                string        `json:"id"`
	Number            string        `json:"number"`
	Revision          int           `json:"revision"`
	Status            string        `json:"status"`
	Terms             ProposalTerms `json:"terms"`
	CreatedAt         time.Time     `json:"createdAt"`
	SentAt            *time.Time    `json:"sentAt,omitempty"`
	DecidedAt         *time.Time    `json:"decidedAt,omitempty"`
	DecisionMaker     *string       `json:"decisionMaker,omitempty"`
	EvidenceVersionID *string       `json:"evidenceVersionId,omitempty"`
	RecordedBy        *string       `json:"recordedBy,omitempty"`
	RecordedAt        *time.Time    `json:"recordedAt,omitempty"`
}

func validTerms(t *ProposalTerms) bool {
	if t == nil || !nonBlank(t.Recipient) || !nonBlank(t.Scope) || !nonBlank(t.Deliverables) || !nonBlank(t.Timeline) ||
		(t.Assumptions != "" && !nonBlank(t.Assumptions)) || (t.Exclusions != "" && !nonBlank(t.Exclusions)) ||
		!feeText.MatchString(t.Fee) || !feeText.MatchString(t.Deposit) {
		return false
	}
	// Compare validated fixed-width decimals exactly, without floating-point rounding.
	cents := func(amount string) string {
		whole, part, _ := strings.Cut(amount, ".")
		return strings.Repeat("0", 12-len(whole)) + whole + (part + "00")[:2]
	}
	d, err := time.Parse(time.DateOnly, t.ValidUntil)
	return err == nil && d.Year() > 0 && cents(t.Deposit) <= cents(t.Fee)
}

func (sc scope) proposals(ctx context.Context, id string) ([]Proposal, error) {
	return collect[Proposal](ctx, sc.tx, `SELECT p.id::text,p.proposal_number,p.revision,
        CASE WHEN p.status IN ('draft','sent') AND p.valid_until < (statement_timestamp() AT TIME ZONE $2)::date
            THEN 'expired' ELSE p.status END,
        jsonb_build_object('recipient',p.recipient,'scope',p.scope,'deliverables',p.deliverables,
            'timeline',p.timeline,'fee',p.fee::text,'deposit',p.deposit::text,'validUntil',p.valid_until,
            'assumptions',p.assumptions,'exclusions',p.exclusions),
        p.created_at,p.sent_at,p.decided_at,p.decision_maker,e.version_id::text,p.recorded_by::text,p.recorded_at
        FROM proposal_revisions p LEFT JOIN document_evidence e ON e.decision_id=p.decision_id
        WHERE p.project_id=$1 ORDER BY p.revision DESC`, id, sc.zone)
}

// All writers already own the project lock. Expiry is effective at local
// midnight even if nothing has since written to the aggregate.
func (w *writer) supersede(ctx context.Context, id string) error {
	tag, err := w.tx.Exec(ctx, `UPDATE proposal_revisions r SET status=CASE
        WHEN r.valid_until < (statement_timestamp() AT TIME ZONE o.time_zone)::date THEN 'expired'
        ELSE 'superseded' END FROM offices o
        WHERE r.project_id=$1 AND o.id=$2 AND r.status IN ('draft','sent')`, id, w.OfficeID)
	if err == nil && tag.RowsAffected() > 0 {
		w.facts["replacedOpenRevision"] = true
	}
	return err
}

func (w *writer) draftProposal(ctx context.Context, id string) error {
	if err := w.supersede(ctx, id); err != nil {
		return err
	}
	t := w.Input.Terms
	var revision int
	var revisionID string
	err := w.tx.QueryRow(ctx, `INSERT INTO proposal_revisions(project_id,proposal_number,revision,
        recipient,scope,deliverables,timeline,fee,deposit,valid_until,assumptions,exclusions)
        SELECT p.id,p.job_number,1+COALESCE((SELECT max(revision) FROM proposal_revisions WHERE project_id=p.id),0),
        $3,$4,$5,$6,$7::text::numeric,$8::text::numeric,$9::text::date,$10,$11
        FROM projects p JOIN offices o ON o.id=p.office_id
        WHERE p.id=$1 AND p.office_id=$2 AND p.job_number LIKE 'P-%' AND p.stage='quote'
        AND $9::text::date >= (statement_timestamp() AT TIME ZONE o.time_zone)::date
        RETURNING id::text,revision`, id, w.OfficeID, t.Recipient, t.Scope, t.Deliverables, t.Timeline, t.Fee, t.Deposit, t.ValidUntil, t.Assumptions, t.Exclusions).Scan(&revisionID, &revision)
	if err == pgx.ErrNoRows {
		return access.ErrConflict
	}
	w.facts["revisionId"], w.facts["revision"] = revisionID, revision
	return err
}

func (w *writer) sendProposal(ctx context.Context) error {
	tag, err := w.tx.Exec(ctx, `UPDATE proposal_revisions r SET status='sent',sent_at=statement_timestamp()
        FROM projects p JOIN offices o ON p.office_id=o.id
        WHERE p.id=$1 AND p.office_id=$2 AND p.stage='quote' AND r.project_id=p.id AND r.id=$3
        AND r.status='draft' AND r.valid_until >= (statement_timestamp() AT TIME ZONE o.time_zone)::date`, w.ID, w.OfficeID, w.ChildID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return access.ErrConflict
	}
	w.facts["revisionId"] = w.ChildID
	return nil
}

func (w *writer) decideProposal(ctx context.Context) error {
	in := w.Input
	// Lock the precise version before sampling the entry time, including when
	// another request is retiring or checking that version.
	var decision string
	err := w.tx.QueryRow(ctx, `INSERT INTO document_evidence(decision_id,project_id,document_id,version_id)
        SELECT gen_random_uuid(),d.project_id,d.id,v.id FROM documents d JOIN document_versions v ON v.document_id=d.id
        WHERE d.office_id=$1 AND d.project_id=$2 AND d.category='proposal' AND v.id=$3 AND v.available AND v.integrity IN ('unchecked','verified')
        FOR SHARE OF v RETURNING decision_id::text`, w.OfficeID, w.ID, in.EvidenceVersionID).Scan(&decision)
	if err == pgx.ErrNoRows {
		return access.ErrConflict
	}
	if err != nil {
		return err
	}

	var recorded time.Time
	err = w.tx.QueryRow(ctx, `UPDATE proposal_revisions r SET status=$4,decision_id=$5,decision_maker=$6,
        decided_at=$7::text::timestamptz,recorded_by=$8,recorded_at=statement_timestamp()
        FROM projects p JOIN offices o ON p.office_id=o.id
        WHERE p.id=$1 AND p.office_id=$2 AND p.stage='quote' AND r.project_id=p.id AND r.id=$3
        AND r.status='sent' AND $7::text::timestamptz BETWEEN r.sent_at AND statement_timestamp()
        AND r.valid_until >= (statement_timestamp() AT TIME ZONE o.time_zone)::date
        AND r.valid_until >= ($7::text::timestamptz AT TIME ZONE o.time_zone)::date
        RETURNING r.recorded_at`, w.ID, w.OfficeID, w.ChildID, in.Outcome, decision, in.DecisionMaker, in.DecidedAt, w.actor).Scan(&recorded)
	if err == pgx.ErrNoRows {
		return access.ErrConflict
	}
	if err != nil {
		return err
	}
	w.decisionTime = &recorded
	w.facts["revisionId"], w.facts["decisionId"], w.facts["outcome"] = w.ChildID, decision, in.Outcome
	if in.Outcome == "rejected" {
		return nil
	}
	if _, err = w.tx.Exec(ctx, `SELECT accept_proposal_number($1,$2)`, w.ID, w.Version); err != nil {
		return err
	}
	return w.setStage(ctx, "research")
}
