package work

import (
	"context"
	"slices"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/effort"
	"github.com/jackc/pgx/v5"
)

type RecordEffort func(context.Context, pgx.Tx, effort.Change) (string, error)

func timeAction(action string) bool {
	return action == "time.create" || action == "time.correct" || action == "time.void"
}

func minuteInstant(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t.UTC(), err == nil && t.Second() == 0 && t.Nanosecond() == 0
}

func (in Input) interval() (time.Time, time.Time, bool) {
	start, ok := minuteInstant(in.StartedAt)
	if !ok || (in.Minutes == nil) == (in.EndedAt == "") {
		return time.Time{}, time.Time{}, false
	}
	if in.Minutes != nil {
		// Compute elapsed minutes in UTC, including across offset changes.
		end := time.Unix(start.Unix()+int64(*in.Minutes)*60, 0).UTC()
		return start, end, *in.Minutes > 0 && end.Year() <= 9999
	}
	end, ok := minuteInstant(in.EndedAt)
	return start, end, ok && end.After(start)
}

func validTimeInput(action string, in Input) bool {
	if action != "time.create" && !nonBlank(in.Reason) {
		return false
	}
	if action == "time.void" {
		return true
	}
	_, _, valid := in.interval()
	return valid && (in.Note == "" || nonBlank(in.Note)) &&
		slices.Contains([]string{"field", "travel", "research", "drafting", "review", "administration", "client_contact", "rework", "other"}, in.Activity)
}

func (w *writer) changeTime(ctx context.Context) error {
	in := w.Input
	change := effort.Change{Office: w.OfficeID, Project: w.ID, Worker: w.actor, Original: w.ChildID, Reason: in.Reason}
	if w.Action != "time.void" {
		change.Start, change.End, _ = in.interval()
		change.Activity, change.Note, change.Billable = in.Activity, in.Note, in.Billable
	}
	id, err := w.recordEffort(ctx, w.tx, change)
	if id != "" {
		w.facts["entry"] = id
	}
	if w.ChildID != "" {
		w.facts["voided"] = w.ChildID
	}
	return err
}
