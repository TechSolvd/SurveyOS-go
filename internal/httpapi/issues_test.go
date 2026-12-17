package httpapi

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/stretchr/testify/require"
)

func TestIssueReportAllowlist(t *testing.T) {
	const report = `{"input":{"kind":"bug","title":"Labels","description":"Missing","priority":"low","module":"Dashboard"`
	cmd, err := decodeCommand("issue.create", []byte(report+"}}"))
	require.NoError(t, err)
	require.Equal(t, "Dashboard", cmd.Input.Module)
	for _, member := range []string{`"url":"https://example.invalid"`, `"module":"Other"`, `"session":"private"`, `"reporterId":"spoof"`, `"clientId":"client"`, `"attachment":"data"`, `"resolution":"test"`, `"expected":null`, `"Actual":"unknown"`} {
		_, err := decodeCommand("issue.create", []byte(report+","+member+"}}"))
		require.ErrorIs(t, err, access.ErrInvalid, member)
	}
}
