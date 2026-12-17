package work

import (
	"context"
	"slices"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/jackc/pgx/v5"
)

// Each child aggregate contributes one row. A job with multiple duties,
// tasks and crew members must count each task and visit exactly once.
const jobs = `WITH visible AS (
 SELECT CASE WHEN @all THEN p.lead_id::text END AS lead_id,p.id,p.job_number,p.name,p.site_address,p.service,c.name AS client_name,p.stage,
 p.created_at,p.stage_entered_at,p.version,p.held_at IS NOT NULL AS held,
 to_char(p.target_date,'YYYY-MM-DD') AS target_date,p.county,p.estimated_field_minutes,p.estimated_points,p.collected_points,
 t.open_tasks,t.next_due_at,t.overdue,t.due_now,t.upcoming,t.today,
 p.archived_at,CASE WHEN @coordinator THEN p.hold_reason END AS hold_reason,
 (SELECT count(*) FROM schedule_events e WHERE e.project_id=p.id AND e.status IN ('planned','confirmed')
  AND (@all OR EXISTS(SELECT FROM event_assignments a WHERE a.event_id=e.id AND a.staff_id=@actor))) AS open_visits
 FROM projects p JOIN clients c ON c.office_id=p.office_id AND c.id=p.client_id
 CROSS JOIN LATERAL (
 SELECT count(*) AS open_tasks,min(due_at) AS next_due_at,
 count(*) FILTER (WHERE due_at<transaction_timestamp()) AS overdue,
 count(*) FILTER (WHERE due_at=transaction_timestamp()) AS due_now,
 count(*) FILTER (WHERE due_at>transaction_timestamp()) AS upcoming,
 count(*) FILTER (WHERE (due_at AT TIME ZONE @zone)::date=(transaction_timestamp() AT TIME ZONE @zone)::date) AS today
 FROM tasks WHERE project_id=p.id AND status IN ('open','in_progress') AND (@all OR assignee_id=@actor)
 ) t
 WHERE p.office_id=@office AND (p.archived_at IS NOT NULL)=@archive AND (@all OR EXISTS(
 SELECT FROM project_assignments a WHERE a.project_id=p.id AND a.staff_id=@actor))
)`

const columns = `v.lead_id,v.id::text,v.job_number,v.name,v.site_address,v.service,v.client_name,v.stage,
 v.created_at,v.stage_entered_at,v.version,v.held,v.target_date,v.county,v.estimated_field_minutes,
 v.estimated_points,v.collected_points,v.open_tasks,v.next_due_at,v.archived_at,v.hold_reason,v.open_visits`

const matches = `, matched AS (
 SELECT v.* FROM visible v
 WHERE (@q='' OR strpos(lower(v.job_number),lower(@q))>0 OR strpos(lower(v.name),lower(@q))>0
 OR strpos(lower(v.site_address),lower(@q))>0 OR strpos(lower(v.client_name),lower(@q))>0
 OR EXISTS(SELECT FROM project_identifiers i WHERE i.project_id=v.id AND strpos(lower(i.job_number),lower(@q))>0))
 AND (@stage='' OR v.stage=@stage)
 AND (@hold='' OR v.held=(@hold='yes'))
 AND (@duty='' OR EXISTS(SELECT FROM project_assignments a WHERE a.project_id=v.id
 AND (@all OR a.staff_id=@actor) AND a.duty=@duty))
 AND (@due='' OR (@due='overdue' AND v.overdue>0) OR (@due='today' AND v.today>0)
 OR (@due='upcoming' AND v.upcoming>0))
)`

func validFilter(f Filter) bool {
	return slices.Contains([]string{"", "mine", "office", "archive"}, f.Queue) &&
		slices.Contains([]string{"", "yes", "no"}, f.Hold) &&
		slices.Contains([]string{"", "overdue", "today", "upcoming"}, f.Due) &&
		slices.Contains([]string{"", "manager", "researcher", "crew", "drafter", "checker"}, f.Duty) &&
		slices.Contains([]string{"", "quote", "research", "field", "drafting", "review", "delivered", "complete", "cancelled"}, f.Stage)
}

func (sc scope) args(all bool) pgx.NamedArgs {
	return pgx.NamedArgs{"office": sc.office, "actor": sc.staff, "zone": sc.zone, "all": all, "archive": false, "coordinator": sc.coordinator}
}

