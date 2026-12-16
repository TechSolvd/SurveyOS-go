package work

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// Inquiry is the coordinator-only contact snapshot. Keep the initial values
// distinct from the editable fields even after conversion or archive.
type Inquiry struct {
	ProspectName   string     `json:"prospectName"`
	Service        string     `json:"service"`
	Priority       string     `json:"priority,omitempty"`
	Company        *string    `json:"company,omitempty"`
	Email          *string    `json:"email,omitempty"`
	Phone          *string    `json:"phone,omitempty"`
	SiteAddress    *string    `json:"siteAddress,omitempty"`
	County         *string    `json:"county,omitempty"`
	Source         *string    `json:"source,omitempty"`
	OwnerID        *string    `json:"ownerId,omitempty"`
	EstimatedFee   *string    `json:"estimatedFee,omitempty"`
	Notes          *string    `json:"notes,omitempty"`
	NextFollowupAt *time.Time `json:"nextFollowupAt,omitempty"`
}

type Followup struct {
	ID             string     `json:"id"`
	StaffID        string     `json:"staffId"`
	DisplayName    string     `json:"displayName"`
	HappenedAt     time.Time  `json:"happenedAt"`
	Channel        string     `json:"channel"`
	Outcome        string     `json:"outcome"`
	Note           *string    `json:"note,omitempty"`
	NextFollowupAt *time.Time `json:"nextFollowupAt,omitempty"`
}

