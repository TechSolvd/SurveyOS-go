package work

import (
	"context"
	"encoding/binary"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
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
		args := sc.visitArgs(f.Queue != "mine")
		// Resume strictly after the previous row even if it has been archived.
		// PostgreSQL timestamps preserve microseconds. The UUID breaks ties.
		after := ""
		if f.Cursor != "" {
			pos, err := readPosition(f, sc.staff, "visits", 8+16)
			if err != nil {
				return err
			}
			args["lastStart"] = time.UnixMicro(int64(binary.BigEndian.Uint64(pos))).UTC()
			args["lastID"] = uuid.UUID(pos[8:]).String()
			after = " AND (e.starts_at,e.id) > (@lastStart,@lastID)"
		}
		args["project"], args["from"], args["until"], args["unstaffed"] = f.ProjectID, f.From, f.Until, f.Queue == "unstaffed"
		const filtered = visibleVisits + `
			AND (@project='' OR p.id=NULLIF(@project,'')::uuid)
			AND (@from='' OR e.ends_at>NULLIF(@from,'')::timestamptz)
			AND (@until='' OR e.starts_at<NULLIF(@until,'')::timestamptz)
			AND (NOT @unstaffed OR (e.status='planned' AND NOT EXISTS
				(SELECT FROM event_assignments a WHERE a.event_id=e.id)))`
		err := sc.tx.QueryRow(ctx, "SELECT count(*)"+filtered, args).Scan(&page.Total)
		if err != nil {
			return err
		}
		args["limit"] = f.Limit + 1
		page.Rows, err = collect[Visit](ctx, sc.tx, "SELECT "+visitColumns+filtered+after+orderedVisits+" LIMIT @limit", args)
		if err == nil && len(page.Rows) > f.Limit {
			page.Rows = page.Rows[:f.Limit]
			last := page.Rows[f.Limit-1]
			id, parseErr := uuid.Parse(last.ID)
			if parseErr != nil {
				return parseErr
			}
			pos := binary.BigEndian.AppendUint64(nil, uint64(last.StartsAt.UnixMicro()))
			page.NextCursor = signPosition(f, sc.staff, "visits", append(pos, id[:]...))
		}
		return err
	})
	return page, err
}
