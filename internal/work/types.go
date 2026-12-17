// Package work serves the employee directory and assigned project workspace.
package work

import (
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ Pool *pgxpool.Pool }

// Command identifies an office and its aggregate. Only the transport supplies
// the correlation ID, replay key and validated strong version precondition.
type Command struct {
	OfficeID, Action, ID, ChildID, Key, RequestID string
	Version                                       int64
	Input                                         Input
}

type Result struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type Assignment struct {
	StaffID string `json:"staffId"`
	Duty    string `json:"duty"`
}

// Input is the normalized command payload. Each operation has its own
// allowlist at the HTTP boundary. Actors and project numbers are server-owned.
type Input struct {
	Activity              string             `json:"activity,omitempty"`
	StaffIDs              []string           `json:"staffIds,omitempty"`
	StartsAt              string             `json:"startsAt,omitempty"`
	EndsAt                string             `json:"endsAt,omitempty"`
	AllDay                bool               `json:"allDay,omitempty"`
	Location              string             `json:"location,omitempty"`
	StartedAt             string             `json:"startedAt,omitempty"`
	EndedAt               string             `json:"endedAt,omitempty"`
	Minutes               *int32             `json:"minutes,omitempty"`
	Billable              bool               `json:"billable,omitempty"`
	CollectedPoints       *int32             `json:"collectedPoints,omitempty"`
	Terms                 *ProposalTerms     `json:"terms,omitempty"`
	Stage                 string             `json:"stage,omitempty"`
	Reason                string             `json:"reason,omitempty"`
	DecisionMaker         string             `json:"decisionMaker,omitempty"`
	DecidedAt             string             `json:"decidedAt,omitempty"`
	EvidenceVersionID     string             `json:"evidenceVersionId,omitempty"`
	Kind                  string             `json:"kind"`
	Name                  string             `json:"name"`
	BillingAddress        string             `json:"billingAddress"`
	Email                 string             `json:"email"`
	Phone                 string             `json:"phone"`
	ClientID              string             `json:"clientId"`
	SiteAddress           string             `json:"siteAddress"`
	Service               string             `json:"service"`
	County                string             `json:"county"`
	TargetDate            string             `json:"targetDate"`
	Title                 string             `json:"title"`
	AssigneeID            string             `json:"assigneeId"`
	DueAt                 string             `json:"dueAt"`
	Status                string             `json:"status"`
	Proposal              bool               `json:"proposal"`
	Primary               bool               `json:"primary"`
	EstimatedFieldMinutes *int32             `json:"estimatedFieldMinutes"`
	EstimatedPoints       *int32             `json:"estimatedPoints"`
	Assignments           []Assignment       `json:"assignments"`
	ProspectName          string             `json:"prospectName,omitempty"`
	Company               string             `json:"company,omitempty"`
	Source                string             `json:"source,omitempty"`
	OwnerID               string             `json:"ownerId,omitempty"`
	Priority              string             `json:"priority,omitempty"`
	EstimatedFee          string             `json:"estimatedFee,omitempty"`
	Notes                 string             `json:"notes,omitempty"`
	NextFollowupAt        string             `json:"nextFollowupAt,omitempty"`
	Channel               string             `json:"channel,omitempty"`
	HappenedAt            string             `json:"happenedAt,omitempty"`
	Outcome               string             `json:"outcome,omitempty"`
	Note                  string             `json:"note,omitempty"`
	ClientName            string             `json:"clientName,omitempty"`
	InvoiceNumber         string             `json:"invoiceNumber,omitempty"`
	Recipient             string             `json:"recipient,omitempty"`
	Amount                string             `json:"amount,omitempty"`
	IssuedOn              string             `json:"issuedOn,omitempty"`
	DueOn                 string             `json:"dueOn,omitempty"`
	PaidOn                string             `json:"paidOn,omitempty"`
	Reference             string             `json:"reference,omitempty"`
	Record                *production.Record `json:"record,omitempty"`
	ProjectID             string             `json:"projectId,omitempty"`
	Module                string             `json:"module,omitempty"`
	Description           string             `json:"description,omitempty"`
	Reproduction          string             `json:"reproduction,omitempty"`
	Expected              string             `json:"expected,omitempty"`
	Actual                string             `json:"actual,omitempty"`
	Resolution            string             `json:"resolution,omitempty"`
}
