package work

import (
	"context"
	"slices"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/support"
)

type IssuePage = support.Page

func (s *Store) Issues(ctx context.Context, hash [32]byte, f Filter) (IssuePage, error) {
	var page IssuePage
	if f.Queue == "" {
		f.Queue = "all"
	}
	if !slices.Contains([]string{"all", "active", "closed"}, f.Queue) || (f.ProjectID != "" && !commandID(f.ProjectID)) {
		return page, access.ErrInvalid
	}
	err := s.read(ctx, hash, f.OfficeID, false, func(sc scope) error {
		offset, err := pageOffset(f, sc.staff, "issues")
		if err != nil {
			return err
		}
		page, err = support.List(ctx, sc.tx, sc.office, sc.staff, sc.coordinator, f.ProjectID, f.Queue, int(offset), pageSize)
		if err == nil && int(offset)+len(page.Rows) < page.Total {
			page.NextCursor = pageToken(f, sc.staff, "issues", offset+pageSize)
		}
		return err
	})
	return page, err
}

func validIssue(in Input) bool {
	if !nonBlank(in.Title) || !nonBlank(in.Description) || !nonBlank(in.Module) || (in.ProjectID != "" && !commandID(in.ProjectID)) {
		return false
	}
	for _, v := range []string{in.Reproduction, in.Expected, in.Actual} {
		if v != "" && !nonBlank(v) {
			return false
		}
	}
	return slices.Contains([]string{"bug", "data", "question", "feature"}, in.Kind) &&
		slices.Contains([]string{"urgent", "high", "normal", "low"}, in.Priority)
}

func (w *writer) changeIssue(ctx context.Context, prior Result, replay bool) (Result, error) {
	in := w.Input
	change := support.Change{Office: w.OfficeID, Actor: w.actor, Action: w.Action, ID: w.ID, ProjectID: in.ProjectID,
		Version: w.Version, Coordinator: w.coordinator, Kind: in.Kind, Module: in.Module, Priority: in.Priority,
		Title: in.Title, Description: in.Description, Reproduction: in.Reproduction, Expected: in.Expected, Actual: in.Actual,
		AssigneeID: in.AssigneeID, PriorAssignee: w.issueOwner, Status: in.Status, Resolution: in.Resolution}
	result, err := change.Apply(ctx, w.tx, prior.ID)
	if err != nil {
		return Result{}, err
	}
	if replay {
		return prior, nil
	}
	w.facts = result.Facts
	return Result{ID: result.ID, Version: result.Version}, nil
}
