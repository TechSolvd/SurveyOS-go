package work

import (
	"context"
	"strings"
	"unicode"

	"github.com/TechSolvd/SurveyOS-go/internal/access"

	"github.com/TechSolvd/SurveyOS-go/internal/directory"
)

func (w *writer) lockClient(ctx context.Context, id string) error {
	return directory.LockClient(ctx, w.tx, w.OfficeID, id)
}

func (w *writer) changeClient(ctx context.Context) (Result, error) {
	// Reject invalid new writes only after allowing a matching E2 receipt to replay.
	if strings.IndexFunc(w.Input.Email, unicode.IsSpace) >= 0 {
		return Result{}, access.ErrInvalid
	}
	in := w.Input
	change := directory.Change{
		OfficeID: w.OfficeID, Action: w.Action, ID: w.ID, ChildID: w.ChildID, Version: w.Version,
		Kind: in.Kind, Name: in.Name, BillingAddress: in.BillingAddress,
		Email: in.Email, Phone: in.Phone, Primary: in.Primary,
	}
	client, err := change.Apply(ctx, w.tx, w.facts)
	return Result{ID: client.ID, Version: client.Version}, err
}
