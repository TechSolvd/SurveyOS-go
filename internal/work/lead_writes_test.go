package work

import (
	"encoding/hex"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

func TestExistingReceiptCompatibility(t *testing.T) {
	// Frozen digest of the E2 payload before the lead fields were added.
	c := workCommand("00000000-0000-4000-8000-000000000001", "client.create", Result{}, "",
		Input{Kind: "person", Name: "A", BillingAddress: "B"})
	digest, err := commandDigest(c)
	if err != nil || hex.EncodeToString(digest[:]) != "b9098b48cc6255f62a2324a2b7fe74bbce149d3235878361c0e40f220916bd03" {
		t.Fatalf("E2 receipt no longer matches: %x %v", digest, err)
	}
}

func TestLeadInputs(t *testing.T) {
	office := uuid.NewString()
	lead := Result{ID: uuid.NewString(), Version: 1}
	intake := Input{ProspectName: "Example", Phone: "555", Service: "Survey"}
	for _, fee := range []string{"0", "1.1", "0000.10", "999999999999.99"} {
		intake.EstimatedFee = fee
		if !validIntake(intake) {
			t.Errorf("rejected fee %q", fee)
		}
	}
	for _, fee := range []string{"-1", "$1", "1.", "1.000", "1000000000000", "1e3", "NaN", "+1", " 12"} {
		intake.EstimatedFee = fee
		if validIntake(intake) {
			t.Errorf("accepted fee %q", fee)
		}
	}
	for _, c := range []Command{
		workCommand(office, "lead.create", Result{}, "", Input{ProspectName: "Inquiry", Service: "Service"}),
		workCommand(office, "lead.create", Result{}, "", Input{ProspectName: "Inquiry", Service: "Service", Phone: "555", Priority: "urgent"}),
		workCommand(office, "lead.edit", lead, "", Input{ProspectName: "Inquiry", Service: "Service", Phone: "555", OwnerID: "bad"}),
		workCommand(office, "lead.edit", lead, "", Input{ProspectName: "Inquiry", Service: "Service", Phone: "555", NextFollowupAt: "2030-01-01"}),
		workCommand(office, "lead.followup", lead, "", Input{Channel: "phone", Outcome: "ok"}),
		workCommand(office, "lead.followup", lead, "", Input{Channel: "phone", Outcome: "ok", HappenedAt: "2026-11-10T10:10:00"}),
		workCommand(office, "lead.status", lead, "", Input{Status: "converted"}),
		workCommand(office, "lead.status", lead, "", Input{Status: "archived"}),
		workCommand(office, "lead.convert", lead, "", Input{Name: "Job"}),
		workCommand(office, "lead.convert", lead, "", Input{Name: "Job", ClientID: uuid.NewString(), Kind: "person"}),
		workCommand(office, "lead.convert", lead, "", Input{Name: "Job", ClientName: "Person", Kind: "person"}),
		workCommand(office, "lead.convert", lead, "", Input{Name: "Job", ClientID: uuid.NewString(), ClientName: "Person", Kind: "person", BillingAddress: "Address"}),
	} {
		if !validTarget(c) {
			t.Fatalf("fixture has invalid target for %s", c.Action)
		}
		if _, err := commandDigest(c); err != access.ErrInvalid {
			t.Errorf("accepted %s %+v", c.Action, c.Input)
		}
	}
}

func TestLeadRejectsWhitespaceInEmail(t *testing.T) {
	if validIntake(Input{ProspectName: "Example", Email: "a\u2003b@example.com", Service: "Survey"}) {
		t.Fatal("accepted Unicode whitespace in email")
	}
}
