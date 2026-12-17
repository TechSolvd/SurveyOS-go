package work

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/jackc/pgx/v5"
)

// Filter binds a page to one office and one set of filters.
type Filter struct {
	From, Until, ProjectID                             string
	OfficeID, Q, Queue, Stage, Duty, Due, Hold, Cursor string
	Limit                                              int
}

type Job struct {
	LeadID                *string    `json:"leadId,omitempty"`
	ID                    string     `json:"id"`
	JobNumber             string     `json:"jobNumber"`
	Name                  string     `json:"name"`
	SiteAddress           string     `json:"siteAddress"`
	Service               string     `json:"service"`
	ClientName            string     `json:"clientName"`
	Stage                 string     `json:"stage"`
	CreatedAt             time.Time  `json:"createdAt"`
	StageEnteredAt        time.Time  `json:"stageEnteredAt"`
	Version               int64      `json:"version"`
	Held                  bool       `json:"held"`
	TargetDate            *string    `json:"targetDate,omitempty"`
	County                *string    `json:"county,omitempty"`
	EstimatedFieldMinutes *int32     `json:"estimatedFieldMinutes,omitempty"`
	EstimatedPoints       *int32     `json:"estimatedPoints,omitempty"`
	CollectedPoints       *int32     `json:"collectedPoints,omitempty"`
	OpenTasks             int        `json:"openTasks"`
	NextDueAt             *time.Time `json:"nextDueAt,omitempty"`
	ArchivedAt            *time.Time `json:"archivedAt,omitempty"`
	HoldReason            *string    `json:"holdReason,omitempty"`
	OpenVisits            int        `json:"openVisits"`
}

type Dashboard struct {
	HeldCount      int            `json:"heldCount"`
	OpenVisits     int            `json:"openVisits"`
	OngoingVisits  []Visit        `json:"ongoingVisits,omitempty"`
	NextVisit      *Visit         `json:"nextVisit,omitempty"`
	PersonalEffort *EffortTotals  `json:"personalEffort,omitempty"`
	DueLeadCount   *int           `json:"dueLeadCount,omitempty"`
	LeadReminders  []LeadReminder `json:"leadReminders,omitempty"`
	OfficeID       string         `json:"officeId"`
	AsOf           time.Time      `json:"asOf"`
	Rows           []Job          `json:"rows"`
	Recent         []Job          `json:"recent"`
	NextCursor     string         `json:"nextCursor,omitempty"`
	Total          int            `json:"total"`
	Overdue        int            `json:"overdue"`
	DueNow         int            `json:"dueNow"`
	Upcoming       int            `json:"upcoming"`
}

type Worker struct {
	StaffID     string `json:"staffId"`
	DisplayName string `json:"displayName"`
}

type Assigned struct {
	StaffID     string `json:"staffId"`
	DisplayName string `json:"displayName"`
	Duty        string `json:"duty"`
}
type Task struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	AssigneeID *string    `json:"assigneeId,omitempty"`
	DueAt      *time.Time `json:"dueAt,omitempty"`
}
type StageEvent struct {
	Stage      string    `json:"stage"`
	OccurredAt time.Time `json:"occurredAt"`
}
type Detail struct {
	Visits               []Visit             `json:"visits,omitempty"`
	Effort               *EffortTotals       `json:"effort,omitempty"`
	TimeEntries          []TimeEntry         `json:"timeEntries,omitempty"`
	Proposals            []Proposal          `json:"proposals,omitempty"`
	DocumentVersionCount int                 `json:"documentVersionCount"`
	Job                  Job                 `json:"job"`
	Assignments          []Assigned          `json:"assignments"`
	Tasks                []Task              `json:"tasks"`
	History              []StageEvent        `json:"history"`
	Production           *production.Summary `json:"production,omitempty"`
}
type Contact struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Primary bool   `json:"primary"`
	Retired bool   `json:"retired"`
}
type Client struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	BillingAddress string    `json:"billingAddress"`
	Kind           string    `json:"kind"`
	Version        int64     `json:"version"`
	Archived       bool      `json:"archived"`
	Contacts       []Contact `json:"contacts"`
}
type ClientPage struct {
	Rows       []Client `json:"rows"`
	NextCursor string   `json:"nextCursor,omitempty"`
}

type scope struct {
	tx                             pgx.Tx
	office, staff, zone            string
	coordinator, employee, billing bool
}

