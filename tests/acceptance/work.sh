#!/usr/bin/env bash

# Acceptance tests for the E2 command envelope decoder:
#
#   decodeCommand(action string, body []byte) (work.Command, error)
#
# in package httpapi, producing the internal/work Command. Body shape:
#
#   {"id":"parent","childId":"child","input":{...}}
#
# Like membership.sh the suite is an offline contract test: it copies go.mod,
# go.sum and internal/ into a temporary module, removes every existing
# *_test.go file from the copied httpapi package, writes an independent Go test
# into that package and runs it with GOPROXY=off. No database, no network.
#
# Contract under test (decoding and structure only; domain semantics such as
# blank names, unknown enum values, dates, ranges and duplicate staff belong to
# the service):
#   client.create   input kind, name, billingAddress; id and childId omitted
#   project.create  input clientId, name, service, siteAddress, proposal (an
#                   explicit boolean), optional assignments [{staffId,duty}],
#                   county, estimatedPoints, estimatedFieldMinutes, targetDate;
#                   id and childId omitted
#   project.assign  id and input.assignments (an array, possibly empty, never
#                   null or omitted); childId omitted
#   task.status     id, childId and input.status
# Malformed JSON, trailing data, unknown, duplicate (also escaped), case-alias
# or missing fields are errors. Callers cannot supply job numbers or actors.
# Office, key, request ID and version stay zero: only the transport sets them.
#
# Before the implementation exists this suite is expected to fail to compile
# (decodeCommand is undefined).

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

if ! command -v go >/dev/null 2>&1; then
    printf 'FAIL: go toolchain not found on PATH\n' >&2
    exit 1
fi

module="$work/module"
mkdir -p "$module"
cp -Rp "$root/go.mod" "$root/go.sum" "$root/internal" "$module/"

# Independence: remove every pre-existing test file from the copied package.
find "$module/internal/httpapi" -maxdepth 1 -name '*_test.go' -delete

test_file="$module/internal/httpapi/work_contract_test.go"

cat >"$test_file" <<'GO'
package httpapi

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/work"
)

const (
	wcParent = "7f3c2b1e-5a4d-4c8e-9b1a-2d6e8f0a1b3c"
	wcChild  = "0b9d4e6a-1c2f-4a7b-8d3e-5f6a7b8c9d0e"
	wcClient = "c1a2b3d4-e5f6-4a7b-9c8d-0e1f2a3b4c5d"
	wcStaff1 = "1d2e3f4a-5b6c-4d7e-8f9a-0b1c2d3e4f5a"
	wcStaff2 = "9a8b7c6d-5e4f-4a3b-b2c1-d0e9f8a7b6c5"
)

// wcField is one raw JSON member: key is written between quotes exactly as
// given (so it may hold an escape such as id) and val is raw JSON.
type wcField struct{ key, val string }

