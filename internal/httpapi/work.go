package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/billing"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
)

// Workspace rechecks local authorization inside each command and read snapshot.
type Workspace interface {
	Visits(context.Context, [32]byte, work.Filter) (work.VisitPage, error)
	Billable(context.Context, [32]byte, string, string) (work.BillableEffort, error)
	Billing(context.Context, [32]byte, work.Filter) (billing.Overview, error)
	Issues(context.Context, [32]byte, work.Filter) (work.IssuePage, error)
	Execute(context.Context, [32]byte, work.Command) (work.Result, error)
	Dashboard(context.Context, [32]byte, work.Filter) (work.Dashboard, error)
	Project(context.Context, [32]byte, string, string) (work.Detail, error)
	Workers(context.Context, [32]byte, string) ([]work.Worker, error)
	Leads(context.Context, [32]byte, work.Filter) (work.LeadPage, error)
	Clients(context.Context, [32]byte, work.Filter) (work.ClientPage, error)
}

func (s *server) workFilter(w http.ResponseWriter, r *http.Request, office uuid.UUID, allowed ...string) (work.Filter, bool) {
	return s.officeFilter(w, r, office, "dashboard.read", allowed...)
}

func (s *server) officeFilter(w http.ResponseWriter, r *http.Request, office uuid.UUID, permission string, allowed ...string) (work.Filter, bool) {
	p, ok := s.current(w, r)
	if !ok {
		return work.Filter{}, false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["officeId"]) != 1 {
		fail(w, 400)
		return work.Filter{}, false
	}
	for k, v := range q {
		if len(v) != 1 || (k != "officeId" && !slices.Contains(allowed, k)) || !utf8.ValidString(v[0]) || strings.ContainsRune(v[0], 0) {
			fail(w, 400)
			return work.Filter{}, false
		}
	}
	if !p.Allows(office.String(), permission) {
		fail(w, 403)
		return work.Filter{}, false
	}
	if s.work == nil {
		fail(w, 503)
		return work.Filter{}, false
	}
	return work.Filter{OfficeID: office.String(), Q: q.Get("q"), Queue: q.Get("queue"), Stage: q.Get("stage"), Duty: q.Get("duty"), Due: q.Get("due"), Hold: q.Get("hold"), Cursor: q.Get("cursor")}, true
}

func workResponse(w http.ResponseWriter, status int, data any, err error) {
	if err != nil {
		fail(w, reportStatus(w, adminStatus(err), err))
		return
	}
	respond(w, status, data)
}

func (s *server) GetBilling(w http.ResponseWriter, r *http.Request, p GetBillingParams) {
	f, ok := s.officeFilter(w, r, p.OfficeId, "billing.read", "q", "cursor")
	if !ok {
		return
	}
	page, err := s.work.Billing(r.Context(), sessionHash(r), f)
	workResponse(w, 200, page, err)
}

func (s *server) GetDashboard(w http.ResponseWriter, r *http.Request, p GetDashboardParams) {
	f, ok := s.workFilter(w, r, p.OfficeId, "q", "queue", "stage", "duty", "due", "hold", "cursor", "limit")
	if !ok {
		return
	}
	if p.Limit != nil {
		if *p.Limit < 1 || *p.Limit > 100 {
			fail(w, 422)
			return
		}
		f.Limit = *p.Limit
	}
	page, err := s.work.Dashboard(r.Context(), sessionHash(r), f)
	workResponse(w, 200, page, err)
}

func (s *server) ListVisits(w http.ResponseWriter, r *http.Request, p ListVisitsParams) {
	f, ok := s.workFilter(w, r, p.OfficeId, "queue", "from", "until", "projectId", "cursor", "limit")
	if !ok {
		return
	}
	q := r.URL.Query()
	for _, field := range []string{"queue", "from", "until", "projectId", "limit"} {
		if q.Has(field) && q.Get(field) == "" {
			fail(w, 400)
			return
		}
	}
	f.ProjectID, f.From, f.Until = q.Get("projectId"), q.Get("from"), q.Get("until")
	if p.Limit != nil {
		if *p.Limit < 1 || *p.Limit > 100 {
			fail(w, 422)
			return
		}
		f.Limit = *p.Limit
	}
	page, err := s.work.Visits(r.Context(), sessionHash(r), f)
	workResponse(w, 200, page, err)
}

