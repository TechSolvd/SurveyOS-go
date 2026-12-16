package httpapi

import (
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/stretchr/testify/require"
)

func TestProposalPayload(t *testing.T) {
	const terms = `{"recipient":"Taylor","scope":"survey","deliverables":"plat","timeline":"two weeks","fee":"25.20","deposit":"3.00","validUntil":"2030-10-10"}`
	for action, prefix := range map[string]string{
		"proposal.draft": `{"id":"project","input":{"terms":`,
		"project.create": `{"input":{"name":"Lot","proposal":true,"clientId":"client","siteAddress":"North","service":"survey","terms":`,
	} {
		decode := func(value string) error {
			_, err := decodeCommand(action, []byte(prefix+value+"}}"))
			return err
		}
		require.NoError(t, decode(terms))
		for _, replacement := range []string{
			`"fee":null`,
			`"Fee":"1"`,
			`"fee":1`,
			`"fee":"1","f\u0065e":"2"`,
			`"fee":"1","exclusions":null`,
			`"fee":"1","status":"accepted"`,
			`"fee":"1","jobNumber":"260001"`,
			`"assumptions":"missing fee"`,
		} {
			require.ErrorIs(t, decode(strings.Replace(terms, `"fee":"25.20"`, replacement, 1)), access.ErrInvalid, replacement)
		}
	}
	const target = `{"id":"project","childId":"revision","input":`
	for _, test := range []struct{ action, body string }{
		{"proposal.send", target + `{"sentAt":"2030-01-01T00:00:00Z"}}`},
		{"proposal.decide", target + `{"outcome":"accepted","decisionMaker":"Taylor","decidedAt":"2029-01-01T00:00:00Z"}}`},
		{"proposal.decide", target + `{"outcome":"accepted","decisionMaker":"Taylor","decidedAt":"2029-01-01T00:00:00Z","evidenceVersionId":"evidence","recordedBy":"other"}}`},
		{"project.stage", target + `{"stage":"review"}}`},
	} {
		_, err := decodeCommand(test.action, []byte(test.body))
		require.ErrorIs(t, err, access.ErrInvalid, test.action)
	}
}