func wcObject(f []wcField) string {
	parts := make([]string, len(f))
	for i, x := range f {
		parts[i] = `"` + x.key + `":` + x.val
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func wcWithout(f []wcField, key string) []wcField {
	var out []wcField
	for _, x := range f {
		if x.key != key {
			out = append(out, x)
		}
	}
	return out
}

func wcWith(f []wcField, key, val string) []wcField {
	out := append([]wcField(nil), f...)
	for i := range out {
		if out[i].key == key {
			out[i].val = val
			return out
		}
	}
	return append(out, wcField{key, val})
}

func wcPlus(f []wcField, extra ...wcField) []wcField {
	return append(append([]wcField(nil), f...), extra...)
}

func wcRename(f []wcField, from, to string) []wcField {
	out := append([]wcField(nil), f...)
	for i := range out {
		if out[i].key == from {
			out[i].key = to
		}
	}
	return out
}

// wcEscape spells the first character of key as a JSON unicode escape.
func wcEscape(key string) string { return fmt.Sprintf(`\u%04x%s`, key[0], key[1:]) }

func wcTitle(key string) string { return strings.ToUpper(key[:1]) + key[1:] }

func wcQ(s string) string { return `"` + s + `"` }

func wcI32(v int32) *int32 { return &v }

var (
	wcScalarWrong = []string{`1`, `true`, `[]`, `{}`}
	wcNumberWrong = []string{`1.5`, `"5"`, `true`, `[]`, `{}`, `2147483648`, `-2147483649`}

	wcAssignment = `{"staffId":"` + wcStaff1 + `","duty":"lead"}`

	// Element shapes that are never a valid assignment.
	wcBadElements = []string{
		`1`, `"x"`, `null`, `[]`, `{}`,
		`{"staffId":"` + wcStaff1 + `"}`,
		`{"duty":"lead"}`,
		`{"staffId":null,"duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","duty":null}`,
		`{"staffId":1,"duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","duty":1}`,
		`{"staffId":"` + wcStaff1 + `","duty":"lead","extra":1}`,
		`{"staffId":"` + wcStaff1 + `","duty":"lead","jobNumber":"260001"}`,
		`{"staffId":"` + wcStaff1 + `","duty":"lead","actor":"` + wcStaff2 + `"}`,
		`{"staffId":"` + wcStaff1 + `","staffId":"` + wcStaff2 + `","duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","staffId":"` + wcStaff1 + `","duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","duty":"lead","duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","duty":"lead","duty":"field"}`,
		`{"StaffId":"` + wcStaff1 + `","duty":"lead"}`,
		`{"staffId":"` + wcStaff1 + `","Duty":"lead"}`,
	}
)

// wcSpec describes one action: its valid envelope and the wrong-typed values
// for each required input field.
type wcSpec struct {
	action    string
	id, child string
	input     []wcField
	wrong     map[string][]string
}

func (s wcSpec) top(in []wcField) []wcField {
	var f []wcField
	if s.id != "" {
		f = append(f, wcField{"id", s.id})
	}
	if s.child != "" {
		f = append(f, wcField{"childId", s.child})
	}
	return append(f, wcField{"input", wcObject(in)})
}

func (s wcSpec) body() string { return wcObject(s.top(s.input)) }

func wcSpecs() []wcSpec {
	badAssignments := []string{`{}`, `"x"`, `1`, `true`, `null`}
	for _, e := range wcBadElements {
		badAssignments = append(badAssignments, `[`+e+`]`, `[`+wcAssignment+`,`+e+`]`)
	}
	return []wcSpec{
		{
			action: "client.create",
			input: []wcField{
				{"kind", `"person"`}, {"name", `"Ada Fixture"`}, {"billingAddress", `"1 Fixture Way, Albany, NY"`},
			},
			wrong: map[string][]string{"kind": wcScalarWrong, "name": wcScalarWrong, "billingAddress": wcScalarWrong},
		},
		{
			action: "project.create",
			input: []wcField{
				{"clientId", wcQ(wcClient)}, {"name", `"Lot 7 Survey"`}, {"service", `"boundary"`},
				{"siteAddress", `"12 Fixture Road, Albany, NY"`}, {"proposal", `true`},
			},
			wrong: map[string][]string{
				"clientId": wcScalarWrong, "name": wcScalarWrong, "service": wcScalarWrong, "siteAddress": wcScalarWrong,
				"proposal": {`"true"`, `"false"`, `1`, `0`, `[]`, `{}`, `"yes"`},
			},
		},
		{
			action: "project.assign",
			id:     wcQ(wcParent),
			input:  []wcField{{"assignments", `[` + wcAssignment + `]`}},
			wrong:  map[string][]string{"assignments": badAssignments},
		},
		{
			action: "task.status",
			id:     wcQ(wcParent),
			child:  wcQ(wcChild),
			input:  []wcField{{"status", `"done"`}},
			wrong:  map[string][]string{"status": wcScalarWrong},
		},
	}
}

// Every input key any action accepts, with a valid value.
var wcEveryInputKey = []wcField{
	{"kind", `"person"`}, {"name", `"N"`}, {"billingAddress", `"B"`}, {"clientId", wcQ(wcClient)},
	{"service", `"s"`}, {"siteAddress", `"a"`}, {"proposal", `false`}, {"assignments", `[` + wcAssignment + `]`},
	{"county", `"c"`}, {"estimatedPoints", `1`}, {"estimatedFieldMinutes", `1`}, {"targetDate", `"2026-01-22"`},
	{"status", `"done"`},
}

// Keys a caller must never be able to set, in the envelope or in the input.
var wcAuthorityKeys = []string{
	"jobNumber", "jobNo", "number", "projectNumber", "proposalNumber", "quoteNumber",
	"actor", "actorId", "actorStaffId", "createdBy", "staffId", "userId",
	"officeId", "key", "idempotencyKey", "version", "requestId", "action", "unknown",
}

func wcAccepts(t *testing.T, action, body string) work.Command {
	t.Helper()
	in := []byte(body)
	cmd, err := decodeCommand(action, in)
	if err != nil {
		t.Fatalf("%s rejected %s: %v", action, body, err)
	}
	if string(in) != body {
		t.Fatalf("%s modified the caller's body", action)
	}
	if cmd.OfficeID != "" || cmd.Key != "" || cmd.RequestID != "" || cmd.Version != 0 {
		t.Fatalf("%s set transport-owned fields: %+v", action, cmd)
	}
	return cmd
}

func wcRejects(t *testing.T, action, body string) {
	t.Helper()
	cmd, err := decodeCommand(action, []byte(body))
	if err == nil {
		t.Fatalf("%s accepted %q as %+v", action, body, cmd)
	}
	if !reflect.DeepEqual(cmd, work.Command{}) {
		t.Fatalf("%s returned a partial command on error: %+v", action, cmd)
	}
}

// wcNorm drops what the contract leaves open: the Action echo and the
// nil/empty distinction of an empty assignment list.
func wcNorm(c work.Command) work.Command {
	c.Action = ""
	if len(c.Input.Assignments) == 0 {
		c.Input.Assignments = nil
	}
	return c
}

func wcSame(t *testing.T, got, want work.Command) {
	t.Helper()
	if !reflect.DeepEqual(wcNorm(got), wcNorm(want)) {
		t.Fatalf("decoded\n  %+v\nwant\n  %+v", got, want)
	}
}

type wcValid struct {
	name, action, body string
	want               work.Command
}

func wcValidCases() []wcValid {
	pretty := "\r\n\t{\r\n  \"id\" : \"" + wcParent + "\" ,\n  \"childId\":\"" + wcChild + "\",\n\t\"input\" : { \"status\" : \"done\" }\n}\r\n "
	full := []wcField{
		{"clientId", wcQ(wcClient)}, {"name", `"Boundary Survey - Lot 7"`}, {"service", `"boundary"`},
		{"siteAddress", `"12 Fixture Road, Albany, NY"`}, {"proposal", `false`},
		{"assignments", `[` + wcAssignment + `,{"staffId":"` + wcStaff2 + `","duty":"field"}]`},
		{"county", `"Albany"`}, {"estimatedPoints", `12`}, {"estimatedFieldMinutes", `0`}, {"targetDate", `"2026-01-22"`},
	}
	project := func(proposal string) []wcField {
		return []wcField{
			{"clientId", wcQ(wcClient)}, {"name", `"Lot 7 Survey"`}, {"service", `"boundary"`},
			{"siteAddress", `"12 Fixture Road, Albany, NY"`}, {"proposal", proposal},
		}
	}
	projectInput := func(proposal bool) work.Input {
		return work.Input{ClientID: wcClient, Name: "Lot 7 Survey", Service: "boundary", SiteAddress: "12 Fixture Road, Albany, NY", Proposal: proposal}
	}
	create := func(in []wcField) string { return wcObject([]wcField{{"input", wcObject(in)}}) }
	assign := func(items string) string {
		return wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", `{"assignments":` + items + `}`}})
	}
	client := func(kind string) []wcField {
		return []wcField{{"kind", wcQ(kind)}, {"name", `"Ada Fixture"`}, {"billingAddress", `"1 Fixture Way, Albany, NY"`}}
	}
	return []wcValid{
		{"client person", "client.create", create(client("person")),
			work.Command{Input: work.Input{Kind: "person", Name: "Ada Fixture", BillingAddress: "1 Fixture Way, Albany, NY"}}},
		{"client organization with escapes", "client.create",
			create([]wcField{{"kind", `"organization"`}, {"name", `"Café \"North\" & Sons, LLC"`}, {"billingAddress", `"2 Main St, Suite 4"`}}),
			work.Command{Input: work.Input{Kind: "organization", Name: "Café \"North\" & Sons, LLC", BillingAddress: "2 Main St, Suite 4"}}},
		{"client surrounded by whitespace", "client.create", "\n \t" + create(client("person")) + "\r\n",
			work.Command{Input: work.Input{Kind: "person", Name: "Ada Fixture", BillingAddress: "1 Fixture Way, Albany, NY"}}},
		{"project proposal", "project.create", create(project(`true`)), work.Command{Input: projectInput(true)}},
		{"project direct", "project.create", create(project(`false`)), work.Command{Input: projectInput(false)}},
		{"project proposal key first", "project.create",
			create([]wcField{{"proposal", `true`}, {"siteAddress", `"12 Fixture Road, Albany, NY"`}, {"service", `"boundary"`}, {"name", `"Lot 7 Survey"`}, {"clientId", wcQ(wcClient)}}),
			work.Command{Input: projectInput(true)}},
		{"project with every optional field", "project.create", create(full), work.Command{Input: work.Input{
			ClientID: wcClient, Name: "Boundary Survey - Lot 7", Service: "boundary", SiteAddress: "12 Fixture Road, Albany, NY",
			Assignments: []work.Assignment{{StaffID: wcStaff1, Duty: "lead"}, {StaffID: wcStaff2, Duty: "field"}},
			County:      "Albany", EstimatedPoints: wcI32(12), EstimatedFieldMinutes: wcI32(0), TargetDate: "2026-01-22",
		}}},
		{"project zero and maximum estimates with empty assignments", "project.create",
			create(append(project(`true`), wcField{"assignments", `[]`}, wcField{"estimatedPoints", `0`}, wcField{"estimatedFieldMinutes", `2147483647`})),
			work.Command{Input: func() work.Input {
				in := projectInput(true)
				in.EstimatedPoints, in.EstimatedFieldMinutes = wcI32(0), wcI32(2147483647)
				return in
			}()}},
		{"assign one", "project.assign", assign(`[` + wcAssignment + `]`),
			work.Command{ID: wcParent, Input: work.Input{Assignments: []work.Assignment{{StaffID: wcStaff1, Duty: "lead"}}}}},
		{"assign two", "project.assign", assign(`[` + wcAssignment + `,{"duty":"field","staffId":"` + wcStaff2 + `"}]`),
			work.Command{ID: wcParent, Input: work.Input{Assignments: []work.Assignment{{StaffID: wcStaff1, Duty: "lead"}, {StaffID: wcStaff2, Duty: "field"}}}}},
		{"assign empty clears the list", "project.assign", assign(`[]`), work.Command{ID: wcParent}},
		{"task status", "task.status", wcObject([]wcField{{"id", wcQ(wcParent)}, {"childId", wcQ(wcChild)}, {"input", `{"status":"done"}`}}),
			work.Command{ID: wcParent, ChildID: wcChild, Input: work.Input{Status: "done"}}},
		{"task status reordered", "task.status", wcObject([]wcField{{"input", `{"status":"done"}`}, {"childId", wcQ(wcChild)}, {"id", wcQ(wcParent)}}),
			work.Command{ID: wcParent, ChildID: wcChild, Input: work.Input{Status: "done"}}},
		{"task status pretty printed", "task.status", pretty,
			work.Command{ID: wcParent, ChildID: wcChild, Input: work.Input{Status: "done"}}},
	}
}

func TestWorkContractValidCommands(t *testing.T) {
	for _, c := range wcValidCases() {
		t.Run(c.name, func(t *testing.T) {
			wcSame(t, wcAccepts(t, c.action, c.body), c.want)
		})
	}
}

func TestWorkContractUnknownAction(t *testing.T) {
	valid := map[string]string{}
	for _, s := range wcSpecs() {
		valid[s.action] = s.body()
	}
	for _, action := range []string{
		"", " ", "unknown", "client", "client.", "project", "task", "project.delete", "client.update", "task.create",
		"Client.Create", "CLIENT.CREATE", "client.create ", " client.create", "client.create\n", "client/create", "project.assign;",
	} {
		for from, body := range valid {
			t.Run(fmt.Sprintf("%q with the %s body", action, from), func(t *testing.T) {
				wcRejects(t, action, body)
			})
		}
	}
}

func TestWorkContractMalformedEnvelope(t *testing.T) {
	for _, s := range wcSpecs() {
		t.Run(s.action, func(t *testing.T) {
			wcSame(t, wcAccepts(t, s.action, s.body()), wcAccepts(t, s.action, s.body()))
			// Every proper prefix of a JSON object is malformed, including empty.
			body := s.body()
			for i := range len(body) {
				wcRejects(t, s.action, body[:i])
			}
			for _, bad := range []string{
				``, ` `, "\n", `null`, `[]`, `{}`, `""`, `"x"`, `1`, `true`, `x`, `{`, `}`, `{]`, `{,}`, `{"input":}`,
				`[` + s.body() + `]`, `"` + s.body() + `"`,
				s.body() + s.body(), s.body() + ` x`, s.body() + `,`, s.body() + `}`, s.body() + "\x00", "\x00" + s.body(),
				`{'id':'x'}`, strings.Replace(s.body(), `"input"`, `input`, 1),
				strings.Replace(s.body(), `}`, `,}`, 1), strings.TrimSuffix(s.body(), `}`) + `,}`,
			} {
				wcRejects(t, s.action, bad)
			}
			if _, err := decodeCommand(s.action, nil); err == nil {
				t.Fatal("nil body accepted")
			}
		})
	}
}

// Envelope members: required, allowed and forbidden by action.
func TestWorkContractEnvelope(t *testing.T) {
	for _, s := range wcSpecs() {
		t.Run(s.action, func(t *testing.T) {
			in := wcObject(s.input)
			top := s.top(s.input)
			body := func(f []wcField) string { return wcObject(f) }

			for _, v := range []string{``, `null`, `[]`, `"x"`, `1`, `true`, `{}`} {
				if v == `` {
					wcRejects(t, s.action, body(wcWithout(top, "input")))
					continue
				}
				wcRejects(t, s.action, body(wcWith(top, "input", v)))
			}
			wcRejects(t, s.action, body(wcPlus(top, wcField{"input", in})))
			wcRejects(t, s.action, body(wcPlus(top, wcField{`input`, in})))
			wcRejects(t, s.action, body(wcRename(top, "input", "Input")))
			wcRejects(t, s.action, body(wcRename(top, "input", "INPUT")))
			wcRejects(t, s.action, body(wcPlus(top, wcField{"Input", in})))

			// Unknown, caller-authority and wrong-case envelope members.
			for _, k := range append([]string{"extra", "payload", "data", "ID", "ChildId", "childID"}, wcAuthorityKeys...) {
				wcRejects(t, s.action, body(wcPlus(top, wcField{k, `"` + wcParent + `"`})))
				wcRejects(t, s.action, body(wcPlus(top, wcField{k, `null`})))
				wcRejects(t, s.action, body(append([]wcField{{k, `1`}}, top...)))
			}

			// id and childId: required exactly where the action addresses an aggregate.
			ids := []struct{ key, val string }{{"id", s.id}, {"childId", s.child}}
			for _, x := range ids {
				if x.val == "" {
					for _, v := range []string{wcQ(wcParent), `null`, `""`, `1`} {
						wcRejects(t, s.action, body(wcPlus(top, wcField{x.key, v})))
					}
					continue
				}
				wcRejects(t, s.action, body(wcWithout(top, x.key)))
				for _, v := range []string{`null`, `1`, `true`, `[]`, `{}`, `[` + x.val + `]`} {
					wcRejects(t, s.action, body(wcWith(top, x.key, v)))
				}
				wcRejects(t, s.action, body(wcPlus(top, wcField{x.key, x.val})))
				wcRejects(t, s.action, body(wcPlus(top, wcField{x.key, wcQ(wcClient)})))
				wcRejects(t, s.action, body(wcPlus(top, wcField{wcEscape(x.key), x.val})))
				wcRejects(t, s.action, body(wcPlus(top, wcField{wcEscape(x.key), wcQ(wcClient)})))
				wcRejects(t, s.action, body(wcRename(top, x.key, wcTitle(x.key))))
				wcRejects(t, s.action, body(wcRename(top, x.key, strings.ToUpper(x.key))))
			}
		})
	}
}

// Fields every action shares: each required input member is required, typed,
// unique (also when escaped) and matched case-sensitively; nothing else is
// allowed.
func wcInputSuite(t *testing.T, s wcSpec) {
	t.Helper()
	with := func(in []wcField) string { return wcObject(s.top(in)) }
	wcAccepts(t, s.action, s.body())

	wcRejects(t, s.action, with(nil))
	for _, f := range s.input {
		k := f.key
		t.Run(k, func(t *testing.T) {
			wcRejects(t, s.action, with(wcWithout(s.input, k)))
			wcRejects(t, s.action, with(wcWith(s.input, k, `null`)))
			for _, w := range s.wrong[k] {
				wcRejects(t, s.action, with(wcWith(s.input, k, w)))
			}
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{k, f.val})))
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{wcEscape(k), f.val})))
			wcRejects(t, s.action, with(append([]wcField{{wcEscape(k), f.val}}, s.input...)))
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{k, `null`})))
			wcRejects(t, s.action, with(wcRename(s.input, k, wcTitle(k))))
			wcRejects(t, s.action, with(wcRename(s.input, k, strings.ToUpper(k))))
			wcRejects(t, s.action, with(wcPlus(wcWithout(s.input, k), wcField{wcTitle(k), f.val})))
		})
	}

	own := map[string]bool{}
	for _, f := range s.input {
		own[f.key] = true
	}
	if s.action == "project.create" {
		for _, k := range []string{"assignments", "county", "estimatedPoints", "estimatedFieldMinutes", "targetDate"} {
			own[k] = true
		}
	}
	for _, f := range wcEveryInputKey {
		if own[f.key] {
			continue
		}
		t.Run("foreign member "+f.key, func(t *testing.T) {
			wcRejects(t, s.action, with(wcPlus(s.input, f)))
		})
	}
	for _, k := range append([]string{"extra", "id", "childId", "input", "Input"}, wcAuthorityKeys...) {
		t.Run("unknown member "+k, func(t *testing.T) {
			for _, v := range []string{`"x"`, `null`, `1`, `true`, `{}`, `[]`, wcQ(wcStaff1)} {
				wcRejects(t, s.action, with(wcPlus(s.input, wcField{k, v})))
			}
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{wcEscape(k), `"x"`})))
		})
	}
}

