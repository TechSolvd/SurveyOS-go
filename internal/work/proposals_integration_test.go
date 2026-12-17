//go:build integration

package work_test

import (
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/command"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type proposalFixture struct {
	commandFixture
	project  Result
	offer    work.Proposal
	decision Input
}

func sentProposal(t *testing.T) proposalFixture {
	t.Helper()
	f := setupCommands(t)
	c := f.do("client.create", Result{}, "", Input{Kind: "person", Name: "Taylor", BillingAddress: "Test"})
	terms := &work.ProposalTerms{Scope: "Survey", Recipient: "Taylor", Timeline: "June", Deliverables: "Plat", Fee: "101.25", Deposit: "10", ValidUntil: "9999-12-31"}
	in := Input{Name: "Boundary", SiteAddress: "North", Service: "Survey", Proposal: true, Terms: terms, ClientID: c.ID, Assignments: []Assignment{{StaffID: f.worker, Duty: "crew"}}}
	project := f.do("project.create", Result{}, "", in)
	employeeView, err := f.store.Project(f.ctx, f.employee, f.north, project.ID)
	require.NoError(t, err)
	require.Empty(t, employeeView.Proposals)
	detail, err := f.store.Project(f.ctx, f.manager, f.north, project.ID)
	require.NoError(t, err)
	require.Len(t, detail.Proposals, 1)
	project = f.do("proposal.send", project, detail.Proposals[0].ID, Input{})
	detail, err = f.store.Project(f.ctx, f.manager, f.north, project.ID)
	require.NoError(t, err)
	offer := detail.Proposals[0]
	require.Equal(t, "sent", offer.Status)
	require.NotNil(t, offer.SentAt)
	require.Equal(t, *terms, offer.Terms)
	backend, doc, version := uuid.NewString(), uuid.NewString(), uuid.NewString()
	f.exec("INSERT INTO storage_backends(id,name,kind,bucket) VALUES($1,'Files','local','private')", backend)
	f.exec("INSERT INTO documents(id,office_id,project_id,category,title) VALUES($1,$2,$3,'proposal','Decision')", doc, f.north, project.ID)
	f.exec(`INSERT INTO document_versions(id,document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by,state,scanned_at)
        VALUES($1,$2,1,'decision.pdf','application/pdf',$3,'evidence',decode(repeat('00',32),'hex'),1,$4,'ready',now())`, version, doc, backend, f.coordinator)
	decision := Input{Outcome: "accepted", DecisionMaker: "Taylor", EvidenceVersionID: version, DecidedAt: offer.SentAt.UTC().Format(time.RFC3339Nano)}
	return proposalFixture{f, project, offer, decision}
}

func TestProposalDecisionAtomicity(t *testing.T) {
	f := sentProposal(t)
	decide := workCommand(f.north, "proposal.decide", f.project, f.offer.ID, f.decision)
	f.run(f.employee, decide, access.ErrForbidden)
	for _, state := range []string{"corrupt", "unavailable"} {
		f.exec("UPDATE document_versions SET integrity=$1", state)
		f.run(f.manager, decide, access.ErrConflict)
	}
	f.exec("UPDATE document_versions SET integrity='verified'")
	early := decide
	early.Input.DecidedAt = f.offer.SentAt.Add(-time.Microsecond).UTC().Format(time.RFC3339Nano)
	f.run(f.manager, early, access.ErrConflict)
	f.check("NOT EXISTS(SELECT FROM document_evidence)")
	f.exec(`CREATE FUNCTION fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test rollback'; END $$;
        CREATE TRIGGER inject_failure BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_audit()`)
	_, err := f.store.Execute(f.ctx, f.manager, decide)
	require.ErrorContains(t, err, "test rollback")
	f.exec("DROP TRIGGER inject_failure ON audit_events")
	f.check("NOT EXISTS(SELECT FROM document_evidence) AND (SELECT status='sent' FROM proposal_revisions) AND (SELECT stage='quote' AND job_number LIKE 'P-%' FROM projects)")
	accepted := f.run(f.manager, decide, nil)
	require.Equal(t, accepted, f.run(f.manager, decide, nil))
	f.run(f.manager, workCommand(f.north, "proposal.draft", accepted, "", Input{Terms: &f.offer.Terms}), access.ErrConflict)
	f.check(`(SELECT count(*)=1 FROM job_allocations) AND (SELECT count(*)=2 FROM project_identifiers) AND
        (SELECT stage='research' AND job_number=right($1,6) FROM projects) AND
        (SELECT r.recorded_at=a.occurred_at AND r.recorded_by=a.actor_id FROM proposal_revisions r JOIN audit_events a ON a.target_id=r.project_id WHERE a.action='proposal.decide')`, f.offer.Number)
	project := f.do("project.stage", accepted, "", Input{Stage: "drafting", Reason: "Office only"})
	project = f.do("project.stage", project, "", Input{Stage: "review"})
	project = f.do("project.stage", project, "", Input{Stage: "drafting", Outcome: "rework", Reason: "Missing boundary"})
	f.check(`(SELECT h.reason='Missing boundary' AND a.change_facts->>'review_outcome'='returned_for_rework'
        FROM project_history h JOIN audit_events a ON a.id=h.event_id WHERE h.version=$1)`, project.Version)
}

