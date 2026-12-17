package work

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

func validStageChange(from string, in Input) bool {
	if in.Stage == "cancelled" {
		return in.Reason != "" && in.Outcome == "" && from != "delivered" && from != "complete" && from != "cancelled"
	}
	if from == "review" {
		return (in.Stage == "delivered" && in.Outcome == "approved") ||
			(in.Stage == "drafting" && in.Outcome == "rework" && in.Reason != "")
	}
	if in.Outcome != "" {
		return false
	}
	switch from {
	case "research":
		return in.Stage == "field" || (in.Stage == "drafting" && in.Reason != "")
	case "field":
		return in.Stage == "drafting"
	case "drafting":
		return in.Stage == "review"
	case "delivered":
		return in.Stage == "complete"
	}
	return false
}

func (w *writer) transition(ctx context.Context) error {
	var from string
	var openWork bool
	err := w.tx.QueryRow(ctx, `SELECT stage, EXISTS(SELECT FROM tasks WHERE project_id=p.id AND status IN ('open','in_progress'))
        OR EXISTS(SELECT FROM schedule_events WHERE project_id=p.id AND status IN ('planned','confirmed'))
        FROM projects p WHERE office_id=$1 AND id=$2`, w.OfficeID, w.ID).Scan(&from, &openWork)
	if err != nil {
		return err
	}
	in := w.Input
	if !validStageChange(from, in) || (openWork && (in.Stage == "cancelled" || in.Stage == "complete")) {
		return access.ErrConflict
	}
	if in.Stage == "cancelled" {
		if err = w.supersede(ctx, w.ID); err != nil {
			return err
		}
	}
	switch in.Outcome {
	case "approved":
		w.facts["review_outcome"] = "approved_for_delivery"
	case "rework":
		w.facts["review_outcome"] = "returned_for_rework"
	}
	return w.setStage(ctx, in.Stage)
}

func (w *writer) setStage(ctx context.Context, stage string) error {
	tag, err := w.tx.Exec(ctx, `UPDATE projects SET stage=$3,stage_entered_at=statement_timestamp(),
        held_at=CASE WHEN $3 <> 'cancelled' THEN held_at END,
        hold_reason=CASE WHEN $3 <> 'cancelled' THEN hold_reason END
        WHERE office_id=$1 AND id=$2 AND version=$4`, w.OfficeID, w.ID, stage, w.Version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return access.ErrStale
	}
	w.facts["stage"] = stage
	return nil
}