func (s *server) GetBillableEffort(w http.ResponseWriter, r *http.Request, p GetBillableEffortParams) {
	principal, ok := s.current(w, r)
	if !ok {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 2 || len(q["officeId"]) != 1 || len(q["projectId"]) != 1 {
		fail(w, 400)
		return
	}
	if !principal.Allows(p.OfficeId.String(), "billing.read") {
		fail(w, 403)
		return
	}
	if s.work == nil {
		fail(w, 503)
		return
	}
	totals, err := s.work.Billable(r.Context(), sessionHash(r), p.OfficeId.String(), p.ProjectId.String())
	workResponse(w, 200, totals, err)
}

func (s *server) GetProject(w http.ResponseWriter, r *http.Request, id uuid.UUID, p GetProjectParams) {
	f, ok := s.workFilter(w, r, p.OfficeId)
	if !ok {
		return
	}
	detail, err := s.work.Project(r.Context(), sessionHash(r), f.OfficeID, id.String())
	if err == nil {
		// Hash the scoped representation, including tasks and visible colleagues.
		var buf bytes.Buffer
		if err = json.NewEncoder(&buf).Encode(detail); err == nil {
			w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(buf.Bytes())))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(buf.Bytes())
			return
		}
	}
	workResponse(w, 200, nil, err)
}

func (s *server) ListWorkers(w http.ResponseWriter, r *http.Request, p ListWorkersParams) {
	f, ok := s.workFilter(w, r, p.OfficeId)
	if !ok {
		return
	}
	items, err := s.work.Workers(r.Context(), sessionHash(r), f.OfficeID)
	workResponse(w, 200, items, err)
}

func (s *server) ListClients(w http.ResponseWriter, r *http.Request, p ListClientsParams) {
	f, ok := s.workFilter(w, r, p.OfficeId, "q", "cursor")
	if !ok {
		return
	}
	items, err := s.work.Clients(r.Context(), sessionHash(r), f)
	workResponse(w, 200, items, err)
}

func (s *server) ListIssues(w http.ResponseWriter, r *http.Request, p ListIssuesParams) {
	f, ok := s.workFilter(w, r, p.OfficeId, "projectId", "queue", "cursor")
	if !ok {
		return
	}
	query := r.URL.Query()
	f.ProjectID = query.Get("projectId")
	if query.Has("projectId") && f.ProjectID == "" {
		fail(w, 400)
		return
	}
	page, err := s.work.Issues(r.Context(), sessionHash(r), f)
	workResponse(w, 200, page, err)
}

func (s *server) ListLeads(w http.ResponseWriter, r *http.Request, p ListLeadsParams) {
	f, ok := s.workFilter(w, r, p.OfficeId, "cursor", "queue")
	if !ok {
		return
	}
	page, err := s.work.Leads(r.Context(), sessionHash(r), f)
	workResponse(w, 200, page, err)
}

const intakeOptions = "email phone company siteAddress county source ownerId priority estimatedFee notes nextFollowupAt"

// Required and optional input names are exact. The business service checks
// eligibility, allowed values, relationships and versions.
type shape struct{ envelope, required, optional string }

