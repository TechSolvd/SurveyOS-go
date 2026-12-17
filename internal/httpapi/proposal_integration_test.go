//go:build integration

package httpapi

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exercise the employee transport, project version, evidence boundary and
// generation of both identifiers using a single restricted runtime role.
func TestProposalJourney(t *testing.T) {
	owner, pool := runtimeDatabase(t)
	seed := runtimeFixtures(t, owner)
	actor := seed("Coordinator", "coordinator")
	worker := seed("Crew", "employee")
	cal := loginRuntime(t, pool, "Coordinator")
	ada := loginRuntime(t, pool, "Crew")
	client := cal.command(t, "client.create", `{"input":{"kind":"person","name":"Taylor","billingAddress":"North Lane"}}`, 0, 201)
	create := `{"input":{"name":"Lot","clientId":"` + client.ID + `","siteAddress":"North Lane","service":"boundary","proposal":`
	detail := func(b *runtimeBrowser, id string) ProjectDetail {
		t.Helper()
		var d ProjectDetail
		b.get(t, "/api/v1/projects/"+id+"?officeId="+office, 200, &d)
		return d
	}

	const terms = `"terms":{"recipient":"Taylor","scope":"Boundary","deliverables":"Plat","timeline":"2 weeks","fee":"125.00","deposit":"25.00","validUntil":"2099-12-31"}`
	draft := create + `true,"assignments":[{"staffId":"` + worker + `","duty":"crew"}],` + terms + `}}`
	// Reject a deposit above fee before writing, then force a domain failure
	// after allocation by supplying an already expired draft.
	for _, tc := range []struct {
		bad    string
		status int
	}{
		{strings.Replace(draft, `"deposit":"25.00"`, `"deposit":"125.01"`, 1), 422},
		{strings.Replace(draft, "2099-12-31", "2001-12-31", 1), 409},
	} {
		cal.command(t, "project.create", tc.bad, 0, tc.status)
		var clean bool
		require.NoError(t, owner.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM projects)
    AND NOT EXISTS(SELECT FROM project_assignments) AND NOT EXISTS(SELECT FROM proposal_revisions)
    AND NOT EXISTS(SELECT FROM annual_job_counters) AND NOT EXISTS(SELECT FROM job_allocations)
    AND NOT EXISTS(SELECT FROM project_identifiers) AND NOT EXISTS(SELECT FROM project_history)
    AND NOT EXISTS(SELECT FROM command_receipts WHERE operation='project.create')
    AND NOT EXISTS(SELECT FROM audit_events WHERE action='project.create' AND outcome='success')`).Scan(&clean))
		require.True(t, clean)
	}
	direct := cal.command(t, "project.create", create+`false}}`, 0, 201)
	active := detail(cal, direct.ID)
	require.Equal(t, "research", active.Job.Stage)
	require.Regexp(t, `^[0-9]{6}$`, active.Job.JobNumber)
	require.Len(t, active.History, 1)
	require.Equal(t, "research", active.History[0].Stage)
	step := `{"id":"` + direct.ID + `","input":{"stage":"field"}}`
	cal.command(t, "project.stage", step, 0, 428)
	cal.command(t, "project.stage", step, direct.Version, 200)
	require.Equal(t, "field", detail(cal, direct.ID).Job.Stage)

	project := cal.command(t, "project.create", draft, 0, 201)
	quote := detail(cal, project.ID)
	require.Equal(t, "quote", quote.Job.Stage)
	require.Regexp(t, `^P-[0-9]{6}$`, quote.Job.JobNumber)
	require.NotEqual(t, active.Job.JobNumber, strings.TrimPrefix(quote.Job.JobNumber, "P-"))
	require.NotNil(t, quote.Proposals)
	require.Len(t, *quote.Proposals, 1)
	require.Equal(t, "draft", string((*quote.Proposals)[0].Status))
	require.Nil(t, detail(ada, project.ID).Proposals)

	redraft := `{"id":"` + project.ID + `","input":{` + strings.Replace(terms, "125.00", "135.00", 1) + `}}`
	ada.command(t, "proposal.draft", redraft, project.Version, 403)
	project = cal.command(t, "proposal.draft", redraft, project.Version, 200)
	history := detail(cal, project.ID)
	require.NotNil(t, history.Proposals)
	require.Len(t, *history.Proposals, 2)
	revisions := *history.Proposals
	require.Equal(t, "superseded", string(revisions[1].Status))
	require.Equal(t, 2, revisions[0].Revision)

	target := `{"id":"` + project.ID + `","childId":"` + revisions[0].Id.String() + `","input":`
	project = cal.command(t, "proposal.send", target+`{}}`, project.Version, 200)
	updated := detail(cal, project.ID)
	require.NotNil(t, updated.Proposals)
	require.Len(t, *updated.Proposals, 2)
	sent := (*updated.Proposals)[0]
	require.Equal(t, "sent", string(sent.Status))
	require.NotNil(t, sent.SentAt)

	_, err := owner.Exec(t.Context(), "INSERT INTO storage_backends(id,name,kind,bucket,enabled,is_primary) VALUES(gen_random_uuid(),'Test','local','private',true,true)")
	require.NoError(t, err)
	t.Setenv("SURVEYOS_STORAGE_ROOT", t.TempDir())
	evidence, data := uploadProposalEvidence(t, cal, project)
	decision := target + `{"outcome":"accepted","decisionMaker":"Taylor","decidedAt":"` + sent.SentAt.UTC().Format(time.RFC3339Nano) + `","evidenceVersionId":"` + evidence.Id + `"}}`
	cal.command(t, "proposal.decide", decision, evidence.Version, 409)
	require.Equal(t, "quote", detail(cal, project.ID).Job.Stage)
	cleanScan(t, documentScanner(t, owner), data)
	accepted := cal.command(t, "proposal.decide", decision, evidence.Version, 200)
	require.Equal(t, project.ID, accepted.ID)
	cal.command(t, "proposal.decide", decision, evidence.Version, 412)
	cal.command(t, "proposal.draft", redraft, accepted.Version, 409)

	job := detail(cal, accepted.ID)
	require.Equal(t, "research", job.Job.Stage)
	require.Equal(t, strings.TrimPrefix(quote.Job.JobNumber, "P-"), job.Job.JobNumber)
	require.NotNil(t, job.Proposals)
	require.Len(t, *job.Proposals, 2)
	contract := (*job.Proposals)[0]
	require.Equal(t, sent.Terms, contract.Terms)
	require.Equal(t, quote.Job.JobNumber, contract.Number)
	require.NotNil(t, contract.RecordedAt)
	require.NotNil(t, contract.RecordedBy)
	require.NotNil(t, contract.EvidenceVersionId)
	require.Equal(t, "accepted", string(contract.Status))
	require.Equal(t, uuid.MustParse(actor), *contract.RecordedBy)
	require.Equal(t, uuid.MustParse(evidence.Id), *contract.EvidenceVersionId)
	require.Nil(t, detail(ada, accepted.ID).Proposals)
}

func uploadProposalEvidence(t *testing.T, b *runtimeBrowser, project work.Result) (DocumentResult, []byte) {
	t.Helper()
	var body, data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("title", "Decision record"))
	part, err := writer.CreateFormFile("file", "decision.png")
	require.NoError(t, err)
	_, err = part.Write(data.Bytes())
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	path := "/api/v1/offices/" + office + "/projects/" + project.ID + "/documents/proposal"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.base+path, &body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Origin", b.base)
	req.Header.Set("X-CSRF-Token", b.token)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, project.Version))
	var result DocumentResult
	b.send(t, req, 202, &result)
	return result, data.Bytes()
}
