package work

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/google/uuid"
)

// Match PostgreSQL microsecond precision and civil UTC offsets through ±14:00.
var deadline = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,6})?(Z|[+-]((0[0-9]|1[0-3]):[0-5][0-9]|14:00))$`)

func commandID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}

func nonBlank(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

func validAssignments(a []Assignment) bool {
	for i, v := range a {
		if !commandID(v.StaffID) || (i > 0 && v == a[i-1]) {
			return false
		}
		switch v.Duty {
		case "manager", "researcher", "crew", "drafter", "checker":
		default:
			return false
		}
	}
	return true
}

func validQuote(in Input) bool {
	if !commandID(in.ClientID) || !nonBlank(in.Name) || !nonBlank(in.SiteAddress) || !nonBlank(in.Service) ||
		(in.County != "" && !nonBlank(in.County)) || !validAssignments(in.Assignments) {
		return false
	}
	if in.TargetDate != "" {
		d, err := time.Parse(time.DateOnly, in.TargetDate)
		if err != nil || d.Year() == 0 {
			return false
		}
	}
	return (in.EstimatedFieldMinutes == nil || *in.EstimatedFieldMinutes >= 0) && (in.EstimatedPoints == nil || *in.EstimatedPoints >= 0)
}

func validContact(in Input) bool {
	if !nonBlank(in.Name) || (in.Email == "" && in.Phone == "") || (in.Phone != "" && !nonBlank(in.Phone)) {
		return false
	}
	if in.Email != "" {
		a, err := mail.ParseAddress(in.Email)
		if err != nil || a.Address != in.Email {
			return false
		}
	}
	return true
}

func validInput(action string, in Input) bool {
	if billing.Action(action) {
		return in.invoiceChange(action).Valid()
	}
	switch action {
	case "issue.create":
		return validIssue(in)
	case "issue.assign":
		return commandID(in.AssigneeID)
	case "issue.status":
		return (in.Status == "resolved" && nonBlank(in.Resolution)) ||
			((in.Status == "in_progress" || in.Status == "closed") && in.Resolution == "")
	case "lead.create", "lead.edit":
		return validIntake(in)
	case "lead.followup":
		return nonBlank(in.Channel) && nonBlank(in.Outcome) && in.HappenedAt != "" && (in.Note == "" || nonBlank(in.Note))
	case "lead.status":
		return in.Status == "qualified" || in.Status == "needs_details" || in.Status == "lost"
	case "lead.archive":
		return true
	case "lead.convert":
		if !nonBlank(in.Name) {
			return false
		}
		if in.ClientID != "" {
			return commandID(in.ClientID) && in.ClientName == "" && in.Kind == "" && in.BillingAddress == ""
		}
		return validInput("client.create", in.clientInput())
	case "client.create", "client.edit":
		return len(in.Name) <= 1024 && (in.Kind == "person" || in.Kind == "organization") && nonBlank(in.Name) && nonBlank(in.BillingAddress)
	case "contact.create", "contact.edit":
		return validContact(in)
	case "project.production":
		return in.Record != nil && in.Record.Valid()
	case "project.create":
		return validQuote(in) && (in.Terms == nil || in.Proposal && validTerms(in.Terms))
	case "proposal.draft":
		return validTerms(in.Terms)
	case "proposal.send":
		return true
	case "proposal.decide":
		return (in.Outcome == "accepted" || in.Outcome == "rejected") && nonBlank(in.DecisionMaker) && commandID(in.EvidenceVersionID) && in.DecidedAt != ""
	case "visit.create", "visit.edit":
		return validVisit(in)
	case "visit.status":
		return in.Status == "confirmed" || in.Status == "completed" || in.Status == "cancelled"
	case "time.create", "time.correct", "time.void":
		return validTimeInput(action, in)
	case "project.points":
		return in.CollectedPoints != nil && *in.CollectedPoints >= 0
	case "project.stage":
		return slices.Contains([]string{"field", "drafting", "review", "delivered", "complete", "cancelled"}, in.Stage) &&
			(in.Reason == "" || nonBlank(in.Reason)) && (in.Outcome == "" || in.Outcome == "approved" || in.Outcome == "rework")
	case "project.hold", "project.restore":
		return nonBlank(in.Reason)
	case "project.resume", "project.archive":
		return in.Reason == ""
	case "project.assign":
		return in.Assignments != nil && validAssignments(in.Assignments)
	case "task.create", "task.edit":
		return nonBlank(in.Title) && (in.AssigneeID == "" || commandID(in.AssigneeID))
	case "task.status":
		return in.Status == "in_progress" || in.Status == "done" || in.Status == "cancelled"
	case "client.archive", "contact.retire", "contact.primary", "project.view":
		return true
	}
	return false
}

func validTarget(c Command) bool {
	create := c.Action == "issue.create" || c.Action == "lead.create" || c.Action == "client.create" || c.Action == "project.create"
	child := c.Action == "payment.reverse" || c.Action == "time.correct" || c.Action == "time.void" || c.Action == "visit.edit" || c.Action == "visit.status" || c.Action == "proposal.send" || c.Action == "proposal.decide" || c.Action == "contact.edit" || c.Action == "contact.retire" || c.Action == "contact.primary" || c.Action == "task.edit" || c.Action == "task.status"
	if create && c.ID != "" || !create && !commandID(c.ID) || child && !commandID(c.ChildID) || !child && c.ChildID != "" {
		return false
	}
	if create || c.Action == "project.view" {
		return c.Version == 0
	}
	return c.Version > 0
}

// Correlation IDs change across retries. The key and action select the
// receipt, while the digest binds its exact scope, precondition and payload.
func commandDigest(c Command) ([32]byte, error) {
	key, err := uuid.Parse(c.Key)
	if err != nil || key.Version() != 4 || key.Variant() != uuid.RFC4122 || key.String() != c.Key ||
		!commandID(c.RequestID) || !commandID(c.OfficeID) || !validTarget(c) {
		return [32]byte{}, access.ErrInvalid
	}
	c.Key, c.RequestID = "", ""
	c.Input.StaffIDs = slices.Clone(c.Input.StaffIDs)
	slices.Sort(c.Input.StaffIDs)
	c.Input.Assignments = slices.Clone(c.Input.Assignments)
	slices.SortFunc(c.Input.Assignments, func(a, b Assignment) int {
		return cmp.Or(cmp.Compare(a.StaffID, b.StaffID), cmp.Compare(a.Duty, b.Duty))
	})
	if c.Action == "project.create" && c.Input.Assignments == nil {
		c.Input.Assignments = []Assignment{}
	}
	for _, field := range []*string{&c.Input.DueAt, &c.Input.HappenedAt, &c.Input.NextFollowupAt, &c.Input.DecidedAt, &c.Input.StartedAt, &c.Input.EndedAt} {
		if *field == "" {
			continue
		}
		due, err := time.Parse(time.RFC3339Nano, *field)
		if err != nil || !deadline.MatchString(*field) || due.Year() < 1 || due.UTC().Year() < 1 || due.UTC().Year() > 9999 {
			return [32]byte{}, access.ErrInvalid
		}
		*field = due.UTC().Format(time.RFC3339Nano)
	}
	if !validInput(c.Action, c.Input) {
		return [32]byte{}, access.ErrInvalid
	}
	data, err := json.Marshal(c)
	return sha256.Sum256(data), err
}