func (s *Store) Dashboard(ctx context.Context, hash [32]byte, f Filter) (Dashboard, error) {
	d := Dashboard{OfficeID: f.OfficeID}
	if f.Limit == 0 {
		f.Limit = pageSize
	}
	if !validFilter(f) || f.Limit < 1 || f.Limit > 100 {
		return d, access.ErrInvalid
	}
	err := s.read(ctx, hash, f.OfficeID, false, func(sc scope) error {
		if f.Queue == "" {
			f.Queue = "mine"
			if !sc.employee {
				f.Queue = "office"
			}
		}
		if (f.Queue != "mine" && !sc.coordinator) || (f.Queue == "mine" && !sc.employee) {
			return access.ErrForbidden
		}
		offset, err := pageOffset(f, sc.staff, "dashboard")
		if err != nil {
			return err
		}
		args := sc.args(f.Queue != "mine")
		args["archive"] = f.Queue == "archive"
		args["q"], args["stage"], args["hold"], args["duty"], args["due"] = f.Q, f.Stage, f.Hold, f.Duty, f.Due
		err = sc.tx.QueryRow(ctx, jobs+matches+`
 SELECT transaction_timestamp(),count(*),coalesce(sum(overdue),0)::bigint,
 coalesce(sum(due_now),0)::bigint,coalesce(sum(upcoming),0)::bigint,
 count(*) FILTER (WHERE held),coalesce(sum(open_visits),0)::bigint
 FROM matched`, args).Scan(&d.AsOf, &d.Total, &d.Overdue, &d.DueNow, &d.Upcoming, &d.HeldCount, &d.OpenVisits)
		if err != nil {
			return err
		}
		args["offset"] = int64(offset)
		args["limit"] = f.Limit
		d.Rows, err = collect[Job](ctx, sc.tx, jobs+matches+" SELECT "+columns+`
 FROM matched v ORDER BY v.job_number,v.id LIMIT @limit OFFSET @offset`, args)
		if err != nil {
			return err
		}
		if int(offset)+len(d.Rows) < d.Total {
			d.NextCursor = pageToken(f, sc.staff, "dashboard", offset+uint32(f.Limit))
		}
		if f.Queue == "archive" {
			d.Recent = []Job{}
			return nil
		}
		d.Recent, err = collect[Job](ctx, sc.tx, jobs+" SELECT "+columns+`
 FROM visible v JOIN recent_projects r ON r.project_id=v.id
 WHERE r.staff_id=@actor AND r.office_id=@office ORDER BY r.viewed_at DESC,v.id LIMIT 10`, sc.args(sc.coordinator))
		if err == nil {
			err = sc.agenda(ctx, &d, f.Queue == "office")
		}
		if err == nil && sc.employee {
			d.PersonalEffort, err = sc.effortTotals(ctx, "")
		}
		if err == nil && f.Queue == "office" {
			return sc.leadPreview(ctx, &d)
		}
		return err
	})
	return d, err
}

func (s *Store) Project(ctx context.Context, hash [32]byte, office, id string) (Detail, error) {
	var d Detail
	err := s.read(ctx, hash, office, false, func(sc scope) error {
		args := sc.args(sc.coordinator)
		args["project"] = id
		result, err := collect[Job](ctx, sc.tx, jobs+" SELECT "+columns+" FROM visible v WHERE v.id=@project", args)
		if err != nil {
			return err
		}
		if len(result) != 1 {
			return access.ErrNotFound
		}
		d.Job = result[0]
		d.Visits, err = sc.projectVisits(ctx, id)
		if err != nil {
			return err
		}
		if d.Job.Stage != "quote" {
			d.Production, err = production.Read(ctx, sc.tx, id)
			if err != nil {
				return err
			}
		}
		if sc.coordinator {
			d.Proposals, err = sc.proposals(ctx, id)
			if err != nil {
				return err
			}
		}
		// The project lookup already enforces assignment for employees.
		// Count exactly the versions visible in the corresponding lists.
		err = sc.tx.QueryRow(ctx, `SELECT count(*) FROM documents d JOIN document_versions v ON v.document_id=d.id
 WHERE d.office_id=$1 AND d.project_id=$2 AND v.retired_at IS NULL
 AND (d.category='operational' OR ($3 AND d.category='proposal') OR ($4 AND d.category='billing'))`, office, id, sc.coordinator, sc.billing).Scan(&d.DocumentVersionCount)
		if err != nil {
			return err
		}
		d.Assignments, err = collect[Assigned](ctx, sc.tx, `SELECT a.staff_id::text,s.display_name,a.duty
 FROM project_assignments a JOIN staff s ON s.id=a.staff_id
 WHERE a.project_id=$1 ORDER BY s.display_name,s.id,a.duty`, id)
		if err != nil {
			return err
		}
		if err = sc.projectEffort(ctx, &d); err != nil {
			return err
		}
		d.Tasks, err = collect[Task](ctx, sc.tx, `SELECT id::text,title,status,assignee_id::text,due_at
 FROM tasks WHERE project_id=$1 AND ($2 OR assignee_id=$3)
 ORDER BY status IN ('done','cancelled'),due_at NULLS LAST,id`, id, sc.coordinator, sc.staff)
		if err != nil {
			return err
		}
		d.History, err = collect[StageEvent](ctx, sc.tx, `SELECT stage,occurred_at FROM (
 SELECT version,stage,occurred_at,lag(stage) OVER (ORDER BY version) AS prior_stage
 FROM project_history WHERE project_id=$1
 ) changes WHERE stage IS DISTINCT FROM prior_stage ORDER BY version`, id)
		return err
	})
	return d, err
}
