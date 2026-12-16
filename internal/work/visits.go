package work

import (
	"context"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

type Visit struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	JobNumber string    `json:"jobNumber"`
	Title     string    `json:"title"`
	Activity  string    `json:"activity"`
	Status    string    `json:"status"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	AllDay    bool      `json:"allDay"`
	Location  *string   `json:"location,omitempty"`
	Notes     *string   `json:"notes,omitempty"`
	StaffIDs  []string  `json:"staffIds"`
	Held      bool      `json:"held"`
}

type VisitPage struct {
	Rows       []Visit `json:"rows"`
	Total      int     `json:"total"`
	NextCursor string  `json:"nextCursor,omitempty"`
}

const visitColumns = `e.id::text,p.id::text,p.job_number,e.title,e.kind,e.status,e.starts_at,e.ends_at,e.all_day,
	e.location,CASE WHEN @private THEN e.notes END,
	ARRAY(SELECT staff_id::text FROM event_assignments WHERE event_id=e.id ORDER BY staff_id),p.held_at IS NOT NULL`

const visibleVisits = ` FROM schedule_events e JOIN projects p ON p.id=e.project_id
	WHERE p.office_id=@office AND p.archived_at IS NULL
	AND (@all OR (EXISTS(SELECT FROM event_assignments a WHERE a.event_id=e.id AND a.staff_id=@actor)
	AND EXISTS(SELECT FROM project_assignments d WHERE d.project_id=p.id AND d.staff_id=@actor)))`

const orderedVisits = " ORDER BY e.starts_at,e.id"

func (sc scope) visitArgs(all bool) pgx.NamedArgs {
	args := sc.args(all)
	args["private"] = sc.coordinator
	return args
}

func (sc scope) projectVisits(ctx context.Context, id string) ([]Visit, error) {
	args := sc.visitArgs(sc.coordinator)
	args["project"] = id
	return collect[Visit](ctx, sc.tx, "SELECT "+visitColumns+visibleVisits+" AND p.id=@project"+orderedVisits, args)
}

func (sc scope) agenda(ctx context.Context, d *Dashboard, all bool) error {
	const upcoming = "SELECT " + visitColumns + visibleVisits + " AND e.status IN ('planned','confirmed')"
	args := sc.visitArgs(all)
	var err error
	d.OngoingVisits, err = collect[Visit](ctx, sc.tx, upcoming+`
		AND e.starts_at<=transaction_timestamp() AND e.ends_at>transaction_timestamp()`+orderedVisits, args)
	if err != nil {
		return err
	}
	next, err := collect[Visit](ctx, sc.tx, upcoming+" AND e.starts_at>transaction_timestamp()"+orderedVisits+" LIMIT 1", args)
	if len(next) > 0 {
		d.NextVisit = &next[0]
	}
	return err
}

func (s *Store) Visits(ctx context.Context, hash [32]byte, f Filter) (VisitPage, error) {
	var page VisitPage
	if f.Limit == 0 {
		f.Limit = pageSize
	}
	if f.Limit < 1 || f.Limit > 100 || (f.ProjectID != "" && !commandID(f.ProjectID)) {
		return page, access.ErrInvalid
	}
	from, okFrom := visitInstant(f.From)
	until, okUntil := visitInstant(f.Until)
	if (f.From != "" && !okFrom) || (f.Until != "" && !okUntil) || (okFrom && okUntil && !from.Before(until)) {
		return page, access.ErrInvalid
	}
	err := s.read(ctx, hash, f.OfficeID, false, func(sc scope) error {
		if f.Queue == "" {
			f.Queue = "mine"
			if !sc.employee {
				f.Queue = "office"
			}
		}
		switch f.Queue {
		case "mine":
			if !sc.employee {
				return access.ErrForbidden
			}
		case "office", "unstaffed":
			if !sc.coordinator {
				return access.ErrForbidden
			}
		default:
			return access.ErrInvalid
		}
		offset, err := pageOffset(f, sc.staff, "visits")
		if err != nil {
			return err
		}
		args := sc.visitArgs(f.Queue != "mine")
		args["project"], args["from"], args["until"], args["unstaffed"] = f.ProjectID, f.From, f.Until, f.Queue == "unstaffed"
		const filtered = visibleVisits + `
			AND (@project='' OR p.id=NULLIF(@project,'')::uuid)
			AND (@from='' OR e.ends_at>NULLIF(@from,'')::timestamptz)
			AND (@until='' OR e.starts_at<NULLIF(@until,'')::timestamptz)
			AND (NOT @unstaffed OR (e.status='planned' AND NOT EXISTS
				(SELECT FROM event_assignments a WHERE a.event_id=e.id)))`
		err = sc.tx.QueryRow(ctx, "SELECT count(*)"+filtered, args).Scan(&page.Total)
		if err != nil {
			return err
		}
		args["limit"], args["offset"] = f.Limit, int64(offset)
		page.Rows, err = collect[Visit](ctx, sc.tx, "SELECT "+visitColumns+filtered+orderedVisits+" LIMIT @limit OFFSET @offset", args)
		if int(offset)+len(page.Rows) < page.Total {
			page.NextCursor = pageToken(f, sc.staff, "visits", offset+uint32(f.Limit))
		}
		return err
	})
	return page, err
}