var shapes = map[string]shape{
	"visit.create":       {"id input", "title activity startsAt endsAt staffIds", "location notes allDay"},
	"visit.edit":         {"id childId input", "title activity startsAt endsAt staffIds", "location notes allDay"},
	"visit.status":       {"id childId input", "status", ""},
	"time.create":        {"id input", "activity startedAt billable", "minutes endedAt note"},
	"time.correct":       {"id childId input", "activity startedAt billable reason", "minutes endedAt note"},
	"time.void":          {"id childId input", "reason", ""},
	"project.points":     {"id input", "collectedPoints", ""},
	"invoice.create":     {"id input", "invoiceNumber recipient amount", "notes"},
	"invoice.send":       {"id input", "issuedOn dueOn", ""},
	"invoice.void":       {"id input", "reason", ""},
	"payment.record":     {"id input", "amount paidOn reference", ""},
	"payment.reverse":    {"id childId input", "reason", ""},
	"lead.create":        {"input", "prospectName service", intakeOptions},
	"lead.edit":          {"id input", "prospectName service", intakeOptions},
	"lead.followup":      {"id input", "channel happenedAt outcome", "note nextFollowupAt"},
	"lead.status":        {"id input", "status", ""},
	"lead.archive":       {"id input", "", ""},
	"lead.convert":       {"id input", "name proposal", "clientId kind clientName billingAddress"},
	"client.create":      {"input", "kind name billingAddress", ""},
	"client.edit":        {"id input", "kind name billingAddress", ""},
	"client.archive":     {"id input", "", ""},
	"contact.create":     {"id input", "name", "email phone primary"},
	"contact.edit":       {"id childId input", "name", "email phone primary"},
	"contact.retire":     {"id childId input", "", ""},
	"contact.primary":    {"id childId input", "", ""},
	"project.create":     {"input", "clientId name siteAddress service proposal", "county targetDate estimatedFieldMinutes estimatedPoints assignments terms"},
	"proposal.draft":     {"id input", "terms", ""},
	"proposal.send":      {"id childId input", "", ""},
	"proposal.decide":    {"id childId input", "outcome decisionMaker decidedAt evidenceVersionId", ""},
	"project.stage":      {"id input", "stage", "reason outcome"},
	"project.hold":       {"id input", "reason", ""},
	"project.resume":     {"id input", "", ""},
	"project.archive":    {"id input", "", ""},
	"project.restore":    {"id input", "reason", ""},
	"project.assign":     {"id input", "assignments", ""},
	"project.view":       {"id input", "", ""},
	"task.create":        {"id input", "title", "dueAt assigneeId"},
	"task.edit":          {"id childId input", "title", "dueAt assigneeId"},
	"task.status":        {"id childId input", "status", ""},
	"project.production": {"id input", "record", ""},
	"issue.create":       {"input", "kind module priority title description", "projectId reproduction expected actual"},
	"issue.assign":       {"id input", "assigneeId", ""},
	"issue.status":       {"id input", "status", "resolution"},
}

// Decode raw members before binding. encoding/json alone accepts duplicate
// and case-insensitive keys and treats null as a valid scalar zero value.
func fields(raw []byte, required, optional string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, access.ErrInvalid
	}
	allowed := strings.Fields(required + " " + optional)
	m := map[string]json.RawMessage{}
	for d.More() {
		tok, err := d.Token()
		name, ok := tok.(string)
		if err != nil || !ok || !slices.Contains(allowed, name) || m[name] != nil {
			return nil, access.ErrInvalid
		}
		var val json.RawMessage
		if d.Decode(&val) != nil || string(val) == "null" {
			return nil, access.ErrInvalid
		}
		m[name] = val
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil, access.ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, access.ErrInvalid
	}
	for _, key := range strings.Fields(required) {
		if m[key] == nil {
			return nil, access.ErrInvalid
		}
	}
	return m, nil
}

func decodeCommand(action string, body []byte) (work.Command, error) {
	spec, ok := shapes[action]
	if !ok || !utf8.Valid(body) {
		return work.Command{}, access.ErrInvalid
	}
	top, err := fields(body, spec.envelope, "")
	if err != nil {
		return work.Command{}, err
	}
	inputs, err := fields(top["input"], spec.required, spec.optional)
	if err != nil {
		return work.Command{}, err
	}
	// A conversion accepts exactly one complete client shape. Check
	// presence before binding, since empty and omitted strings decode alike.
	if action == "lead.convert" {
		existing := inputs["clientId"] != nil
		for _, field := range []string{"kind", "clientName", "billingAddress"} {
			if (inputs[field] != nil) == existing {
				return work.Command{}, access.ErrInvalid
			}
		}
	}
	if action == "time.create" || action == "time.correct" {
		if (inputs["minutes"] == nil) == (inputs["endedAt"] == nil) {
			return work.Command{}, access.ErrInvalid
		}
	}
	if raw := inputs["record"]; raw != nil {
		if err := checkProductionRecord(raw); err != nil {
			return work.Command{}, err
		}
	}
	if raw := inputs["terms"]; raw != nil {
		if _, err := fields(raw, "recipient scope deliverables timeline fee deposit validUntil", "assumptions exclusions"); err != nil {
			return work.Command{}, err
		}
	}
	if raw := inputs["assignments"]; raw != nil {
		var rows []json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			return work.Command{}, access.ErrInvalid
		}
		for _, row := range rows {
			if _, err := fields(row, "staffId duty", ""); err != nil {
				return work.Command{}, err
			}
		}
	}
	c := work.Command{Action: action}
	for field, target := range map[string]*string{"id": &c.ID, "childId": &c.ChildID} {
		if top[field] != nil && json.Unmarshal(top[field], target) != nil {
			return work.Command{}, access.ErrInvalid
		}
	}
	if json.Unmarshal(top["input"], &c.Input) != nil {
		return work.Command{}, access.ErrInvalid
	}
	return c, nil
}