func wcSpecFor(t *testing.T, action string) wcSpec {
	t.Helper()
	for _, s := range wcSpecs() {
		if s.action == action {
			return s
		}
	}
	t.Fatalf("no spec for %s", action)
	return wcSpec{}
}

func TestWorkContractClientCreate(t *testing.T) {
	s := wcSpecFor(t, "client.create")
	wcInputSuite(t, s)
	with := func(in []wcField) string { return wcObject(s.top(in)) }
	for _, kind := range []string{"person", "organization"} {
		got := wcAccepts(t, s.action, with(wcWith(s.input, "kind", wcQ(kind))))
		if got.Input.Kind != kind || got.ID != "" || got.ChildID != "" {
			t.Fatalf("kind %q decoded as %+v", kind, got)
		}
	}
	// Create commands name no aggregate.
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"id", `null`}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"id", `""`}, {"input", wcObject(s.input)}}))
}

func TestWorkContractProjectCreate(t *testing.T) {
	s := wcSpecFor(t, "project.create")
	wcInputSuite(t, s)
	with := func(in []wcField) string { return wcObject(s.top(in)) }

	// proposal distinguishes a proposal from a direct job and has no default.
	for _, want := range []bool{true, false} {
		got := wcAccepts(t, s.action, with(wcWith(s.input, "proposal", fmt.Sprint(want))))
		if got.Input.Proposal != want {
			t.Fatalf("proposal %v decoded as %v", want, got.Input.Proposal)
		}
	}
	wcRejects(t, s.action, with(wcWithout(s.input, "proposal")))
	wcRejects(t, s.action, with(wcPlus(s.input, wcField{"proposal", `false`})))
	wcRejects(t, s.action, with(wcPlus(wcWith(s.input, "proposal", `false`), wcField{"proposal", `true`})))
	wcRejects(t, s.action, with(wcPlus(wcWith(s.input, "proposal", `false`), wcField{`proposal`, `true`})))
	wcRejects(t, s.action, with(wcPlus(wcWith(s.input, "proposal", `true`), wcField{`proposal`, `false`})))

	// Create commands name no aggregate.
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))

	// Optional members: typed, unique, case sensitive, absent means absent.
	optional := []wcField{
		{"county", `"Albany"`}, {"estimatedPoints", `3`}, {"estimatedFieldMinutes", `90`}, {"targetDate", `"2026-01-22"`},
		{"assignments", `[` + wcAssignment + `]`},
	}
	for _, f := range optional {
		t.Run("optional "+f.key, func(t *testing.T) {
			base := wcPlus(s.input, f)
			wcAccepts(t, s.action, with(base))
			wcRejects(t, s.action, with(wcPlus(base, f)))
			wcRejects(t, s.action, with(wcPlus(base, wcField{wcEscape(f.key), f.val})))
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{wcTitle(f.key), f.val})))
			wcRejects(t, s.action, with(wcPlus(s.input, wcField{strings.ToUpper(f.key), f.val})))
			var wrong []string
			switch f.key {
			case "county", "targetDate":
				wrong = wcScalarWrong
			case "assignments":
				wrong = []string{`{}`, `"x"`, `1`, `true`}
				for _, e := range wcBadElements {
					wrong = append(wrong, `[`+e+`]`, `[`+wcAssignment+`,`+e+`]`)
				}
			default:
				wrong = wcNumberWrong
			}
			for _, w := range wrong {
				wcRejects(t, s.action, with(wcPlus(s.input, wcField{f.key, w})))
			}
		})
	}
	bare := wcAccepts(t, s.action, s.body())
	if bare.Input.EstimatedPoints != nil || bare.Input.EstimatedFieldMinutes != nil || len(bare.Input.Assignments) != 0 ||
		bare.Input.County != "" || bare.Input.TargetDate != "" {
		t.Fatalf("absent optional members were invented: %+v", bare.Input)
	}
	zero := wcAccepts(t, s.action, with(wcPlus(s.input, wcField{"estimatedPoints", `0`}, wcField{"estimatedFieldMinutes", `0`})))
	if zero.Input.EstimatedPoints == nil || *zero.Input.EstimatedPoints != 0 || zero.Input.EstimatedFieldMinutes == nil || *zero.Input.EstimatedFieldMinutes != 0 {
		t.Fatalf("explicit zero estimates must stay distinguishable from absent: %+v", zero.Input)
	}
	// Domain semantics stay with the service: a structurally valid blank is decoded.
	wcAccepts(t, s.action, with(wcWith(s.input, "name", `"   "`)))
}