// Use one repeatable snapshot for authorization, totals, page and child reads.
func (s *Store) read(ctx context.Context, hash [32]byte, office string, directory bool, fn func(scope) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := postgres.New(tx).Current(ctx, hash)
		if err != nil {
			return err
		}
		sc := scope{tx: tx, office: office, staff: p.StaffID, billing: p.Allows(office, "billing.read")}
		for _, g := range p.Grants {
			if g.OfficeID == office && g.Permission == "dashboard.read" {
				sc.zone = g.TimeZone
				sc.coordinator = sc.coordinator || g.Role == "coordinator"
				sc.employee = sc.employee || g.Role == "employee"
			}
		}
		if !sc.coordinator && (directory || !sc.employee) {
			return access.ErrForbidden
		}
		return fn(sc)
	})
}

const pageSize = 25

// Cursors are short-lived navigation state for this process, just like
// login challenges. Each position is bound to the viewer and request filters.
var cursorKey = func() (key [32]byte) { rand.Read(key[:]); return }()

func pageToken(f Filter, staff, resource string, offset uint32) string {
	return signPosition(f, staff, resource, binary.BigEndian.AppendUint32(nil, offset))
}

func signPosition(f Filter, staff, resource string, prefix []byte) string {
	f.Cursor = ""
	payload, _ := json.Marshal([]any{f, staff, resource})
	mac := hmac.New(sha256.New, cursorKey[:])
	mac.Write(prefix)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(prefix))
}

func pageOffset(f Filter, staff, resource string) (uint32, error) {
	if !utf8.ValidString(f.Q) || utf8.RuneCountInString(f.Q) > 200 || strings.ContainsRune(f.Q, 0) {
		return 0, access.ErrInvalid
	}
	if f.Cursor == "" {
		return 0, nil
	}
	position, err := readPosition(f, staff, resource, 4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(position), nil
}

func readPosition(f Filter, staff, resource string, size int) ([]byte, error) {
	if len(f.Cursor) != base64.RawURLEncoding.EncodedLen(size+sha256.Size) {
		return nil, access.ErrInvalid
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(f.Cursor)
	if err != nil || len(data) != size+sha256.Size ||
		!hmac.Equal([]byte(f.Cursor), []byte(signPosition(f, staff, resource, data[:size]))) {
		return nil, access.ErrInvalid
	}
	return data[:size], nil
}

func collect[T any](ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[T])
}

func (s *Store) Workers(ctx context.Context, hash [32]byte, office string) ([]Worker, error) {
	var items []Worker
	err := s.read(ctx, hash, office, true, func(sc scope) error {
		var err error
		items, err = collect[Worker](ctx, sc.tx, `SELECT DISTINCT staff_id::text,display_name FROM employee_scope
 WHERE office_id=$1 AND role_code='employee' AND permission_code='dashboard.read'
 ORDER BY display_name,staff_id::text`, office)
		return err
	})
	return items, err
}

func (s *Store) Clients(ctx context.Context, hash [32]byte, f Filter) (ClientPage, error) {
	var page ClientPage
	err := s.read(ctx, hash, f.OfficeID, true, func(sc scope) error {
		offset, err := pageOffset(f, sc.staff, "clients")
		if err != nil {
			return err
		}
		rows, err := collect[Client](ctx, sc.tx, `SELECT c.id::text,c.name,coalesce(c.billing_address,''),c.kind,c.version,c.archived_at IS NOT NULL,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'name',name,'email',coalesce(email,''),'phone',coalesce(phone,''),
 'primary',is_primary,'retired',retired_at IS NOT NULL) ORDER BY retired_at NULLS FIRST,is_primary DESC,name,id)
 FROM contacts WHERE client_id=c.id),'[]'::jsonb)
 FROM clients c WHERE c.office_id=$1 AND
 (strpos(lower(c.name),lower($2))>0 OR EXISTS(SELECT FROM contacts k WHERE k.client_id=c.id
 AND strpos(lower(concat_ws(' ',k.name,k.email,k.phone)),lower($2))>0))
 ORDER BY c.archived_at IS NOT NULL,c.name,c.id LIMIT 26 OFFSET $3`, f.OfficeID, f.Q, int64(offset))
		if err != nil {
			return err
		}
		if len(rows) > pageSize {
			page.NextCursor = pageToken(f, sc.staff, "clients", offset+pageSize)
			rows = rows[:pageSize]
		}
		page.Rows = rows
		return nil
	})
	return page, err
}
