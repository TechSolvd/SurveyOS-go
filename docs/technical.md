# Employee application technical specification

The [API contract](../api/openapi.yaml) and [employee workflows](functional.md)
cover E1–E11 under [A1–A4](decisions.md). E12 rehearses the integrated
application with synthetic data. Track verification separately from
production rollout in the [backlog](backlog.md).

## N01 · Authentication and session lifecycle

[ADR 0003](adr/0003-identity.md) approves Kinde as the initial production
adapter. Configure mandatory MFA and reject a verified ID token unless its
authentication context is `mfa` or `phr`. Reject unsigned or wrong-key tokens,
absent or mismatched nonce, multiple audiences and a mismatched authorized
party whenever present. Do not use provider permissions, email or organization
membership for access. Test through synthetic OIDC responses and a deterministic
adapter that cannot be enabled by a request or production configuration.

Use the [OpenID Connect code flow](https://openid.net/specs/openid-connect-core-1_0.html)
with [PKCE S256](https://www.rfc-editor.org/rfc/rfc9700.html), an exact registered
callback and a short-lived, single-use state bound to the browser. Verify nonce,
signature against configured issuer keys, algorithm allowlist, issuer, audience,
authorized party where applicable, expiry and required MFA assurance. Reject
unknown identities, reused state, unregistered return paths and missing assurance.
No automatic enrollment. Bootstrap the first administrator by reviewed operator
action with audit evidence. Block removal of the last active administrator.

Issue a random 32-byte opaque session identifier in a Secure, HttpOnly,
SameSite=Lax `__Host-` cookie at path / with no Domain. Store only the digest
of the identifier. Rotate on sign-in or privilege changes. Use 30 minutes
idle and 8 hours absolute. Logout invalidates the session server-side. Require
the exact trusted Origin and a session-bound CSRF token on unsafe operations,
including uploads and logout. Reject cross-origin API access. Keep the login
callback separate with the single-use binding above. Apply rate and size limits
before parsing. Return 429 with retry guidance for throttled requests.

Test invalid callback, expired cookie, replay after logout, revocation with an
open tab and missing CSRF. Expect zero business mutations. Configure TLS at
the trusted edge, deny framing, disallow inline scripts and set no-store on
private responses. Clear Query caches on logout or principal change. Never
persist private API results or tokens to browser storage. See OWASP guidance on
[sessions](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
and [CSRF](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html).

## N02 · Authorization matrix

A2 requires PostgreSQL to store application UUIDs, exact external bindings,
staff relationships, roles, permissions and their office assignments. Future
client access also belongs in PostgreSQL. No client login exists in Phase 1.

Check current active staff, office grant, action, parent association and record
state at the server. Scope each role separately before combining permissions.
An employee grant in one office cannot extend a billing grant in another.
Bind every parent and child through database joins. Never trust a principal,
scope, price total or access flag supplied by the caller.

| Grant within one office | Permitted actions | Limits |
| --- | --- | --- |
| Administrator | Manage office memberships and grants for operator-provisioned staff | No self-elevation, cross-office grant or implicit business data access |
| Coordinator | Directory, intake, project lifecycle, tasks, proposals, scheduling, scoped time review, issue triage | Operational and proposal files, including retirement. No invoice or payment rights |
| Employee | Assigned project summary, own task completion, assigned visits, own time and corrections, own issues, operational file upload/read | Require current project assignment for project access. Exclude client directory, fees, billing and other staff time |
| Billing | Minimum project and bill-to details, billable effort, invoices, receipts, financial reports | Billing files only, including retirement. No lifecycle or time edits |
| Auditor | Filtered audit history | No business writes, raw file or session access |

For F11, allow coordinators to maintain production records and
assigned employees to read them. For F12 allow employees to file and view
their own office reports, requiring assignment when linked to a project.
Default deny for every other action. An office administrator cannot change
firm-wide identity bindings or disable staff in other offices through a local
grant. Reserve identity provisioning, global disablement and recovery for
reviewed operators.

Follow [F01C revocation and re-entry](database.md). Removing the employee
role preserves unrelated grants. Terminating membership removes all office
grants. Global disablement ends memberships in every office. In each case
revoke sessions and atomically clear affected duties, recents and active
allocations, including on archived jobs. Preserve historical records. Test
that reinstating the employee grant alone restores no former assignment,
file, recent job or replay access.

Recheck authorization inside writes using consistent locks with revocation.
Apply the same predicates to search, autocomplete, counts, aggregates,
pagination, file versions, replay
and direct detail requests. Test each allowed action with a valid grant, wrong
office, wrong assignment, mismatched parent and revoked grant. Confirm no
foreign identifier, total, private field or byte is returned.

## N03 · Contract and UI

Use `/api/v1` for JSON except file streams. Representative operations follow.
All paths require an employee session. Auth initiation and callback are separate.

| Method and path | Input | Success |
| --- | --- | --- |
| GET /me | Session | 200 with local user UUID, display name, session CSRF token and office permissions |
| POST /logout | Session, exact Origin and X-CSRF-Token | 204 and expired session cookie |
| GET /members | Office UUID and grants.manage | 200 with provisioned staff, versions and current roles |
| PUT /offices/{officeId}/members/{staffId}/roles | Complete role set, quoted If-Match version, random UUIDv4 Idempotency-Key, trusted Origin and X-CSRF-Token | 200 with committed version. Empty roles end membership |
| GET /audit | Office UUID and audit.read | 200 with up to 25 recent event summaries |
| GET /dashboard | Office, permitted filters, cursor, limit | 200 with as-of instant, scoped counts and work rows |
| GET /projects/{projectId} | Office and project UUIDs | 200 with role-specific detail and strong ETag |
| POST /leads/{id}/conversion | Office, client selection, job name, proposal choice and lead version. Read site and service under lock | 201 with project reference and Location |
| POST /offices/{officeId}/commands/project.stage | Project, destination, reason and review outcome where required | 200 with project ID and version |
| POST /offices/{officeId}/commands/proposal.decide | Project and revision IDs, decision, decision maker, ready proposal evidence version and decision time | 200 with project ID and version |
| GET /visits | Office, queue, optional project, date range, cursor and limit | 200 with scoped agenda |
| GET /billable-effort | Office and project UUIDs | 200 with billable minutes and billable field minutes |
| GET /billing | Office, search and cursor | 200 with billing rows and office totals |
| GET /issues | Office, optional project, queue and cursor | 200 with permitted reports and active count |
| POST /offices/{officeId}/projects/{projectId}/documents/{category} | Title, bounded multipart file and category | 202 with quarantine status and version ID |
| GET /offices/{officeId}/projects/{projectId}/documents/{category}/{documentId}/{versionId} | Matching authorized pair | 200 attachment only after release |
| POST /offices/{officeId}/commands/payment.record | Invoice ID, amount, paidOn and reference | 201 with invoice ID and version |

Use UUID strings, UTC RFC 3339 timestamps with explicit offset on input, local
ISO dates for deadlines, whole minutes and decimal strings for money. Reject
unknown write fields, duplicate keys, illegal enum values and excessive precision.
Use server-generated identifiers. Allowlist sorts with an ID tie-breaker. Default
25 rows, maximum 100. Bind opaque cursors to scope, filters and order. Compute
counts and rows against one snapshot. Changing filters resets the cursor.
Recompute scope on each page. A live list can change between requests.

Return a stable error code, request ID and safe field errors. Use 400 for malformed
input, 401 for absent/expired identity, 403 for forbidden functions or CSRF, 404
for unavailable or inaccessible objects, 409 for domain conflicts, 412 for stale
version, 428 for missing required version, 413 for excessive size and 422 for
invalid field semantics. Do not expose SQL, stack traces or storage identifiers.
Use 503 for unavailable dependencies. On a conflict preserve the form, show the
current permitted values and require explicit resolution. Never retry a mutation
with a new key after a timeout. Test loading, empty, partial permissions, failure,
retry and stale data with keyboard-only navigation, visible focus, labeled
controls, error summaries and status text independent of color at 360 and 1280 px.

### Office commands and project reads

`GET /dashboard` accepts officeId, q, queue (mine, office or archive), stage, duty,
due (overdue, today or upcoming), hold (yes or no) and cursor with an optional limit of 1 to 100. Use the same
office for `GET /projects/{projectId}`, `GET /clients` (q, cursor) and
`GET /workers`. Directory and worker lookup require coordinator access.
The dashboard and directory return 25 rows per page by default. The detail ETag covers the exact visible JSON. Use the parent version for command preconditions. A detail read alone
cannot change recents.

`POST /offices/{officeId}/commands/{action}` uses JSON with input and,
where applicable, parent id and childId. Require an exact Origin, session
CSRF and a fresh random UUIDv4 Idempotency-Key. Quote the current parent
version in If-Match except for client.create, lead.create, project.create,
issue.create and project.view. Return the parent UUID and version. The four
creates above, lead.convert, invoice.create and payment.record return 201.
Other commands return 200.

| Action | Input fields |
| --- | --- |
| client.create, client.edit | kind (person or organization), name (at most 1024 UTF-8 bytes), billingAddress |
| client.archive | Empty object |
| contact.create, contact.edit | name, phone or email, optional primary |
| contact.primary, contact.retire | Empty object |
| project.create | clientId, name, service, siteAddress, explicit proposal boolean, optional county, targetDate, estimatedFieldMinutes, estimatedPoints, assignments and initial terms for proposals |
| proposal.draft | terms with recipient, scope, deliverables, timeline, fee, deposit, validUntil and optional assumptions and exclusions |
| proposal.send | Empty input, childId names the draft |
| proposal.decide | outcome (accepted or rejected), decisionMaker, decidedAt, evidenceVersionId. Use the sent revision as childId |
| project.stage | stage, reason for skip, cancellation or rework, outcome (approved or rework) on leaving review |
| project.assign | Complete assignments list of staffId and duty, including empty for removal |
| task.create, task.edit | title, optional assigneeId and dueAt with UTC offset up to ±14:00 and microsecond precision |
| task.status | status |
| project.view | Empty object |
| project.hold, project.restore | reason |
| project.resume, project.archive | Empty object |
| project.points | collectedPoints as a nonnegative integer |
| visit.create, visit.edit | title, activity, startsAt, endsAt, staffIds and optional location, notes and allDay |
| visit.status | status (confirmed, completed or cancelled) |
| time.create | activity, startedAt, billable, either endedAt or minutes, optional note |
| time.correct | Replacement entry fields and reason |
| time.void | reason |
| invoice.create | invoiceNumber, recipient, amount and optional notes |
| invoice.send | issuedOn, dueOn |
| invoice.void, payment.reverse | reason |
| payment.record | amount, paidOn, reference |
| project.production | record with recordType and type-specific fields |
| issue.create | kind, module, priority, title, description and optional projectId, reproduction, expected and actual |
| issue.assign | assigneeId |
| issue.status | status and resolution when resolving |

An existing contact or task requires childId. Project numbers come from
PostgreSQL under [ADR 0008](adr/0008-numbering.md). Every project child
change checks the project version. Never infer authority from a displayed role.

### Agenda, effort and job lifecycle

For visits and time, use the project as parent. Supply childId for an existing
visit or time entry. On `GET /visits`, select queue mine (project and crew
assignment), office or unstaffed (coordinator). Filter by officeId, projectId
and overlapping RFC 3339 bounds from and until. Order by startsAt and UUID.
Use cursor and limit (1–100). Visit cursors continue after the last start time
and visit ID, even if the previous job leaves the queue between requests.
Coordinators schedule assigned employees on
working jobs. Keep notes private to coordinators. Check each offset against
the office zone, including both midnights of an all-day visit. Treat planned
and confirmed reservations as half-open across offices. An edit returns a
visit to planned. Releasing a crew assignment can leave a visit unstaffed.

Time requires current employee assignment even for a coordinator. Record
only one's own actual intervals at minute precision. Check active overlaps
across offices. Corrections void and replace atomically. A hold or terminal
stage blocks new time and point updates. Currently assigned employees may
still correct or void their own active entries with a reason. Both commands
require a current project version. Archive blocks both until restoration.
The project returns
personal timeEntries and scoped effort totals. The dashboard returns
personalEffort for current assignments. Billing can request only
billableMinutes and billableFieldMinutes via `GET /billable-effort` with
officeId and projectId. Point counts do not derive from scheduled or worked time.

Coordinators can hold and resume without changing stage. Keep visits visible
during a hold. Coordinators may cancel open or in-progress tasks and
outstanding visits on hold. Resume before other task changes or rescheduling.
A coordinator may also cancel the job before delivery
once all tasks and visits are closed. Clear the hold in the same transaction
and retain its history. No other stage transition is allowed on hold. Filter
heldCount and openVisits with the dashboard rows. Keep holdReason restricted
to coordinators. Resolve tasks and visits before closing work. Archive only
terminal projects with no draft invoice or unpaid balance. Use the coordinator
archive queue to search by original proposal number and restore with a reason.
Exclude archived projects from ordinary detail and recents.

### Billing

`GET /billing` uses officeId, optional q and cursor. Return 25 rows per page.
Search by client, project or invoice. Keep office totals independent of search
and retain archived work as read-only history. Use the project ID and version
for invoice.create, then the invoice ID and version for subsequent invoice and
payment commands. Supply the payment childId for reversal. Invoice numbers
are unique per office and receipt references per invoice. Send dates as
YYYY-MM-DD and positive amounts as decimal strings with at most 12 integer
and two fractional digits. No schedule or time entry posts a payment.

### Production and support

Coordinators write `project.production` on active, unheld jobs starting in
research. Assigned employees can read the project's production records,
readiness and area totals. Readiness is unavailable without applicable items.

| recordType | Required fields | Optional fields |
| --- | --- | --- |
| research | topic, status | finding, source and checkedById (source and assigned checker required at completion) |
| recording | kind, jurisdiction, source, book and page or instrument | recordedOn, paired documentId and documentVersionId |
| adjoiner | ownerName, source | parcelReference, address, zoning, lot, subdivision |
| link | adjoinerId, recordingId | — |
| control | pointNumber, northing, easting, units, systemName, horizontalDatum, source | marker, elevation with verticalDatum, geoidModel, scaleFactor, observedOn |
| primary | controlId | — |
| note | kind, position, body | — |
| legend | code, label | symbol |
| limits | lotSqft, source | watershed, either allowedSqft or allowedPercent |
| surface | category, description, areaSqft, included | — |
| include | surfaceId, included | — |

Preserve recording identifiers as text. Require a ready operational document
version from the same project for a file reference. Replace the primary
control atomically and calculate area from included surfaces only.

`GET /issues` takes officeId, optional projectId, cursor and queue (all,
active or closed). Count active reports in the authorized scope independently
of queue. Coordinators triage office reports. Employees see their own reports
and require current assignment on linked projects. Use the issue ID and
version for changes. Assign an eligible office employee with the required
project assignment. Archiving hides linked reports from employees and prevents
new reports on that job. Coordinators retain the office triage queue and can
close existing reports without restoring or modifying the job. For archived
jobs, intersect archivedStaffIds with the active office worker list.
Move open reports to in_progress, resolved with a
resolution, then closed. Do not attach session or page context automatically.
Training guidance explains project readiness without rating personnel.

### Private files and storage

GET the upload path for a scoped version history with cursor and limit.
Supply title, file and optional documentId as multipart fields to append.
POST to the download path suffixed with /retire to retire that version.
Use the project version in If-Match. GET /storage returns the configuration
version, sanitized backends and migration jobs for an explicit system
administrator. POST /storage uses that version for administration.
All writes require a trusted Origin, session CSRF, a UUIDv4 Idempotency-Key
and quoted If-Match. See [the API](../api/openapi.yaml) and [operator guide](storage.md).

## N04 · Consistency and retries

[A3](adr/0004-consistency.md) is accepted for all Phase 1 business commands. Use a single transaction
for each business command, optimistic versions, appropriate database locks
and restricted append-only audit. Retention policy is a rollout prerequisite.
A lost role replacement response can be retried with the same request key
and precondition. Expect the original result version without a second write
even after a later change. Deny replay once the caller loses access.
Use a fresh read to get current membership. Login and logout follow the
one-use session rules in ADR 0004.

A decision updates the sent proposal revision. The server records the staff actor
and uses the audit timestamp for entry time, distinct from the external decision
time. A second decision cannot overwrite a terminal revision.

Require If-Match for changes to an existing aggregate, including conversion and
decision commands. Use strong validators that distinguish representation and
version. For POST commands require a random Idempotency-Key. Within the write
transaction, take a transaction advisory lock on a stable hash of staff, operation
and key. Look up the full tuple after acquiring the lock. Hash canonical validated
inputs including target, precondition and file digest when applicable. On replay
reauthorize first. For an identical committed request return the original outcome
reference without repeating the effect or reapplying the stale precondition.
Reject changed input with 409. Never cache private responses in receipts.
Insert the receipt with the actual resource, version and status before commit.
Use a 24-hour replay window. Permanent uniqueness rules still apply after
expiry. After the window, reconcile uncertain outcomes before resubmitting.

Lock shared rows in stable order by type and ID, then recheck version and
eligibility. Serialize competing conversions, revisions, payments and bookings
on their shared owner rows or constraints. Roll back on cancellation, failed
audit or any child failure. Retry only serialization or deadlock aborts within
the request deadline, at most twice, replaying the entire transaction. Surface
other failures without partial success. Race two independent PostgreSQL
connections in integration tests and assert final row counts, balances, history
and receipts. Inject failure after each write. A failed command leaves no
committed business effect. A lost response followed by replay creates one.

## N05 · Document isolation

Validate size during streaming, allowed extension and decoded file signature.
Allow PDF, JPEG and PNG up to 25 MiB each. Reject archives, executable content,
path components and ambiguous formats. Treat names as display text. Stream to
an exclusive random private object, calculate digest and size, then bind immutable
metadata to the authorized project and category. A failed transaction leaves
bytes inaccessible. Reconcile orphaned objects after a grace interval longer
than the upload deadline. Recheck the stored digest and version at scan time.
Release only on a clean result. Scanner outage leaves quarantine intact.
A rejected version cannot replace an earlier ready version. Restrict scanner
access to quarantine and the release operation. No external sample submission.

Recheck staff, assignment, category, parent and ready state for every download.
Verify integrity before release, record authorization before streaming and
record completion or interruption separately. Use attachment disposition, safe
filename encoding, nosniff and no-store. Test missing bytes, mismatched digest,
scanner timeout, spoofed type, oversized stream, unauthorized version and an
aborted response. Confirm zero bytes on denial and no false completion event.
See [OWASP file upload guidance](https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html).

## N06 · Audit and operations

Append actor, time, office, action, target, outcome, request correlation and
target version and reason code in the write transaction. Record failed authentication,
denials and failed operations separately from rolled-back writes. Separate
migration owner, runtime, scanner and audit reader privileges. Runtime may append
audit events but may neither change nor delete them. Test both denied SQL
operations. Keep credentials, cookies, links, raw bodies, query strings, client
names and document contents out of telemetry. Test with synthetic canaries.
Restrict logs and backups, encrypt in transit and at rest, and rotate keys
through the deployment secret manager.

Expose minimal liveness and private readiness probes. Fail readiness on
incompatible schema or unavailable database. Limit request, connection-pool and
statement timeouts. Drain on shutdown. Alert on sustained error rates, failed
audit writes, lock contention, stale quarantine and failed backups. For an
incident deny affected access, revoke sessions, preserve evidence and reconcile
transactions before resuming service. Never expose diagnostics through the SPA.

## N07 · Synthetic performance and recovery targets

The maintainer approved these targets for synthetic testing only on
2026-12-17. They do not set production service or recovery commitments.

- On a recorded 4 vCPU, 8 GiB test host with synthetic data across two offices,
  10,000 projects and 100,000 time entries, warm for one minute then exercise
  25 concurrent users for five minutes. At a mix of 80% dashboard reads and
  20% valid time writes, require p95 server latency under 500 ms for reads and
  1 s for writes. Require zero unexpected errors or scope leaks. Report counts,
  timings, query plans, tool versions and revision.
- Test a 15-minute recovery point and four-hour recovery time. Before launch
  and quarterly, restore encrypted database and immutable files to an isolated
  environment at a consistent point. Compare counts, references, digests, audit
  continuity and grants. Invalidate restored sessions. Reconcile
  grants, assignments and disabled identities against authoritative post-backup
  revocations before reopening access. Deny access where reconciliation fails.
  Keep missing files unavailable. Measure loss and elapsed time against
  targets. Do not release on failed reconciliation.
- Use a single migration runner and additive changes compatible with the prior
  release. Exercise backup, upgrade, smoke tests and binary rollback on a
  representative copy of synthetic data. If upgrade fails, stop rollout and
  verify schema and audit consistency before resuming. Use a reviewed forward
  repair or coordinated restore when a binary rollback cannot recover data.

## E3 lead contract

Issues [#10](https://github.com/TechSolvd/SurveyOS-go/issues/10) and
[#11](https://github.com/TechSolvd/SurveyOS-go/issues/11) use F04, the
coordinator grant, ADR 0004 for every command and ADR 0008 for allocation.
Apply the same office, origin, CSRF, idempotency, audit, strict JSON and
version rules as E2. Use the office command endpoint with the following
actions. Use an envelope with input only for creation, id and input otherwise.

| Action | Required input | Optional input |
| --- | --- | --- |
| lead.create | prospectName, service | email, phone, company, siteAddress, county, source, ownerId, priority, estimatedFee, notes, nextFollowupAt |
| lead.edit | Same full replacement as creation | Same fields as creation |
| lead.followup | channel, happenedAt, outcome | note, nextFollowupAt |
| lead.status | status (needs_details, qualified or lost) | |
| lead.archive | Empty object | |
| lead.convert | name (job), proposal (boolean), one client choice | clientId or all of kind, clientName, billingAddress |

Names are exact JSON fields. Values are strings except proposal. Semantic
validation requires email or phone on intake and edit. Use decimal text for
estimatedFee (nonnegative, at most 12 whole and two fractional digits).
Use offset timestamps as for task deadlines. Priority defaults to normal.
Owners are active office employees. Empty optional strings are treated as
omitted. A conversion must supply exactly one complete client shape even
if some values are empty. Preserve the original intake independently
of edits. An attempt records the actor and replaces the reminder, clearing it
when omitted. Qualifying requires a site. A qualified record cannot lose its
required details. Terminal records are read-only except dedicated archive.

GET /api/v1/leads requires officeId. queue defaults to open. Also support due,
terminal and archived. Due means a non-null next contact at or before the
snapshot instant on an open lead. Order by high, normal, low then earliest
due time with nulls last, then UUID. Use the E2 scope signature and continue after the last
priority, time and UUID so removals cannot skip untouched rows. A due cursor
binds the first page's cutoff to avoid shifting rows as time advances.
A fresh queue refreshes that cutoff. Each page checks live permissions and
record state. Reprioritizing or rescheduling a lead can move that edited
lead across the cursor, so refresh from page one to see the new order.
Each row includes
its original inquiry, attempts and any project link. The coordinator dashboard
shows the count and first five due reminders with access to the full queue.

A lead conversion uses the qualified inquiry's current site, service and county.
Choose an existing active local client or create one through the directory.
Use the same explicit proposal choice as E2. The conversion command returns
201 with the resulting project id, version and Location. The corresponding
POST /api/v1/leads/{id}/conversion takes officeId in the query and an input-only
body, with identical command semantics and replay scope. Conversion closes
the reminder. A direct job starts active in research. A proposal starts in quote.