func TestWorkContractProjectAssign(t *testing.T) {
	s := wcSpecFor(t, "project.assign")
	wcInputSuite(t, s)
	with := func(in []wcField) string { return wcObject(s.top(in)) }

	// The list is required but may be empty; null and omitted are errors.
	got := wcAccepts(t, s.action, with([]wcField{{"assignments", `[]`}}))
	if got.ID != wcParent || got.Input.Assignments == nil || len(got.Input.Assignments) != 0 {
		t.Fatalf("empty list decoded as %+v", got)
	}
	wcRejects(t, s.action, with([]wcField{{"assignments", `null`}}))
	wcRejects(t, s.action, with(nil))
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", `{"assignments":null}`}}))
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", `{"Assignments":[]}`}}))

	// Order and every element are preserved.
	two := wcAccepts(t, s.action, with([]wcField{{"assignments", `[` + wcAssignment + `,{"staffId":"` + wcStaff2 + `","duty":"field"}]`}}))
	wcSame(t, two, work.Command{ID: wcParent, Input: work.Input{Assignments: []work.Assignment{{StaffID: wcStaff1, Duty: "lead"}, {StaffID: wcStaff2, Duty: "field"}}}})

	// The assignment names the project only through id.
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"input", wcObject(s.input)}}))
	// Project fields are not part of an assignment command.
	for _, f := range []wcField{{"name", `"x"`}, {"proposal", `true`}, {"clientId", wcQ(wcClient)}, {"county", `"x"`}} {
		wcRejects(t, s.action, with(wcPlus(s.input, f)))
	}
}

