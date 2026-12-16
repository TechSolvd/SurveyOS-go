//go:build integration

package work_test

import (
	"errors"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

func TestLeadIntake(t *testing.T) {
	f := setupCommands(t)
	intake := Input{ProspectName: "Inquiry", Service: "Survey", Email: "a@example.invalid", OwnerID: f.worker,
		EstimatedFee: "000123.40", NextFollowupAt: "2031-05-01T10:00:00-04:00"}
	create := workCommand(f.north, "lead.create", Result{}, "", intake)
	f.run(f.employee, create, access.ErrForbidden)
	f.run(f.outsider, create, access.ErrForbidden)
	for _, owner := range []string{f.foreign, f.coordinator} {
		bad := create
		bad.Input.OwnerID = owner
		f.run(f.manager, bad, access.ErrNotFound)
	}
	lead := f.run(f.manager, create, nil)
	f.check("SELECT priority='normal' AND status='new' AND version=1 AND estimated_fee=123.4 FROM leads")
	qualify := Input{Status: "qualified"}
	f.run(f.manager, workCommand(f.north, "lead.status", lead, "", qualify), access.ErrConflict)
	f.run(f.manager, workCommand(f.north, "lead.archive", lead, "", Input{}), access.ErrConflict)
	attempt := Input{Channel: "Call", HappenedAt: "2031-04-19T21:00:00Z", Outcome: "No answer", Note: "Retry"}
	follow := workCommand(f.north, "lead.followup", lead, "", attempt)
	lead = f.run(f.manager, follow, nil)
	f.check("SELECT status='contacted' AND next_followup_at IS NULL FROM leads")
	f.check("SELECT staff_id=$1 AND note='Retry' AND next_followup_at IS NULL FROM followups", f.coordinator)
	lead = f.do("lead.status", lead, "", Input{Status: "needs_details"})
	attempt.NextFollowupAt = "2031-05-06T15:00:00Z"
	lead = f.do("lead.followup", lead, "", attempt)
	f.check("SELECT status='needs_details' AND next_followup_at='2031-05-06T15:00:00Z' FROM leads")
	f.check("SELECT count(*)=1 FROM followups WHERE next_followup_at='2031-05-06T15:00:00Z'")
	if f.run(f.manager, follow, nil).Version != 2 {
		t.Fatal("followup replay returned later version")
	}
	f.check("SELECT count(*)=2 FROM followups")
	follow.Key = uuid.NewString()
	f.run(f.manager, follow, access.ErrStale)
	edit := Input{ProspectName: "Corrected", Service: "Boundary", Phone: "555", SiteAddress: "Site", Priority: "high", NextFollowupAt: attempt.NextFollowupAt}
	lead = f.do("lead.edit", lead, "", edit)
	f.check(`SELECT change_facts @> '{"previousStatus":"needs_details","status":"needs_details"}'
 FROM audit_events WHERE action='lead.edit' AND target_id=$1`, lead.ID)
	f.check(`SELECT prospect_name='Corrected' AND priority='high' AND email IS NULL AND owner_id IS NULL
 AND original_inquiry=$1::jsonb FROM leads`, map[string]string{"prospectName": "Inquiry", "service": "Survey", "email": "a@example.invalid",
		"ownerId": f.worker, "estimatedFee": "000123.40", "nextFollowupAt": "2031-05-01T10:00:00-04:00"})
	lead = f.do("lead.status", lead, "", qualify)
	f.run(f.manager, workCommand(f.north, "lead.edit", lead, "", intake), access.ErrConflict)
	lead = f.do("lead.status", lead, "", Input{Status: "lost"})
	f.check("SELECT status='lost' AND next_followup_at IS NULL FROM leads")
	f.run(f.manager, workCommand(f.north, "lead.edit", lead, "", edit), access.ErrConflict)
	f.run(f.manager, workCommand(f.north, "lead.followup", lead, "", attempt), access.ErrConflict)
	f.do("lead.archive", lead, "", Input{})
	f.check("SELECT archived_at IS NOT NULL AND status='lost' FROM leads")
}

func qualifiedLead(f commandFixture) Result {
	in := Input{ProspectName: "Inquiry", Service: "First", Phone: "555", NextFollowupAt: "2032-04-05T01:00:00Z"}
	lead := f.do("lead.create", Result{}, "", in)
	in.SiteAddress, in.Service, in.County = "Current site", "Current service", "County"
	lead = f.do("lead.edit", lead, "", in)
	return f.do("lead.status", lead, "", Input{Status: "qualified"})
}

func TestLeadConversionRollback(t *testing.T) {
	f := setupCommands(t)
	lead := qualifiedLead(f)
	convert := workCommand(f.north, "lead.convert", lead, "", Input{Name: "Job", Kind: "person", ClientName: "Client", BillingAddress: "Address", Proposal: true})
	// Inject faults after client creation, after number reservation, and after
	// all writes including the final success audit, before commit.
	for _, fault := range []struct{ table, allow string }{
		{"clients", "false"}, {"annual_job_counters", "false"}, {"job_allocations", "false"},
		{"project_identifiers", "false"}, {"projects", "false"}, {"project_history", "false"},
		{"leads", "status <> 'converted'"}, {"audit_events", "action <> 'lead.convert'"}, {"command_receipts", "false"},
	} {
		table := fault.table
		f.exec("ALTER TABLE " + table + " ADD CONSTRAINT reject_conversion CHECK(" + fault.allow + ") NOT VALID")
		if _, err := f.store.Execute(f.ctx, f.manager, convert); err == nil {
			t.Fatalf("fault ignored on %s", table)
		}
		f.exec("ALTER TABLE " + table + " DROP CONSTRAINT reject_conversion")
		f.check("SELECT status='qualified' AND next_followup_at IS NOT NULL AND version=$1 FROM leads", lead.Version)
		for _, empty := range []string{"clients", "projects", "project_history", "project_identifiers", "job_allocations", "annual_job_counters"} {
			f.check("SELECT count(*)=0 FROM " + empty)
		}
		f.check("SELECT count(*)=0 FROM audit_events WHERE request_id=$1", convert.RequestID)
		f.check("SELECT count(*)=0 FROM command_receipts WHERE operation='lead.convert'")
	}
	project := f.run(f.manager, convert, nil)
	f.check("SELECT job_number LIKE 'P-%0001' AND lead_id=$1 AND id=$2 FROM projects", lead.ID, project.ID)
	f.check("SELECT count(*)=3 AND count(DISTINCT target_kind)=3 FROM audit_events WHERE request_id=$1", convert.RequestID)
	f.check("SELECT count(*)=1 FROM command_receipts WHERE operation='lead.convert' AND resource_id=$1 AND status_code=201", project.ID)
	f.check("SELECT count(*)=0 FROM command_receipts WHERE operation IN ('client.create','project.create')")
}

func TestLeadConversionRace(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "replay", false: "competing"}[same], func(t *testing.T) {
			f := setupCommands(t)
			lead := qualifiedLead(f)
			first := workCommand(f.north, "lead.convert", lead, "", Input{Name: "Job", Kind: "person", ClientName: "Client", BillingAddress: "Address"})
			second := first
			second.RequestID = uuid.NewString()
			if !same {
				second.Key = uuid.NewString()
			}
			type outcome struct {
				c   Command
				r   Result
				err error
			}
			// Hold the lead until both database connections are actually
			// blocked. With identical keys the second waits on the receipt
			// lock. With distinct keys both contend for the same lead.
			gate, err := f.store.Pool.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Rollback(f.ctx)
			if _, err = gate.Exec(f.ctx, "SELECT 1 FROM leads WHERE id=$1 FOR UPDATE", lead.ID); err != nil {
				t.Fatal(err)
			}
			done := make(chan outcome, 2)
			start := make(chan struct{})
			for _, c := range []Command{first, second} {
				go func() { <-start; r, err := f.store.Execute(f.ctx, f.manager, c); done <- outcome{c, r, err} }()
			}
			close(start)
			for {
				if _, err = gate.Exec(f.ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
					t.Fatal(err)
				}
				var blocked int
				if err = gate.QueryRow(f.ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname=current_database() AND wait_event_type='Lock'`).Scan(&blocked); err != nil {
					t.Fatal(err)
				}
				if blocked == 2 {
					break
				}
				select {
				case early := <-done:
					t.Fatalf("command returned before lock release: %v", early.err)
				case <-f.ctx.Done():
					t.Fatal(f.ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			if err = gate.Rollback(f.ctx); err != nil {
				t.Fatal(err)
			}
			a, b := <-done, <-done
			if a.err != nil {
				a, b = b, a
			}
			if a.err != nil || a.r.Version != 1 || same && (b.err != nil || b.r != a.r) || !same && !errors.Is(b.err, access.ErrStale) {
				t.Fatalf("race results %+v/%v and %+v/%v", a.r, a.err, b.r, b.err)
			}
			f.check("SELECT count(*)=1 FROM clients")
			f.check("SELECT count(*)=1 FROM projects")
			f.check("SELECT count(*)=1 FROM project_history")
			f.check("SELECT count(*)=1 FROM audit_events WHERE action='lead.convert' AND outcome='success'")
			f.check("SELECT count(*)=1 FROM job_allocations")
			f.check("SELECT count(*)=1 FROM command_receipts WHERE operation='lead.convert'")
			f.check(`SELECT stage='research' AND lead_id=$1 AND id=$2 AND length(job_number)=6 AND
 site_address='Current site' AND service='Current service' AND county='County' FROM projects`, lead.ID, a.r.ID)
			f.check("SELECT status='converted' AND next_followup_at IS NULL AND version=$1 FROM leads", lead.Version+1)
			if f.run(f.manager, a.c, nil) != a.r {
				t.Fatal("replay changed")
			}
			changed := a.c
			changed.Input.Proposal = true
			f.run(f.manager, changed, access.ErrConflict)
			lead.Version++
			f.run(f.manager, workCommand(f.north, "lead.convert", lead, "", first.Input), access.ErrConflict)
			f.do("lead.archive", lead, "", Input{})
			f.check("SELECT archived_at IS NOT NULL AND status='converted' FROM leads")
			f.exec("INSERT INTO role_grants VALUES ($1,$2,'employee')", f.north, f.coordinator)
			f.exec("DELETE FROM role_grants WHERE staff_id=$1 AND role_code='coordinator'", f.coordinator)
			f.run(f.manager, a.c, access.ErrForbidden)
		})
	}
}

func TestLeadExistingClient(t *testing.T) {
	f := setupCommands(t)
	client := Input{Kind: "person", Name: "Client", BillingAddress: "Address"}
	foreign := f.run(f.outsider, workCommand(f.south, "client.create", Result{}, "", client), nil)
	archived := f.do("client.create", Result{}, "", client)
	f.do("client.archive", archived, "", Input{})
	active := f.do("client.create", Result{}, "", client)
	lead := qualifiedLead(f)
	convert := workCommand(f.north, "lead.convert", lead, "", Input{Name: "Job"})
	for _, id := range []string{foreign.ID, archived.ID, uuid.NewString()} {
		convert.Input.ClientID = id
		f.run(f.manager, convert, access.ErrNotFound)
	}
	f.check("SELECT count(*)=0 FROM projects")
	convert.Input.ClientID = active.ID
	f.run(f.employee, convert, access.ErrForbidden)
	project := f.run(f.manager, convert, nil)
	f.check("SELECT client_id=$1 AND lead_id=$2 FROM projects WHERE id=$3", active.ID, lead.ID, project.ID)
	f.check("SELECT count(*)=2 FROM audit_events WHERE request_id=$1", convert.RequestID)
	f.check("SELECT count(*)=3 FROM clients")
}

func TestLeadConversionRetry(t *testing.T) {
	f := setupCommands(t)
	lead := qualifiedLead(f)
	// Sequence increments survive rollback. Fail the first two attempts at the
	// final write, after all business data and audit events have been written.
	f.exec(`CREATE SEQUENCE conversion_attempt;
 CREATE FUNCTION retry_conversion() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   CASE nextval('conversion_attempt')
     WHEN 1 THEN RAISE serialization_failure;
     WHEN 2 THEN RAISE deadlock_detected;
     ELSE RETURN NEW;
   END CASE;
 END $$;
 CREATE TRIGGER retry_conversion BEFORE INSERT ON command_receipts
 FOR EACH ROW WHEN (NEW.operation='lead.convert') EXECUTE FUNCTION retry_conversion()`)
	convert := workCommand(f.north, "lead.convert", lead, "", Input{Name: "Job", Kind: "person", ClientName: "Client", BillingAddress: "Address"})
	project := f.run(f.manager, convert, nil)
	f.check("SELECT last_value=3 FROM conversion_attempt")
	f.check("SELECT count(*)=1 FROM clients")
	f.check("SELECT count(*)=1 FROM projects WHERE lead_id=$1 AND id=$2", lead.ID, project.ID)
	f.check("SELECT count(*)=1 FROM job_allocations")
	f.check("SELECT count(*)=3 FROM audit_events WHERE request_id=$1", convert.RequestID)
	f.check("SELECT count(*)=1 FROM command_receipts WHERE operation='lead.convert'")
}
