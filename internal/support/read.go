package support

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Issue struct {
	ArchivedStaffIDs *[]string     `json:"archivedStaffIds,omitempty"`
	ID               string        `json:"id"`
	ProjectID        *string       `json:"projectId,omitempty"`
	JobNumber        *string       `json:"jobNumber,omitempty"`
	ReportedBy       string        `json:"reportedBy"`
	ReporterName     string        `json:"reporterName"`
	ReportedAt       time.Time     `json:"reportedAt"`
	Module           string        `json:"module"`
	Kind             string        `json:"kind"`
	Priority         string        `json:"priority"`
	Title            string        `json:"title"`
	Description      string        `json:"description"`
	Reproduction     *string       `json:"reproduction,omitempty"`
	Expected         *string       `json:"expected,omitempty"`
	Actual           *string       `json:"actual,omitempty"`
	AssigneeID       *string       `json:"assigneeId,omitempty"`
	AssigneeName     *string       `json:"assigneeName,omitempty"`
	Status           string        `json:"status"`
	Resolution       *string       `json:"resolution,omitempty"`
	Version          int64         `json:"version"`
	History          []IssueChange `json:"history"`
}
type IssueChange struct {
	Version    int64     `json:"version"`
	Status     string    `json:"status"`
	AssigneeID *string   `json:"assigneeId,omitempty"`
	Resolution *string   `json:"resolution,omitempty"`
	ChangedAt  time.Time `json:"changedAt"`
}
type Page struct {
	Rows        []Issue `json:"rows"`
	Total       int     `json:"total"`
	ActiveCount int     `json:"activeCount"`
	NextCursor  string  `json:"nextCursor,omitempty"`
}

// Scope both totals and rows before paging. Assignment and role joins
// use EXISTS to avoid counting the same issue for each duty or role.
func List(ctx context.Context, tx pgx.Tx, office, actor string, coordinator bool, project, queue string, offset, limit int) (Page, error) {
	var page Page
	const visible = ` FROM issues i
		LEFT JOIN projects p ON p.office_id=i.office_id AND p.id=i.project_id
		JOIN staff reporter ON reporter.id=i.reported_by
		LEFT JOIN staff owner ON owner.id=i.assignee_id
		WHERE i.office_id=@office AND (@project='' OR i.project_id=NULLIF(@project,'')::uuid)
		AND (i.project_id IS NULL OR (p.id IS NOT NULL AND (@all OR p.archived_at IS NULL)))
		AND (@all OR (i.reported_by=@actor AND (i.project_id IS NULL OR EXISTS
			(SELECT FROM project_assignments a WHERE a.project_id=i.project_id AND a.office_id=i.office_id AND a.staff_id=@actor))))`
	const active = "i.status IN ('open','in_progress')"
	const matched = "(@queue='all' OR (@queue='active')=(" + active + "))"
	args := pgx.NamedArgs{"office": office, "actor": actor, "all": coordinator, "project": project, "queue": queue}
	err := tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE "+matched+"), count(*) FILTER (WHERE "+active+")"+visible, args).Scan(&page.Total, &page.ActiveCount)
	if err != nil {
		return Page{}, err
	}
	args["limit"], args["offset"] = limit, offset
	rows, err := tx.Query(ctx, `SELECT CASE WHEN @all AND p.archived_at IS NOT NULL THEN ARRAY(
        SELECT DISTINCT a.staff_id::text FROM project_assignments a
        WHERE a.office_id=i.office_id AND a.project_id=i.project_id ORDER BY 1) END,
        i.id::text,i.project_id::text,p.job_number,i.reported_by::text,reporter.display_name,i.reported_at,
		i.module,i.kind,i.priority,i.title,i.description,i.reproduction,i.expected,i.actual,i.assignee_id::text,owner.display_name,
		i.status,i.resolution,i.version,
		(SELECT jsonb_agg(jsonb_build_object('version',h.version,'status',h.status,'assigneeId',h.assignee_id,
			'resolution',h.resolution,'changedAt',h.changed_at) ORDER BY h.version)
		 FROM issue_changes h WHERE h.issue_id=i.id)`+visible+" AND "+matched+`
		ORDER BY i.status IN ('open','in_progress') DESC,
		array_position(ARRAY['urgent','high','normal','low'],i.priority), i.reported_at DESC,i.id
		LIMIT @limit OFFSET @offset`, args)
	if err != nil {
		return Page{}, err
	}
	page.Rows, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Issue])
	return page, err
}