func commandVersion(r *http.Request, action string) (int64, int) {
	tags := r.Header.Values("If-Match")
	if action == "issue.create" || action == "client.create" || action == "project.create" || action == "lead.create" || action == "project.view" {
		if len(tags) > 0 {
			return 0, 400
		}
		return 0, 0
	}
	if len(tags) == 0 {
		return 0, 428
	}
	if len(tags) != 1 || len(tags[0]) < 3 {
		return 0, 400
	}
	tag := tags[0]
	version, err := strconv.ParseInt(tag[1:len(tag)-1], 10, 64)
	if err != nil || version <= 0 || tag != strconv.Quote(strconv.FormatInt(version, 10)) {
		return 0, 400
	}
	return version, 0
}

func (s *server) RunCommand(w http.ResponseWriter, r *http.Request, office uuid.UUID, action string, p RunCommandParams) {
	s.runWork(w, r, office, action, p, "")
}

// Both routes use the same command, receipt scope and validated payload.
// The resource route takes its lead ID exclusively from the path.
func (s *server) ConvertLead(w http.ResponseWriter, r *http.Request, id uuid.UUID, p ConvertLeadParams) {
	s.runWork(w, r, p.OfficeId, "lead.convert", RunCommandParams{IdempotencyKey: p.IdempotencyKey, XCSRFToken: p.XCSRFToken}, id.String())
}

func (s *server) runWork(w http.ResponseWriter, r *http.Request, office uuid.UUID, action string, p RunCommandParams, pathLead string) {
	permission := "dashboard.read"
	if billing.Action(action) {
		permission = "billing.read"
	}
	if !s.authorized(w, r, office, permission) {
		return
	}
	if subtle.ConstantTimeCompare([]byte(p.XCSRFToken), []byte(csrf(token(r, sessionCookie)))) != 1 {
		fail(w, 403)
		return
	}
	if _, ok := shapes[action]; !ok {
		fail(w, 404)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		fail(w, 415)
		return
	}
	key := p.IdempotencyKey
	if pathLead != "" {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) != 1 || len(q["officeId"]) != 1 {
			fail(w, 400)
			return
		}
	} else if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	if key.Version() != 4 || key.Variant() != uuid.RFC4122 || key.String() != r.Header.Get("Idempotency-Key") {
		fail(w, 400)
		return
	}
	version, status := commandVersion(r, action)
	if status != 0 {
		fail(w, status)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, 413)
		} else {
			fail(w, 400)
		}
		return
	}
	if pathLead != "" {
		members, err := fields(body, "input", "")
		if err != nil {
			fail(w, 400)
			return
		}
		// The path value is canonical UUID text. Preserve the input bytes so
		// the same duplicate-key and casing checks apply to both routes.
		body = fmt.Appendf(nil, `{"id":"%s","input":%s}`, pathLead, members["input"])
	}
	cmd, err := decodeCommand(action, body)
	if err != nil {
		fail(w, 400)
		return
	}
	if s.work == nil {
		fail(w, 503)
		return
	}
	cmd.OfficeID, cmd.Version, cmd.Key, cmd.RequestID = office.String(), version, key.String(), w.Header().Get("X-Request-ID")
	result, err := s.work.Execute(r.Context(), sessionHash(r), cmd)
	status = 200
	if action == "lead.convert" && err == nil {
		w.Header().Set("Location", "/api/v1/projects/"+result.ID+"?officeId="+office.String())
	}
	if action == "issue.create" || action == "lead.create" || action == "lead.convert" || action == "client.create" || action == "project.create" || action == "invoice.create" || action == "payment.record" {
		status = 201
	}
	workResponse(w, status, result, err)
}