func TestProposalSupersessionRace(t *testing.T) {
	f := sentProposal(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, c := range []Command{
		workCommand(f.north, "proposal.decide", f.project, f.offer.ID, f.decision),
		workCommand(f.north, "proposal.draft", f.project, "", Input{Terms: &f.offer.Terms}),
	} {
		go func() {
			<-start
			_, err := f.store.Execute(f.ctx, f.manager, c)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	require.NoError(t, second)
	require.ErrorIs(t, first, access.ErrStale)
	f.check(`(SELECT count(*)=1 FROM proposal_revisions WHERE status IN ('draft','accepted')) AND (
        ((SELECT stage='research' FROM projects) AND (SELECT count(*)=1 FROM document_evidence)
          AND (SELECT array_agg(status ORDER BY revision)=ARRAY['accepted'] FROM proposal_revisions))
        OR ((SELECT stage='quote' FROM projects) AND NOT EXISTS(SELECT FROM document_evidence)
          AND (SELECT array_agg(status ORDER BY revision)=ARRAY['superseded','draft'] FROM proposal_revisions)))`)
}

func TestRejectedProposalRedraftAndCancel(t *testing.T) {
	f := sentProposal(t)
	rejected := f.decision
	rejected.Outcome = "rejected"
	p := f.do("proposal.decide", f.project, f.offer.ID, rejected)
	f.check("(SELECT stage='quote' AND job_number LIKE 'P-%' FROM projects) AND (SELECT status='rejected' FROM proposal_revisions)")
	f.run(f.manager, workCommand(f.north, "proposal.decide", p, f.offer.ID, f.decision), access.ErrConflict)
	p = f.do("proposal.draft", p, "", Input{Terms: &f.offer.Terms})
	p = f.do("task.create", p, "", Input{Title: "Review offer"})
	cancel := Input{Stage: "cancelled", Reason: "Customer declined"}
	f.run(f.manager, workCommand(f.north, "project.stage", p, "", cancel), access.ErrConflict)
	p = f.do("task.status", p, f.query("SELECT id::text FROM tasks"), Input{Status: "cancelled"})
	p = f.do("project.stage", p, "", cancel)
	detail, err := f.store.Project(f.ctx, f.manager, f.north, p.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", detail.Job.Stage)
	require.Len(t, detail.Proposals, 2)
	require.Equal(t, "superseded", detail.Proposals[0].Status)
	require.Equal(t, "rejected", detail.Proposals[1].Status)
	require.Equal(t, &f.decision.EvidenceVersionID, detail.Proposals[1].EvidenceVersionID)
	f.check("(SELECT count(*)=1 FROM document_evidence)")
}

// An earlier issue on the spring-forward day cannot be accepted after
// midnight, even if the external decision preceded expiry.
func TestExpiredProposal(t *testing.T) {
	f := sentProposal(t)
	f.exec("UPDATE offices SET time_zone='America/New_York' WHERE id=$1", f.north)
	f.exec("UPDATE proposal_revisions SET status='superseded' WHERE id=$1", f.offer.ID)
	id := uuid.NewString()
	f.exec(`INSERT INTO proposal_revisions(id,project_id,proposal_number,revision,recipient,scope,deliverables,timeline,
 assumptions,exclusions,fee,deposit,valid_until,status,created_at,sent_at)
 SELECT $1,project_id,proposal_number,2,recipient,scope,deliverables,timeline,assumptions,exclusions,
 fee,deposit,'2024-03-10','sent','2024-03-10T00:00:00-05:00','2024-03-10T01:00:00-05:00'
 FROM proposal_revisions WHERE id=$2`, id, f.offer.ID)
	detail, err := f.store.Project(f.ctx, f.manager, f.north, f.project.ID)
	require.NoError(t, err)
	require.Len(t, detail.Proposals, 2)
	require.Equal(t, "expired", detail.Proposals[0].Status)
	for _, instant := range []string{"2024-03-10T23:59:59-04:00", "2024-03-11T00:00:00-04:00"} {
		in := f.decision
		in.DecidedAt = instant
		f.run(f.manager, workCommand(f.north, "proposal.decide", f.project, id, in), access.ErrConflict)
	}
	f.check("NOT EXISTS (SELECT FROM document_evidence) AND (SELECT stage='quote' FROM projects)")
	past := f.offer.Terms
	past.ValidUntil = "2024-03-10"
	f.run(f.manager, workCommand(f.north, "proposal.draft", f.project, "", Input{Terms: &past}), access.ErrConflict)
	f.do("proposal.draft", f.project, "", Input{Terms: &f.offer.Terms})
	f.check("(SELECT array_agg(status ORDER BY revision)=ARRAY['superseded','expired','draft'] FROM proposal_revisions)")
}

// Override the SQL clock only on a separate connection to the disposable
// fixture. Production code and the host clock are unchanged. The office loses
// an hour on this date, so adding 24 hours to local midnight would be wrong.
func TestProposalOfficeMidnight(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		name := "before midnight"
		if delayed {
			name = "wait for project lock until midnight"
		}
		t.Run(name, func(t *testing.T) {
			f := sentProposal(t)
			f.exec("UPDATE offices SET time_zone='America/New_York' WHERE id=$1", f.north)
			f.exec("UPDATE proposal_revisions SET status='superseded' WHERE id=$1", f.offer.ID)
			id := uuid.NewString()
			f.exec(`INSERT INTO proposal_revisions(id,project_id,proposal_number,revision,recipient,scope,deliverables,timeline,
 assumptions,exclusions,fee,deposit,valid_until,status,created_at,sent_at)
 SELECT $1,project_id,proposal_number,2,recipient,scope,deliverables,timeline,assumptions,exclusions,
 fee,deposit,'2099-03-08','sent','2099-03-08T00:00:00-05:00','2099-03-08T01:00:00-05:00'
 FROM proposal_revisions WHERE id=$2`, id, f.offer.ID)
			f.exec(`CREATE SCHEMA fixture;
      CREATE TABLE fixture.clock (instant timestamptz);
      INSERT INTO fixture.clock VALUES ('2099-03-08T23:59:59-04:00');
      CREATE FUNCTION fixture.statement_timestamp() RETURNS timestamptz LANGUAGE sql STABLE
      AS 'SELECT instant FROM fixture.clock'`)
			cfg := f.store.Pool.Config()
			cfg.ConnConfig.RuntimeParams["search_path"] = "fixture,pg_catalog,public"
			pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
			require.NoError(t, err)
			defer pool.Close()
			store := command.New(pool)
			f.decision.DecidedAt = "2099-03-08T23:59:58-04:00"
			c := workCommand(f.north, "proposal.decide", f.project, id, f.decision)
			if !delayed {
				_, err = store.Execute(f.ctx, f.manager, c)
				require.NoError(t, err)
				f.check("(SELECT recorded_at='2099-03-09T03:59:59Z' FROM proposal_revisions WHERE id=$1)", id)
				return
			}
			gate, err := f.store.Pool.Begin(f.ctx)
			require.NoError(t, err)
			defer gate.Rollback(f.ctx)
			_, err = gate.Exec(f.ctx, "SELECT id FROM projects WHERE id=$1 FOR UPDATE", f.project.ID)
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() { _, e := store.Execute(f.ctx, f.manager, c); done <- e }()
			require.Eventually(t, func() bool {
				var blocked bool
				e := gate.QueryRow(f.ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted
       AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
				return e == nil && blocked
			}, 5*time.Second, 10*time.Millisecond)
			_, err = gate.Exec(f.ctx, "UPDATE fixture.clock SET instant='2099-03-09T00:00:00-04:00'")
			require.NoError(t, err)
			require.NoError(t, gate.Commit(f.ctx))
			require.ErrorIs(t, <-done, access.ErrConflict)
			f.check("NOT EXISTS (SELECT FROM document_evidence) AND (SELECT stage='quote' FROM projects)")
		})
	}
}

func TestDecisionEvidenceScope(t *testing.T) {
	f := sentProposal(t)
	for _, tc := range []struct {
		office, category string
		differentJob     bool
	}{
		{f.north, "operational", false}, {f.north, "billing", false}, {f.north, "proposal", true}, {f.south, "proposal", true},
	} {
		project := f.project.ID
		if tc.differentJob {
			client := uuid.NewString()
			f.exec("INSERT INTO clients(id,office_id,kind,name) VALUES($1,$2,'person','Other')", client, tc.office)
			project = uuid.NewString()
			f.exec(`INSERT INTO projects(id,office_id,client_id,job_number,name,service,site_address)
    VALUES($1,$2,$3,allocate_job_number(true),'Other','Survey','Site')`, project, tc.office, client)
		}
		document, version := uuid.NewString(), uuid.NewString()
		f.exec("INSERT INTO documents(id,office_id,project_id,category,title) VALUES($1,$2,$3,$4,'Evidence')", document, tc.office, project, tc.category)
		f.exec(`INSERT INTO document_versions(id,document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by,state,scanned_at)
 SELECT $1,$2,1,'other.pdf','application/pdf',id,$3,decode(repeat('00',32),'hex'),1,$4,'ready',now() FROM storage_backends`, version, document, uuid.NewString(), f.coordinator)
		in := f.decision
		in.EvidenceVersionID = version
		for _, in.Outcome = range []string{"accepted", "rejected"} {
			f.run(f.manager, workCommand(f.north, "proposal.decide", f.project, f.offer.ID, in), access.ErrConflict)
		}
	}
	f.check("NOT EXISTS (SELECT FROM document_evidence) AND (SELECT status='sent' FROM proposal_revisions)")
	f.do("proposal.decide", f.project, f.offer.ID, f.decision)
}
