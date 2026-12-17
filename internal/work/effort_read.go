package work

import (
	"context"
	"errors"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/jackc/pgx/v5"
)

type TimeEntry struct {
	ID         string     `json:"id"`
	Activity   string     `json:"activity"`
	StartedAt  time.Time  `json:"startedAt"`
	EndedAt    time.Time  `json:"endedAt"`
	Minutes    int64      `json:"minutes"`
	Billable   bool       `json:"billable"`
	Note       *string    `json:"note,omitempty"`
	VoidedAt   *time.Time `json:"voidedAt,omitempty"`
	VoidReason *string    `json:"voidReason,omitempty"`
	ReplacesID *string    `json:"replacesId,omitempty"`
}

type BillableEffort struct {
	BillableMinutes      int64 `json:"billableMinutes"`
	BillableFieldMinutes int64 `json:"billableFieldMinutes"`
}

type EffortTotals struct {
	BillableEffort
	WorkedMinutes int64            `json:"workedMinutes"`
	FieldMinutes  int64            `json:"fieldMinutes"`
	TravelMinutes int64            `json:"travelMinutes"`
	ByActivity    map[string]int64 `json:"byActivity"`
}

const elapsedMinutes = "(extract(epoch FROM (e.ended_at-e.started_at))/60)::bigint"

// Dashboard personal totals cover active assignments in this office. A
// coordinator's project totals include all workers but never their notes.
func (sc scope) effortTotals(ctx context.Context, project string) (*EffortTotals, error) {
	rows, err := sc.tx.Query(ctx, `SELECT e.activity,e.billable,sum(`+elapsedMinutes+`)::bigint
        FROM time_entries e JOIN projects p ON p.office_id=e.office_id AND p.id=e.project_id
        WHERE e.office_id=$1 AND p.archived_at IS NULL AND e.voided_at IS NULL
        AND ($2='' OR e.project_id=NULLIF($2,'')::uuid)
        AND ($3 OR (e.staff_id=$4 AND EXISTS(SELECT FROM project_assignments a
            WHERE a.office_id=e.office_id AND a.project_id=e.project_id AND a.staff_id=e.staff_id)))
        GROUP BY e.activity,e.billable`, sc.office, project, project != "" && sc.coordinator, sc.staff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	totals := &EffortTotals{ByActivity: map[string]int64{}}
	for rows.Next() {
		var activity string
		var billable bool
		var minutes int64
		if err := rows.Scan(&activity, &billable, &minutes); err != nil {
			return nil, err
		}
		totals.ByActivity[activity] += minutes
		totals.WorkedMinutes += minutes
		if billable {
			totals.BillableMinutes += minutes
			if activity == "field" {
				totals.BillableFieldMinutes += minutes
			}
		}
	}
	totals.FieldMinutes = totals.ByActivity["field"]
	totals.TravelMinutes = totals.ByActivity["travel"]
	return totals, rows.Err()
}

func (sc scope) projectEffort(ctx context.Context, d *Detail) error {
	var err error
	d.Effort, err = sc.effortTotals(ctx, d.Job.ID)
	if err != nil || !sc.employee {
		return err
	}
	for _, a := range d.Assignments {
		if a.StaffID == sc.staff {
			d.TimeEntries, err = collect[TimeEntry](ctx, sc.tx, `SELECT e.id::text,e.activity,e.started_at,
                e.ended_at,`+elapsedMinutes+`,e.billable,e.note,e.voided_at,e.void_reason,e.replaces_id::text
                FROM time_entries e WHERE e.office_id=$1 AND e.project_id=$2 AND e.staff_id=$3
                ORDER BY e.started_at DESC,e.id`, sc.office, d.Job.ID, sc.staff)
			return err
		}
	}
	return nil
}

// Billable reads use their own projection and grant. Never load private notes,
// other activity totals or worker identities for the billing interface.
func (s *Store) Billable(ctx context.Context, hash [32]byte, office, project string) (BillableEffort, error) {
	var result BillableEffort
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := postgres.New(tx).Current(ctx, hash)
		if err != nil {
			return err
		}
		if !p.Allows(office, "billing.read") {
			return access.ErrForbidden
		}
		err = tx.QueryRow(ctx, `SELECT coalesce(sum(`+elapsedMinutes+`),0)::bigint,
            coalesce(sum(`+elapsedMinutes+`) FILTER(WHERE e.activity='field'),0)::bigint
            FROM projects p LEFT JOIN time_entries e ON e.office_id=p.office_id AND e.project_id=p.id
                AND e.voided_at IS NULL AND e.billable
            WHERE p.office_id=$1 AND p.id=$2 AND p.archived_at IS NULL GROUP BY p.id`, office, project).
			Scan(&result.BillableMinutes, &result.BillableFieldMinutes)
		if errors.Is(err, pgx.ErrNoRows) {
			return access.ErrNotFound
		}
		return err
	})
	return result, err
}
