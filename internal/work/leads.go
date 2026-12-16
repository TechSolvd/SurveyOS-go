package work

import (
	"context"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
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
	openLeads = "l.archived_at IS NULL AND l.status NOT IN ('lost','converted')"
	dueLeads  = openLeads + " AND l.next_followup_at IS NOT NULL AND l.next_followup_at<=transaction_timestamp()"
	leadOrder = " ORDER BY CASE l.priority WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END,l.next_followup_at NULLS LAST,l.id"
)

func (sc scope) leadPreview(ctx context.Context, d *Dashboard) error {
	var count int
	const from = " FROM leads l WHERE l.office_id=$1 AND " + dueLeads
	if err := sc.tx.QueryRow(ctx, "SELECT count(*)"+from, sc.office).Scan(&count); err != nil {
		return err
	}
	d.DueLeadCount = &count
	var err error
	d.LeadReminders, err = collect[LeadReminder](ctx, sc.tx, "SELECT l.id::text,l.prospect_name,l.service,l.priority,l.next_followup_at"+from+leadOrder+" LIMIT 5", sc.office)
	return err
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
		offset, err := pageOffset(f, sc.staff, "leads")
		if err != nil {
			return err
		}
		where := " WHERE l.office_id=$1 AND " + predicate
		if err = sc.tx.QueryRow(ctx, "SELECT transaction_timestamp(),count(*) FROM leads l"+where, sc.office).Scan(&page.AsOf, &page.Total); err != nil {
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
 LEFT JOIN projects p ON p.office_id=l.office_id AND p.lead_id=l.id`+where+leadOrder+" LIMIT $2 OFFSET $3", sc.office, pageSize, int64(offset))
		if err == nil && int(offset)+len(page.Rows) < page.Total {
			page.NextCursor = pageToken(f, sc.staff, "leads", offset+pageSize)
		}
		return err
	})
	return page, err
}
