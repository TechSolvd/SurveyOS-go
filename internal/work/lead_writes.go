package work

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

var feeText = regexp.MustCompile(`^[0-9]{1,12}([.][0-9]{1,2})?$`)

func validIntake(in Input) bool {
	if !nonBlank(in.Service) || strings.IndexFunc(in.Email, unicode.IsSpace) >= 0 ||
		!validContact(Input{Name: in.ProspectName, Phone: in.Phone, Email: in.Email}) {
		return false
	}
	for _, s := range []string{in.Company, in.SiteAddress, in.County, in.Source, in.Notes} {
		if s != "" && !nonBlank(s) {
			return false
		}
	}
	return (in.OwnerID == "" || commandID(in.OwnerID)) &&
		(in.Priority == "" || in.Priority == "high" || in.Priority == "normal" || in.Priority == "low") &&
		(in.EstimatedFee == "" || feeText.MatchString(in.EstimatedFee))
}

func (in Input) clientInput() Input {
	return Input{Kind: in.Kind, Name: in.ClientName, BillingAddress: in.BillingAddress}
}

// Preserve the inquiry before applying defaults or parsing numeric and date
// values. Keep unrelated command fields out of the snapshot.
func (in Input) originalInquiry() map[string]string {
	fields := map[string]string{
		"prospectName": in.ProspectName, "company": in.Company, "email": in.Email, "phone": in.Phone,
		"service": in.Service, "siteAddress": in.SiteAddress, "county": in.County, "source": in.Source,
		"ownerId": in.OwnerID, "priority": in.Priority, "estimatedFee": in.EstimatedFee,
		"nextFollowupAt": in.NextFollowupAt, "notes": in.Notes,
	}
	for k, v := range fields {
		if v == "" {
			delete(fields, k)
		}
	}
	return fields
}

func (w *writer) saveIntake(ctx context.Context) (Result, error) {
	in := w.Input
	if in.OwnerID != "" {
		tag, err := w.tx.Exec(ctx, `SELECT 1 FROM employee_scope WHERE office_id=$1 AND staff_id=$2
			AND role_code='employee' AND permission_code='dashboard.read'`, w.OfficeID, in.OwnerID)
		if err != nil {
			return Result{}, err
		}
		if tag.RowsAffected() == 0 {
			return Result{}, access.ErrNotFound
		}
	}
	args := pgx.StrictNamedArgs{"office": w.OfficeID, "name": in.ProspectName, "service": in.Service,
		"company": in.Company, "email": in.Email, "phone": in.Phone, "site": in.SiteAddress, "county": in.County,
		"source": in.Source, "owner": in.OwnerID, "priority": in.Priority, "fee": in.EstimatedFee,
		"next": in.NextFollowupAt, "notes": in.Notes}
	var r Result
	if w.Action == "lead.create" {
		args["original"] = in.originalInquiry()
		err := w.tx.QueryRow(ctx, `INSERT INTO leads(office_id,original_inquiry,prospect_name,service,
				company,email,phone,site_address,county,source,owner_id,priority,estimated_fee,next_followup_at,notes)
				VALUES(@office,@original,@name,@service,NULLIF(@company,''),NULLIF(@email,''),NULLIF(@phone,''),
				NULLIF(@site,''),NULLIF(@county,''),NULLIF(@source,''),NULLIF(@owner,'')::uuid,
				COALESCE(NULLIF(@priority,''),'normal'),NULLIF(@fee,'')::numeric,NULLIF(@next,'')::timestamptz,NULLIF(@notes,''))
				RETURNING id::text,version`, args).Scan(&r.ID, &r.Version)
		w.facts["status"] = "new"
		return r, err
	}
	args["id"], args["version"] = w.ID, w.Version
	err := w.tx.QueryRow(ctx, `UPDATE leads SET prospect_name=@name, service=@service,company=NULLIF(@company,''),
		email=NULLIF(@email,''),phone=NULLIF(@phone,''),site_address=NULLIF(@site,''),county=NULLIF(@county,''),
		source=NULLIF(@source,''),owner_id=NULLIF(@owner,'')::uuid,priority=COALESCE(NULLIF(@priority,''),'normal'),
		estimated_fee=NULLIF(@fee,'')::numeric,next_followup_at=NULLIF(@next,'')::timestamptz,notes=NULLIF(@notes,''),
		version=version+1 WHERE office_id=@office AND id=@id AND version=@version RETURNING id::text,version`, args).Scan(&r.ID, &r.Version)
	return r, err
}

type leadState struct {
	version                       int64
	status, site, service, county string
}

