package work

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVisitValidation(t *testing.T) {
	one, two := uuid.NewString(), uuid.NewString()
	project := Result{ID: uuid.NewString(), Version: 1}
	visit := workCommand(uuid.NewString(), "visit.create", project, "", Input{
		Title: "Boundary", Activity: "field", StartsAt: "2027-03-14T00:00:00-05:00", EndsAt: "2027-03-15T00:00:00-04:00",
		AllDay: true, StaffIDs: []string{two, one},
	})
	digest, err := commandDigest(visit)
	require.NoError(t, err)
	require.Equal(t, []string{two, one}, visit.Input.StaffIDs)
	visit.Input.StaffIDs = []string{one, two}
	reordered, err := commandDigest(visit)
	require.NoError(t, err)
	require.Equal(t, digest, reordered)
	for _, edit := range []func(*Input){
		func(in *Input) { in.StaffIDs = nil },
		func(in *Input) { in.StaffIDs = []string{one, two, one} },
		func(in *Input) { in.StaffIDs = []string{"not a worker"} },
		func(in *Input) { in.Title = " " },
		func(in *Input) { in.Activity = "unrecognized" },
		func(in *Input) { in.StartsAt = "2027-03-14T00:00:00" },
		func(in *Input) { in.StartsAt = "2027-03-14T00:00:00-25:00" },
		func(in *Input) { in.EndsAt = in.StartsAt },
		func(in *Input) { in.EndsAt = "2027-03-15T01:00:00-04:00" },
		func(in *Input) { in.EndsAt = "2027-03-16T00:00:00-04:00" },
	} {
		bad := visit
		edit(&bad.Input)
		_, err := commandDigest(bad)
		require.ErrorIs(t, err, access.ErrInvalid)
	}
}
