package billing

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBillingInput(t *testing.T) {
	for _, invalid := range []string{"", "0", "00.00", "-1", "+1", "1.", "1.001", "1e2", " 5.00", "1000000000000", "NaN", "Infinity"} {
		require.False(t, amount(invalid), invalid)
	}
	for _, valid := range []string{"0.01", "10", "10.0", "999999999999.99"} {
		require.True(t, amount(valid), valid)
	}
	for _, invalid := range []Change{
		{Action: "invoice.create", InvoiceNumber: " ", Amount: "1", Recipient: "Client"},
		{Action: "invoice.create", InvoiceNumber: "8", Amount: "1", Recipient: " Client"},
		{Action: "invoice.send", IssuedOn: "2025-02-29", DueOn: "2025-03-01"},
		{Action: "invoice.send", IssuedOn: "2025-03-02", DueOn: "2025-03-01"},
		{Action: "invoice.send", IssuedOn: "0000-01-01", DueOn: "2025-03-01"},
		{Action: "invoice.void", Reason: " "},
		{Action: "payment.record", Reference: "A", Amount: "123", PaidOn: "2025-02-29"},
		{Action: "payment.record", Reference: "", Amount: "123", PaidOn: "2025-03-01"},
		{Action: "payment.reverse"},
	} {
		require.False(t, invalid.Valid(), invalid)
	}
	require.True(t, Change{Action: "invoice.send", IssuedOn: "2024-02-29", DueOn: "2024-02-29"}.Valid())
}
