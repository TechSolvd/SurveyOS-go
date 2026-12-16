package work

import (
	"context"
	"slices"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

func visitInstant(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t, err == nil && deadline.MatchString(raw) && t.Year() > 0 && t.UTC().Year() > 0 && t.UTC().Year() <= 9999
}

// commandDigest sorts a private copy of the crew before validation.
func validVisit(in Input) bool {
	if !nonBlank(in.Title) || len(in.StaffIDs) == 0 ||
		(in.Location != "" && !nonBlank(in.Location)) || (in.Notes != "" && !nonBlank(in.Notes)) ||
		!slices.Contains([]string{"field", "research", "drafting", "review", "meeting", "delivery", "travel", "other"}, in.Activity) {
		return false
	}
	for i, id := range in.StaffIDs {
		if !commandID(id) || (i > 0 && id == in.StaffIDs[i-1]) {
			return false
		}
	}
	start, okStart := visitInstant(in.StartsAt)
	end, okEnd := visitInstant(in.EndsAt)
	if !okStart || !okEnd || !end.After(start) {
		return false
	}
	midnight := func(t time.Time) bool {
		return t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0
	}
	return !in.AllDay || (midnight(start) && midnight(end) && start.AddDate(0, 0, 1).Format(time.DateOnly) == end.Format(time.DateOnly))
}

// Validate the supplied wall clock against the same office zone used for
// deadlines. Both offsets in a fold can round-trip, no offset in a gap can.
func (w *writer) visitTimes(ctx context.Context) (time.Time, time.Time, error) {
	in := w.Input
	var active, valid bool
	err := w.tx.QueryRow(ctx, `SELECT p.stage <> 'quote',
		($3::text::timestamptz AT TIME ZONE o.time_zone)=$3::text::timestamp AND
		($4::text::timestamptz AT TIME ZONE o.time_zone)=$4::text::timestamp
		FROM projects p JOIN offices o ON p.office_id=o.id WHERE p.office_id=$1 AND p.id=$2`,
		w.OfficeID, w.ID, in.StartsAt, in.EndsAt).Scan(&active, &valid)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !active {
		return time.Time{}, time.Time{}, access.ErrConflict
	}
	if !valid {
		return time.Time{}, time.Time{}, access.ErrInvalid
	}
	start, _ := visitInstant(in.StartsAt)
	end, _ := visitInstant(in.EndsAt)
	return start, end, nil
}

// The staff rows are locked across every office. Run the overlap check in
// a fresh statement after acquiring those locks and the project lock.
func (w *writer) checkCrew(ctx context.Context, crew []string, start, end time.Time) error {
	if len(crew) == 0 {
		return access.ErrConflict
	}
	tag, err := w.tx.Exec(ctx, `SELECT DISTINCT a.staff_id FROM project_assignments a JOIN employee_scope e
		ON e.staff_id=a.staff_id AND e.office_id=a.office_id
		WHERE a.office_id=$1 AND a.project_id=$2 AND a.staff_id=ANY($3::text[]::uuid[])
		AND e.role_code='employee' AND e.permission_code='dashboard.read'`, w.OfficeID, w.ID, crew)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(crew)) {
		return access.ErrNotFound
	}
	for _, id := range crew {
		if !slices.Contains(w.lockedCrew, id) {
			return access.ErrStale
		}
	}
	tag, err = w.tx.Exec(ctx, `SELECT 1 FROM event_assignments a JOIN schedule_events e ON e.id=a.event_id
		WHERE a.staff_id=ANY($1::text[]::uuid[]) AND e.status IN ('planned','confirmed')
		AND e.id IS DISTINCT FROM NULLIF($2,'')::uuid
		AND e.starts_at<$4 AND e.ends_at>$3 LIMIT 1`, crew, w.ChildID, start, end)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 0 {
		return access.ErrConflict
	}
	return nil
}

func (w *writer) changeVisit(ctx context.Context) error {
	in := w.Input
	id := w.ChildID
	if id != "" {
		var status string
		var current []string
		var start, end time.Time
		err := w.tx.QueryRow(ctx, `SELECT status,starts_at,ends_at,
			ARRAY(SELECT staff_id::text FROM event_assignments WHERE event_id=e.id ORDER BY staff_id)
			FROM schedule_events e WHERE project_id=$1 AND id=$2 FOR UPDATE`, w.ID, id).Scan(&status, &start, &end, &current)
		if err != nil {
			return err
		}
		if (status != "planned" && status != "confirmed") || status == in.Status {
			return access.ErrConflict
		}
		for _, staff := range current {
			if !slices.Contains(w.lockedCrew, staff) {
				return access.ErrStale
			}
		}
		w.facts["previousCrew"] = current
		if w.Action == "visit.status" {
			if in.Status != "cancelled" {
				if err = w.checkCrew(ctx, current, start, end); err != nil {
					return err
				}
			}
			w.facts["visitId"], w.facts["status"] = id, in.Status
			_, err = w.tx.Exec(ctx, `UPDATE schedule_events SET status=$3,version=version+1 WHERE project_id=$1 AND id=$2`, w.ID, id, in.Status)
			return err
		}
	}
	start, end, err := w.visitTimes(ctx)
	if err != nil {
		return err
	}
	if err = w.checkCrew(ctx, in.StaffIDs, start, end); err != nil {
		return err
	}
	if id == "" {
		err = w.tx.QueryRow(ctx, `INSERT INTO schedule_events(project_id,title,kind,starts_at,ends_at,all_day,location,notes)
			VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,'')) RETURNING id::text`, w.ID, in.Title, in.Activity, start, end, in.AllDay, in.Location, in.Notes).Scan(&id)
	} else {
		_, err = w.tx.Exec(ctx, `UPDATE schedule_events SET title=$2,kind=$3,starts_at=$4,ends_at=$5,all_day=$6,
			location=NULLIF($7,''),notes=NULLIF($8,''),status='planned',version=version+1 WHERE project_id=$1 AND id=$9`,
			w.ID, in.Title, in.Activity, start, end, in.AllDay, in.Location, in.Notes, id)
		if err == nil {
			_, err = w.tx.Exec(ctx, `DELETE FROM event_assignments WHERE event_id=$1`, id)
		}
	}
	if err != nil {
		return err
	}
	w.facts["visitId"], w.facts["crew"], w.facts["status"] = id, in.StaffIDs, "planned"
	_, err = w.tx.Exec(ctx, `INSERT INTO event_assignments(event_id,staff_id) SELECT $1,unnest($2::text[]::uuid[])`, id, in.StaffIDs)
	return err
}