func (w *writer) changeLead(ctx context.Context) (Result, error) {
	if w.Action == "lead.create" {
		return w.saveIntake(ctx)
	}
	if w.Action == "lead.convert" && w.Input.ClientID != "" {
		if err := w.lockClient(ctx, w.Input.ClientID); err != nil {
			return Result{}, err
		}
	}
	var lead leadState
	err := w.tx.QueryRow(ctx, `SELECT version,status,COALESCE(site_address,''),service,COALESCE(county,'')
		FROM leads WHERE office_id=$1 AND id=$2 AND archived_at IS NULL FOR UPDATE`,
		w.OfficeID, w.ID).Scan(&lead.version, &lead.status, &lead.site, &lead.service, &lead.county)
	if err != nil {
		return Result{}, err
	}
	if lead.version != w.Version {
		return Result{}, access.ErrStale
	}
	terminal := lead.status == "lost" || lead.status == "converted"
	if terminal != (w.Action == "lead.archive") {
		return Result{}, access.ErrConflict
	}
	w.facts["previousStatus"] = lead.status
	switch w.Action {
	case "lead.edit":
		w.facts["status"] = lead.status
		if lead.status == "qualified" && w.Input.SiteAddress == "" {
			return Result{}, access.ErrConflict
		}
		return w.saveIntake(ctx)
	case "lead.convert":
		if lead.status != "qualified" {
			return Result{}, access.ErrConflict
		}
		return w.convert(ctx, w.Input.ClientID, conversion{w, lead})
	case "lead.status":
		if lead.status == w.Input.Status || w.Input.Status == "qualified" && lead.site == "" {
			return Result{}, access.ErrConflict
		}
		lead.status = w.Input.Status
	case "lead.followup":
		var id string
		err = w.tx.QueryRow(ctx, `INSERT INTO followups(lead_id,staff_id,happened_at,channel,outcome,note,next_followup_at)
				VALUES($1,$2,$3::text::timestamptz,$4,$5,NULLIF($6,''),NULLIF($7,'')::timestamptz) RETURNING id::text`,
			w.ID, w.actor, w.Input.HappenedAt, w.Input.Channel, w.Input.Outcome, w.Input.Note, w.Input.NextFollowupAt).Scan(&id)
		if err != nil {
			return Result{}, err
		}
		w.facts["followupId"] = id
		if lead.status == "new" {
			lead.status = "contacted"
		}
	}
	return w.updateLead(ctx, lead.status)
}

func (w *writer) updateLead(ctx context.Context, status string) (Result, error) {
	w.facts["status"] = status
	var r Result
	err := w.tx.QueryRow(ctx, `UPDATE leads SET version=version+1,status=$4,
		next_followup_at=CASE WHEN $4 IN ('lost','converted') THEN NULL
			WHEN $5='lead.followup' THEN NULLIF($6,'')::timestamptz ELSE next_followup_at END,
		archived_at=CASE WHEN $5='lead.archive' THEN statement_timestamp() END
		WHERE office_id=$1 AND id=$2 AND version=$3 RETURNING id::text,version`,
		w.OfficeID, w.ID, w.Version, status, w.Action, w.Input.NextFollowupAt).Scan(&r.ID, &r.Version)
	return r, err
}

// Conversion binds each audited operation to the caller's transaction.
type Conversion interface {
	CreateClient(context.Context) (Result, error)
	CreateQuote(ctx context.Context, clientID string) (Result, error)
	MarkConverted(ctx context.Context, clientID, projectID string) error
}

type ConvertLead func(context.Context, string, Conversion) (Result, error)

// The owner adapters share the outer writer's transaction, actor and request.
type conversion struct {
	*writer
	lead leadState
}

func (w conversion) CreateClient(ctx context.Context) (Result, error) {
	child := *w.writer
	child.Action, child.Input = "client.create", w.Input.clientInput()
	child.facts = map[string]any{"leadId": w.ID}
	client, err := child.changeClient(ctx)
	if err != nil {
		return Result{}, err
	}
	return client, child.audit(ctx, "client", client)
}

func (w conversion) CreateQuote(ctx context.Context, clientID string) (Result, error) {
	child := *w.writer
	lead := w.lead
	child.Action = "project.create"
	child.Input = Input{Name: w.Input.Name, Proposal: w.Input.Proposal, ClientID: clientID,
		Service: lead.service, SiteAddress: lead.site, County: lead.county}
	child.facts = map[string]any{"leadId": w.ID, "clientId": clientID}
	project, err := child.createProject(ctx, w.ID)
	if err != nil {
		return Result{}, err
	}
	return project, child.audit(ctx, "project", project)
}

func (w conversion) MarkConverted(ctx context.Context, clientID, projectID string) error {
	w.facts["projectId"], w.facts["clientId"] = projectID, clientID
	converted, err := w.updateLead(ctx, "converted")
	if err != nil {
		return err
	}
	return w.audit(ctx, "lead", converted)
}