type Lead struct {
	ID        string    `json:"id"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	Status    string    `json:"status"`
	Inquiry
	OwnerName       *string    `json:"ownerName,omitempty"`
	ProjectID       *string    `json:"projectId,omitempty"`
	ArchivedAt      *time.Time `json:"archivedAt,omitempty"`
	OriginalInquiry Inquiry    `json:"originalInquiry"`
	Followups       []Followup `json:"followups"`
}

type LeadPage struct {
	AsOf       time.Time `json:"asOf"`
	Rows       []Lead    `json:"rows"`
	Total      int       `json:"total"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

type LeadReminder struct {
	ID             string    `json:"id"`
	ProspectName   string    `json:"prospectName"`
	Service        string    `json:"service"`
	Priority       string    `json:"priority"`
	NextFollowupAt time.Time `json:"nextFollowupAt"`
}

// SQL fragments are constants only. The dashboard and full queue use
// identical predicates, priority ranks, and the database snapshot clock.
const (
	openLeads     = "l.archived_at IS NULL AND l.status NOT IN ('lost','converted')"
	clock         = "coalesce(@cutoff::timestamptz,transaction_timestamp())"
	dueLeads      = openLeads + " AND l.next_followup_at IS NOT NULL AND l.next_followup_at<=" + clock
	priorityOrder = "ARRAY['high','normal','low']::text[]"
	leadKeys      = "array_position(" + priorityOrder + ", l.priority),coalesce(l.next_followup_at,'infinity'::timestamptz),l.id"
	leadOrder     = " ORDER BY " + leadKeys
	leadAfter     = " AND (" + leadKeys + ") > (array_position(" + priorityOrder + ", @priority::text),coalesce(@due::timestamptz,'infinity'::timestamptz),@id::uuid)"
)

func (sc scope) leadPreview(ctx context.Context, d *Dashboard) error {
	var count int
	const from = " FROM leads l WHERE l.office_id=@office AND " + dueLeads
	args := pgx.NamedArgs{"office": sc.office, "cutoff": d.AsOf}
	if err := sc.tx.QueryRow(ctx, "SELECT count(*)"+from, args).Scan(&count); err != nil {
		return err
	}
	d.DueLeadCount = &count
	var err error
	d.LeadReminders, err = collect[LeadReminder](ctx, sc.tx, "SELECT l.id::text,l.prospect_name,l.service,l.priority,l.next_followup_at"+from+leadOrder+" LIMIT 5", args)
	for i := range d.LeadReminders {
		reminder := &d.LeadReminders[i]
		reminder.NextFollowupAt = reminder.NextFollowupAt.UTC()
	}
	return err
}

// Bind the last sort key to the E2 scope MAC. The row may have left the
// queue by the next request, so resuming must not require looking it up.
type leadCursor struct {
	Cutoff   *time.Time
	Priority string
	Due      *time.Time
	ID       string
}

func (c leadCursor) token(f Filter, staff string) (string, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(data)
	return payload + "." + pageToken(f, staff, "leads:"+payload, 0), nil
}

func parseLeadCursor(f Filter, staff string) (leadCursor, error) {
	var c leadCursor
	if f.Cursor == "" {
		return c, nil
	}
	payload, mac, ok := strings.Cut(f.Cursor, ".")
	if !ok || len(payload) > 512 || !hmac.Equal([]byte(mac), []byte(pageToken(f, staff, "leads:"+payload, 0))) {
		return c, access.ErrInvalid
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	if err != nil || json.Unmarshal(data, &c) != nil {
		return c, access.ErrInvalid
	}
	return c, nil
}

func (s *Store) Leads(ctx context.Context, hash [32]byte, f Filter) (LeadPage, error) {
	var page LeadPage
	if f.Queue == "" {
		f.Queue = "open"
	}
	var predicate string
	switch f.Queue {
	case "open":
		predicate = openLeads
	case "due":
		predicate = dueLeads
	case "terminal":
		predicate = "l.archived_at IS NULL AND l.status IN ('lost','converted')"
	case "archived":
		predicate = "l.archived_at IS NOT NULL"
	default:
		return page, access.ErrInvalid
	}
	err := s.read(ctx, hash, f.OfficeID, true, func(sc scope) error {
		cursor, err := parseLeadCursor(f, sc.staff)
		if err != nil {
			return err
		}
		where := " WHERE l.office_id=@office AND " + predicate
		args := pgx.NamedArgs{"office": sc.office, "cutoff": cursor.Cutoff}
		// The first page uses the transaction clock for both the count
		// and row queries. Later due pages supply the signed instant.
		if err := sc.tx.QueryRow(ctx, "SELECT "+clock+",count(*) FROM leads l"+where, args).Scan(&page.AsOf, &page.Total); err != nil {
			return err
		}
		args["pageSize"] = pageSize + 1
		if f.Cursor != "" {
			where += leadAfter
			args["priority"], args["due"], args["id"] = cursor.Priority, cursor.Due, cursor.ID
		}
		// JSON timestamps use the session zone. Historical offsets can include
		// seconds, which RFC3339 cannot represent. Scope UTC to this read.
		if _, err := sc.tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); err != nil {
			return err
		}
		page.Rows, err = collect[Lead](ctx, sc.tx, `SELECT l.id::text,l.version,l.created_at,l.status,
 l.prospect_name,l.service,l.priority,l.company,l.email,l.phone,l.site_address,l.county,l.source,
 l.owner_id::text,l.estimated_fee::text,l.notes,l.next_followup_at,o.display_name,p.id::text,l.archived_at,l.original_inquiry,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',a.id,'staffId',a.staff_id,'displayName',actor.display_name,
 'channel',a.channel,'happenedAt',a.happened_at,'outcome',a.outcome,'note',a.note,'nextFollowupAt',a.next_followup_at)
 ORDER BY a.happened_at DESC,a.id) FROM followups a JOIN staff actor ON actor.id=a.staff_id
 WHERE a.lead_id=l.id),'[]'::jsonb)
 FROM leads l LEFT JOIN staff o ON o.id=l.owner_id
 AND EXISTS (SELECT FROM employee_scope e WHERE e.office_id=l.office_id AND e.staff_id=l.owner_id
 AND e.role_code='employee' AND e.permission_code='dashboard.read')
 LEFT JOIN projects p ON p.office_id=l.office_id AND p.lead_id=l.id`+where+leadOrder+" LIMIT @pageSize", args)
		if err != nil {
			return err
		}
		// RFC3339 cannot preserve historical local offsets with seconds.
		// Keep exact instants in the response and in the signed sort key.
		page.AsOf = page.AsOf.UTC()
		for i := range page.Rows {
			l := &page.Rows[i]
			l.CreatedAt = l.CreatedAt.UTC()
			if l.NextFollowupAt != nil {
				*l.NextFollowupAt = l.NextFollowupAt.UTC()
			}
			if l.ArchivedAt != nil {
				*l.ArchivedAt = l.ArchivedAt.UTC()
			}
		}
		if len(page.Rows) > pageSize {
			page.Rows = page.Rows[:pageSize]
			last := page.Rows[pageSize-1]
			next := leadCursor{ID: last.ID, Priority: last.Priority, Due: last.NextFollowupAt}
			if f.Queue == "due" {
				next.Cutoff = &page.AsOf
			}
			page.NextCursor, err = next.token(f, sc.staff)
		}
		return err
	})
	return page, err
}