func TestWorkContractTaskStatus(t *testing.T) {
	s := wcSpecFor(t, "task.status")
	wcInputSuite(t, s)
	with := func(in []wcField) string { return wcObject(s.top(in)) }

	got := wcAccepts(t, s.action, s.body())
	wcSame(t, got, work.Command{ID: wcParent, ChildID: wcChild, Input: work.Input{Status: "done"}})

	// Both identifiers are required, and neither may stand in for the other.
	wcRejects(t, s.action, wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"childId", wcQ(wcChild)}, {"input", wcObject(s.input)}}))
	wcRejects(t, s.action, wcObject([]wcField{{"input", wcObject(s.input)}}))
	// Other task fields are not part of a status change.
	for _, f := range []wcField{{"title", `"x"`}, {"assigneeId", wcQ(wcStaff1)}, {"dueAt", `"2026-01-22T00:00:00Z"`}, {"primary", `true`}} {
		wcRejects(t, s.action, with(wcPlus(s.input, f)))
	}
}

func TestWorkContractDeniesCallerAuthority(t *testing.T) {
	for _, s := range wcSpecs() {
		t.Run(s.action, func(t *testing.T) {
			for _, k := range wcAuthorityKeys {
				for _, name := range []string{k, wcTitle(k), strings.ToUpper(k), wcEscape(k)} {
					for _, v := range []string{`"260001"`, `"P-260001"`, `"` + wcStaff2 + `"`, `1`, `null`, `{}`} {
						extra := wcField{name, v}
						wcRejects(t, s.action, wcObject(s.top(wcPlus(s.input, extra))))
						wcRejects(t, s.action, wcObject(wcPlus(s.top(s.input), extra)))
						wcRejects(t, s.action, wcObject(append([]wcField{extra}, s.top(s.input)...)))
					}
				}
			}
			// The same keys may not hide inside an assignment either.
			if s.action == "project.assign" {
				for _, k := range wcAuthorityKeys {
					if k == "staffId" {
						continue
					}
					item := `{"staffId":"` + wcStaff1 + `","duty":"lead","` + k + `":"x"}`
					wcRejects(t, s.action, wcObject(s.top([]wcField{{"assignments", `[` + item + `]`}})))
				}
			}
		})
	}
}

