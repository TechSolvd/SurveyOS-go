package work

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestTimeCommand(t *testing.T) {
	minutes := int32(45)
	valid := Input{Activity: "travel", StartedAt: "2024-03-10T01:45:00-05:00", Minutes: &minutes, Billable: true}
	cmd := workCommand(uuid.NewString(), "time.create", Result{ID: uuid.NewString(), Version: 1}, "", valid)
	digest, err := commandDigest(cmd)
	require.NoError(t, err)
	cmd.Input.StartedAt = "2024-03-10T06:45:00Z"
	normalized, err := commandDigest(cmd)
	require.NoError(t, err)
	require.Equal(t, digest, normalized)
	for _, alter := range []func(*Input){
		func(in *Input) { in.StartedAt = "" },
		func(in *Input) { in.Activity = "not_work" },
		func(in *Input) { in.StartedAt = "2024-03-10T01:45:01Z" },
		func(in *Input) { in.StartedAt = "2024-03-10T01:45:00.01Z" },
		func(in *Input) { in.Minutes = nil },
		func(in *Input) { in.Minutes = new(int32) },
		func(in *Input) { in.EndedAt = "2024-03-10T07:30:00Z" },
		func(in *Input) { in.Minutes = nil; in.EndedAt = in.StartedAt },
		func(in *Input) { in.Minutes = nil; in.EndedAt = "2024-03-10T03:00:01-04:00" },
		func(in *Input) { in.Note = "bad\x00note" },
	} {
		bad := cmd
		alter(&bad.Input)
		_, err := commandDigest(bad)
		require.ErrorIs(t, err, access.ErrInvalid)
	}
	cmd.Action = "time.correct"
	cmd.ChildID = uuid.NewString()
	_, err = commandDigest(cmd)
	require.ErrorIs(t, err, access.ErrInvalid)
	cmd.Input.Reason = "Correct activity"
	_, err = commandDigest(cmd)
	require.NoError(t, err)
}
