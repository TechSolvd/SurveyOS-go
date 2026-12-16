package work

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProposalTerms(t *testing.T) {
	terms := ProposalTerms{Recipient: "Customer", Scope: "Survey", Timeline: "May", Deliverables: "Plat", ValidUntil: "2030-01-01"}
	for _, tt := range []struct {
		fee, deposit string
		valid        bool
	}{
		{"0", "0.00", true}, {"1.2", "1.20", true}, {"09.10", "9.11", false}, {"-1", "0", false},
		{"1.000", "0", false}, {"1", "1.001", false}, {"1e3", "10", false}, {"1000000000000", "0", false},
		{"999999999999.99", "999999999999.99", true},
	} {
		terms.Fee, terms.Deposit = tt.fee, tt.deposit
		require.Equal(t, tt.valid, validTerms(&terms), "%+v", tt)
	}
	terms.ValidUntil = "2030-02-29"
	require.False(t, validTerms(&terms))
	terms.ValidUntil = "2032-02-29"
	terms.Recipient = " "
	require.False(t, validTerms(&terms))
}

func TestStageTransitions(t *testing.T) {
	for _, tc := range []struct {
		from, to, outcome, reason string
		allowed                   bool
	}{
		{"quote", "research", "", "", false},
		{"research", "field", "", "", true},
		{"research", "drafting", "", "", false},
		{"research", "drafting", "", "Office only", true},
		{"research", "field", "approved", "", false},
		{"field", "drafting", "", "", true},
		{"drafting", "review", "", "", true},
		{"review", "drafting", "rework", "", false},
		{"review", "drafting", "approved", "Redo", false},
		{"review", "drafting", "rework", "Redo", true},
		{"review", "delivered", "", "", false},
		{"review", "delivered", "approved", "", true},
		{"delivered", "complete", "", "", true},
		{"review", "cancelled", "", "Lost client", true},
		{"quote", "cancelled", "", "", false},
		{"delivered", "cancelled", "", "Lost client", false},
	} {
		require.Equal(t, tc.allowed, validStageChange(tc.from, Input{Stage: tc.to, Outcome: tc.outcome, Reason: tc.reason}), "%+v", tc)
	}
}