func TestWorkContractRepeatable(t *testing.T) {
	cases := wcValidCases()
	var wg sync.WaitGroup
	errs := make(chan string, 16*len(cases))
	for range 16 {
		for _, c := range cases {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := decodeCommand(c.action, []byte(c.body))
				if err != nil || !reflect.DeepEqual(wcNorm(got), wcNorm(c.want)) {
					errs <- fmt.Sprintf("%s: %+v, %v", c.name, got, err)
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}

	// Results do not alias the body or each other: editing one does not change
	// a later decode.
	body := wcObject([]wcField{{"id", wcQ(wcParent)}, {"input", `{"assignments":[` + wcAssignment + `]}`}})
	raw := []byte(body)
	first, err := decodeCommand("project.assign", raw)
	if err != nil || len(first.Input.Assignments) != 1 {
		t.Fatalf("decode: %+v, %v", first, err)
	}
	first.Input.Assignments[0].Duty = "tampered"
	for i := range raw {
		raw[i] = 'x'
	}
	second, err := decodeCommand("project.assign", []byte(body))
	if err != nil || len(second.Input.Assignments) != 1 || second.Input.Assignments[0].Duty != "lead" {
		t.Fatalf("second decode changed: %+v, %v", second, err)
	}
}

// wcRejectsEscaped rejects body after proving the bytes sent to the decoder
// really contain the JSON unicode escape, not its decoded character.
func wcRejectsEscaped(t *testing.T, action, body, escaped string) {
	t.Helper()
	if escaped == "" || escaped[0] != 92 {
		t.Fatalf("test bug: escape %q must start with a backslash", escaped)
	}
	if !strings.Contains(body, escaped) {
		t.Fatalf("test bug: wire bytes %q lack escape %q", body, escaped)
	}
	wcRejects(t, action, body)
}

// A duplicate name is still a duplicate when one spelling uses a JSON unicode
// escape: the envelope member input (u0069 is "i") for every action.
func TestWorkContractEscapedDuplicateInput(t *testing.T) {
	esc := wcEscape("input")
	for _, s := range wcSpecs() {
		t.Run(s.action, func(t *testing.T) {
			wcAccepts(t, s.action, s.body())
			top := s.top(s.input)
			in := wcObject(s.input)
			for _, v := range []string{in, `{}`, `null`, `"x"`} {
				dup := wcField{esc, v}
				first := wcField{`input`, in}
				// Escaped duplicate after, and before, the literal member.
				wcRejectsEscaped(t, s.action, wcObject(wcPlus(top, dup)), esc)
				wcRejectsEscaped(t, s.action, wcObject(append([]wcField{dup}, top...)), esc)
				// Escaped member first, literal member second.
				wcRejectsEscaped(t, s.action, wcObject(append(wcWithout(top, "input"), dup, first)), esc)
			}
			// Both spellings escaped.
			wcRejectsEscaped(t, s.action, wcObject(append(wcWithout(top, "input"), wcField{esc, in}, wcField{esc, in})), esc)
		})
	}
}

// The same for the project.create input member proposal (u0070 is "p"): the
// explicit boolean cannot be supplied twice, whatever the spelling or order.
func TestWorkContractEscapedDuplicateProposal(t *testing.T) {
	esc := wcEscape("proposal")
	var spec wcSpec
	for _, s := range wcSpecs() {
		if s.action == "project.create" {
			spec = s
		}
	}
	if spec.action == "" {
		t.Fatal("test bug: project.create spec missing")
	}
	wcAccepts(t, spec.action, spec.body())
	with := func(in []wcField) string { return wcObject(spec.top(in)) }
	base := wcWithout(spec.input, "proposal")
	for _, a := range []string{`true`, `false`} {
		for _, b := range []string{`true`, `false`, `null`, `"true"`} {
			lit := wcField{`proposal`, a}
			dup := wcField{esc, b}
			// Literal then escaped, escaped then literal, and both escaped.
			wcRejectsEscaped(t, spec.action, with(wcPlus(base, lit, dup)), esc)
			wcRejectsEscaped(t, spec.action, with(wcPlus(base, dup, lit)), esc)
			wcRejectsEscaped(t, spec.action, with(wcPlus(base, wcField{esc, a}, dup)), esc)
		}
	}
	// Escaped duplicate appended to, or leading, the full valid input.
	wcRejectsEscaped(t, spec.action, with(wcPlus(spec.input, wcField{esc, `true`})), esc)
	wcRejectsEscaped(t, spec.action, with(append([]wcField{{esc, `false`}}, spec.input...)), esc)
}
GO

expected_tests="$(grep -c '^func TestWorkContract' "$test_file")"
if ((expected_tests < 1)); then
    printf 'FAIL: no work contract tests were generated\n' >&2
    exit 1
fi

status=0
output="$(
    GOPROXY=off GOFLAGS=-mod=readonly GOWORK=off \
        go -C "$module" test -count=1 -v ./internal/httpapi -run '^TestWorkContract' 2>&1
)" || status=$?

passed="$(grep -c '^--- PASS: TestWorkContract' <<<"$output" || true)"

if ((status != 0)); then
    printf '%s\n' "$output" >&2
    printf 'FAIL: work contract tests exited with status %d\n' "$status" >&2
    exit 1
fi

if ((passed < expected_tests)); then
    printf '%s\n' "$output" >&2
    printf 'FAIL: %d top-level tests passed, expected %d\n' "$passed" "$expected_tests" >&2
    exit 1
fi

printf '%d work contract tests passed\n' "$passed"
