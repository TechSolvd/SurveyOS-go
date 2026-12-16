# Employee data model

**PostgreSQL 19.** The [DBML](surveyos.dbml) defines relations,
nullability, candidate keys, lookup indexes and foreign keys. This companion
specifies additional migration constraints and transactional rules. Neither
file applies DDL. Review with the [workflow scenarios](functional.md),
[legacy evidence](legacy.md) and [approval register](decisions.md).
The [access migration](../db/migrations/00001_access.sql) and
[command migration](../db/migrations/00002_commands.sql) implement employee
access, session state, receipts and audit history. The
[work migration](../db/migrations/00003_work.sql) adds the company number
ledger, client directory, project identifiers, assignments, tasks, history
and recents. The [lead migration](../db/migrations/00008_leads.sql) adds
the inquiry, attempts and a unique, office-bound project source. [Migration 9](../db/migrations/00009_direct_jobs.sql)
activates direct jobs and [migration 10](../db/migrations/00010_proposals.sql)
stores immutable proposal terms and decision evidence links.

## E1 · Employee access in PostgreSQL

A reviewed operator binds a verified external identity to a local `users.id`
UUID. Each `external_identities` row has its own UUID and an exact unique
`(issuer, subject)` pair with bytewise collation. Keep revoked pairs reserved.
A provider change requires a newly verified binding to the existing local
user. Revoke the old binding and its sessions. Never match email, names or
a subject alone, or transfer an existing binding to another user.

One local user can have at most one staff record. Employee access requires
that record, an active membership, an office role grant and a matching
`role_permissions` row. PostgreSQL owns the role and permission catalogs
and the employee relationships. Ignore provider roles and organization claims.
The migration seeds only E1 policy. It creates no employees, customers or
grants. Phase 2 will require an independently authorized customer relationship
and scoped client access in PostgreSQL. A shared user ID confers no such access.

The [sqlc queries](../db/queries/access.sql) resolve exact bindings through
`employee_scope`. Each authenticated read uses `current_employee_scope` to
recheck access, including the binding UUID, staff UUID and current staff
version. Database statement time must fall before absolute expiry and less
than 30 minutes after last use. Reject future last-use timestamps. The
absolute lifetime cannot exceed eight hours. A validated request advances last use under a session row lock
without extending absolute expiry. A change to roles revokes all sessions
for that staff UUID and increments its version across offices.

[Runtime grants](../db/runtime.sql) separate migration and operator privileges
from application writes. The runtime may append history and read only the
five columns needed for office filtering and event summaries. A trigger also
rejects updates, deletions and truncation. The API returns the latest 25
events for an authorized office. Global sign-in evidence remains restricted.
A separate bounded insert records failed requests after rollback. If storage
is unavailable the process logs a correlation ID and the failure evidence
may be incomplete. Alert on this condition.

A grant receipt is unique by acting staff UUID, operation and random UUID.
Hash the office, target, expected version and sorted role set. Serialize
competing uses of a key before checking expiry. Reuse after 24 hours replaces
only an expired receipt. Operators can clean up expired rows independently.
Production retention rules must be settled before rollout.

The [synthetic probes](../db/tests/access.sql) roll back all fixture data.
Run them after a fresh migration and a down/up cycle in a disposable database.
Use synthetic identities only under A7. Never import prior accounts or tokens.

## Identity, scope and history

- F01. One firm. An office owns its clients, leads, projects and numbers.
  One person can work in several offices. Keep ended memberships
  for referential integrity, remove their grants and revoke sessions on access
  loss. Serialize grant changes and global disable operations on affected
  office rows in sorted order before staff locks. Prevent concurrent removal
  of the last active administrator. Lock the staff row and bump its version on membership or grant changes.
  Restrict role codes to the approved access matrix. A project duty is an
  assignment, never an authorization grant.
- Store a digest of a random opaque session token. Require a 32-byte SHA-256
  digest, creation ≤ last use < absolute expiry, and check both idle timeout
  and absolute expiry on use. Lock/recheck the current access records before
  mutation. Deny missing, disabled, ended or revoked principals. Keep login
  attempts without an identified user out of business tables.
- Composite foreign keys protect office relationships even if a caller submits
  a valid ID from a different office. Repeated office IDs are constrained scope
  keys. Other children inherit office through their parent. Scope all queries,
  exports, joins, searches, counts and object lookups before pagination. Never
  accept a client-supplied actor. Verify current membership for any selected
  worker and check any referenced document belongs to the same project.
- Use UUID identities independent of business numbers. Require nonblank trimmed
  mandatory text, positive versions and revisions, finite dates, timestamps and
  numerics. Persist canonical uppercase, trimmed job and invoice numbers and
  office codes, with database checks. Never reuse a number after archival.
  Use the [company ledger](adr/0008-numbering.md) for jobs. Invoice rules are separate.
- Use restrictive foreign keys. Keep historical identities. Retire records
  through audited commands. No cascading business deletes or implicit office
  moves. Limit application privileges to required operations. Separate schema
  ownership, migration, restricted retention and runtime roles.
- Audit rows contain an allowlisted event description and correlation ID.
  Restrict change_facts to typed, non-sensitive state changes only.
  Preserve the principal, office and target when known. A target UUID and
  version identify an observation, not a live polymorphic relationship.
  Do not serialize input, credentials, file names or contact data. Deny runtime
  update, truncate and delete of audit and project history. Restrict inspection
  to authorized scope. Global events need explicit separate access.

### F01C · Revocation and re-entry

Treat `project_assignments` as current duties. Require active membership,
employee grant and current project assignment together for employee access.
Check the same eligibility on assignment and on task or visit allocation.
Never infer it from a historical task, visit, issue, time entry or receipt.

1. Terminating membership ends the office membership and removes all its
   grants. Removing only the employee role preserves unrelated grants. Global
   disablement disables the identity and ends memberships in every office.
   For all three operations revoke sessions, delete affected current duties
   and clear the viewer's affected recents in the same transaction. Do this
   even for archived jobs. Revoking access must never require restoring a job
   or changing its historical business facts.
2. On loss of the last duty for a job, including direct unassignment, clear
   open task assignees and remove that worker from planned and confirmed
   visits. Return affected confirmations to planned for coordinator review.
   Keep remaining reservations. Surface unstaffed visits in the reassignment
   queue and block confirmation or completion without eligible crew. Preserve
   completed and cancelled allocations, time and audit history. Record
   removals with duty, worker and affected IDs and bump each changed root's
   version once. Never make revocation wait for a replacement to be chosen.
3. Reinstatement never rebuilds duties or allocations. Require explicit grants
   and fresh assignments. Recheck access before returning counts, recents,
   visit details, downloads or replayed references. Exclude archived projects
   from recents. Reassign only through the ordinary eligibility and conflict
   checks.

Race each removal against allocation and a time write using the staff lock
and sorted project locks below. A write committed first must remain in
history. No stale assignment may survive or be recreated by a losing writer.
After re-entry with just the employee grant, test all former resources and
an old command key. Expect no disclosure. Reassign one job and verify that
the other remains inaccessible. Test office isolation and global revocation
separately, including an archived job restored after reinstatement.

## Command protocol

In a short pgx transaction at READ COMMITTED, acquire locks in a consistent
order. Lock participating staff by sorted UUID before client, lead, project
and then child rows. Use shared locks for unchanged authorization records,
exclusive locks for workers with conflict checks. If worker discovery required
a pre-read, revalidate the set after locking and restart on change. Each write
to a versioned root uses a conditional update on its expected version and
increments it once. Child collections without versions use their owner's version.
A stale version, missing grant or failed invariant rolls back all effects.
Serialize every project child mutation with its parent to exclude a concurrent
hold or archive. Check status again under lock.

For retryable creates, serialize the principal, operation and bounded request
key before creating resources, for example with a transaction advisory lock
over the tuple. Recheck the receipt after acquiring the lock. Compare a digest
of canonical parameters including office and parent IDs. A mismatch conflicts.
Reauthorize before replaying the original result reference. Never replay cached
private content. Write the receipt, changes and success audit together. Retain
the unique receipt through the approved retry window and purge only expired
receipts. Permanent business uniqueness still applies after expiry. For a lost
commit response retry with the same key. Bound retries on deadlocks and
serialization failures to the whole command. Record denied and failed attempts
separately from the aborted transaction.

## Workflow constraints and race tests

For each concurrent pair, use independent connections and a barrier before the
contested lock. Check results, persisted rows and audit cardinality after both
finish. Force audit insertion failure separately and verify zero partial writes.

### F02–F05 · Dashboard, directory and work

- `clients` and `contacts` replace the overloaded legacy client and portal
  account. Require a permitted person or organization kind. A partial unique
  index on contact client ID where primary and active prevents concurrent
  selection of two primary contacts. Edit contacts under client version.
  Preserve duplicate candidates for human reconciliation.
- Leads retain the inquiry as received. Append dated follow-ups under the lead
  lock and change the next reminder in the same commit. Conversion validates the
  active client, locks the qualified lead, writes the selected project kind, initializes
  history and marks the lead converted. A nullable unique lead reference permits
  direct jobs and ensures two conversions cannot create two jobs. Keep a losing
  request from leaving an orphan client. Lost or converted leads have no pending
  reminder. Preserve the source lead on archive.
  The intake snapshot contains the original nonempty business fields.
  Each attempt retains its own next-contact value, even after a later
  attempt clears the current reminder. The runtime cannot overwrite the
  original inquiry, mutate attempts or change a project source.
- Lock an existing client before the lead. For a new client, lock and check
  the lead before inserting any new rows. Mark it converted only after
  creating the project and initial history. Store a single 24-hour conversion
  receipt pointing at the project. A stale competing command must leave no
  client, number, project, success audit or receipt.
- Migration 9 sets the initial stage from the allocated identifier on insert.
  Existing direct quotes move to research with a version increment, audit
  event and history entry. Holds and prior history remain intact. Rollback
  removes initialization without rewinding active projects.
- Check project stage against the F05 vocabulary. Enforce hold instant and reason
  together, no held terminal job and archive only for terminal jobs. Append
  history with resulting flags and the matching audit event on creation and
  every project version advance, including assignments, tasks and restore.
  Stage history displays only changes of stage. Keep stage entry time stable on normal
  edits. Under the same parent lock reject completion before delivery or
  cancellation after delivery. Both require closed tasks and visits.
  Supersede open offers on cancellation. Hold blocks advancement and new
  work. Billing can continue until archive. Under the project lock, reject
  archive with open or in-progress tasks, planned or confirmed visits,
  draft invoices or any nonzero invoice balance. Archive clears recents.
  Restore retains the terminal stage. Neither hold, resume, archive nor
  restore resets stage age. [Migration 14](../db/migrations/00014_project_lifecycle.sql)
  indexes archived jobs and removes stale archived recents. Rolling it
  back drops the index without recreating those preferences.
  Derive aging using office-local dates. Never store badge colors or
  copies of milestone dates on the project. Field visits and history supply
  those dates. Store estimates and counts as nonnegative values. Null means
  unknown. Assign several duties per person without initials or comma lists.
- F05.C. On a review decision require a typed `change_facts.review_outcome`
  in the audit event linked by `project_history.event_id`. Permit only
  `approved_for_delivery` for review → delivered or `returned_for_rework`
  for review → drafting. Require a nonblank `project_history.reason` for
  rework. The event must identify the acting employee, occurrence time,
  project and resulting version. Commit the event, history and stage together.
  Reject a missing or mismatched outcome without changing the stage.
- Build dashboard rows from projects, assignments and tasks. Use an existence
  predicate for membership to avoid duplicate jobs. Aggregate each of time,
  payments and schedule separately before joining. Test a job with two workers,
  two payments and three visits. Its totals must match isolated queries.
  Upsert recents per viewer and project on an explicit authorized command,
  applying current project access again on every read. Return the ten most recent by
  descending view instant and project ID. Compare scoped detail and counts from one statement snapshot.

### B1 · Company allocation and conversion

Store one company time zone, annual counter rows and permanent numeric
reservations. The numeric part is unique across both public formats. Lock
the annual counter in the business transaction, reject collisions against
both kinds, and create a project with its initial identifier history.
Conversion only adds the unprefixed number for the same project. Its history
preserves the P- identifier and anchors every revision. No archival operation
removes a reservation. Runtime has no permission to change the company clock,
rewrite historical identifiers or invoke the raw number conversion function.

### F06 · Proposal revisions

Keep recipient and terms as intentional snapshots. Identify an offer by its original proposal
number and positive revision. Use one partial unique index on project ID for
statuses draft, sent or accepted. Only draft and sent revisions are open.
Under the project lock, recheck the current revision and status before
atomically superseding an open offer and inserting its replacement. Reject
replacement after acceptance. Cancellation preserves the accepted revision
and its evidence. Freeze sent terms. Require a sent
timestamp for sent and decided offers. Require a unique decision ID, recorder, signer identity,
decision instant and ready proposal evidence together for acceptance or
rejection. The evidence version is immutable and protected against retirement
while referenced. Validate effective dates in office time on every decision,
including before a scheduled expiry update. Concurrent supersession and
acceptance must leave either a new open revision or one accepted revision.
Acceptance advances the quote to research in the same transaction. No implicit
customer message, account or receivable.

### F07–F08 · Scheduling and time

[Migration 11](../db/migrations/00011_visits.sql) records each visit version
in immutable `event_history` linked to its project history version. On project
history insertion the `record_schedule_changes` trigger reconciles duty
changes and revocations before snapshotting the crew and removed staff.
Losing the last duty removes a worker from planned and confirmed visits and
returns affected confirmations to planned. The runtime has no direct access
to these snapshots.

Store instants as timestamptz with a validated office IANA zone. Normalize
all-day events to successive local midnight boundaries. Use positive half-open
intervals. After locking the union of old and new workers, query conflicting
assignments in a fresh statement using existing start < proposed end and
existing end > proposed start. Exclude self on edit. Apply this check to status
changes and reassignment too. Planned and confirmed visits block.
A cancelled visit frees the slot. Verify adjacent
visits, competing confirmations across jobs, and daylight saving transitions.

[Migration 12](../db/migrations/00012_effort.sql) binds entries to the job
and worker in the same office. The project version guards time commands.
Only the worker can void an entry, once, with a reason. Entries end no
later than their recording instant.

Use minute-aligned start and end instants for actual time. Convert manual minutes
to end once. Derive elapsed minutes from the instant difference. Do not equate
a scheduled visit with time worked. For actual time creation, void and
correction, take an exclusive lock on the worker's staff row before locking
the project and original entry. Require all void fields together. Recheck the
original is active and belongs to the same worker and job. For inserts and
replacements use a fresh statement after locking to test all nonvoid entries
for that worker across every project and office. Reject if an existing start
is before the proposed end and its end is after the proposed start. Exclude
only the original being voided atomically with its linked replacement.
Return a conflict without disclosing the other record. Race overlapping
inserts and a correction against a new entry across offices. Exactly one
conflicting write may commit. A rejected correction leaves the original
active. Adjacent intervals must both succeed.

Link at most one replacement per original. Reject self-reference. Compute billable field minutes from nonvoid
billable field entries only. A retry must never subtract twice.

### F09 · Private files

Category is operational, proposal or billing. It is immutable and checked with
project access. Require positive size within policy, a 32-byte checksum and a
unique opaque storage key per revision. Accept only quarantine, ready or
rejected status. Ready requires a successful scan of those exact bytes and
a scan timestamp. Serialize append and scan transitions through the document.
Retain rejected metadata under policy. Never overwrite bytes or use original
names as paths. Test concurrent replacements, a late scan result for an older
revision and a missing object. See [storage controls](technical.md).

### F10 · Billing

[Migration 13](../db/migrations/00013_billing.sql) uses exact `numeric`
amounts for USD invoices and payments. Checks enforce positive values up to
999999999999.99 with at most two fractional digits before rounding can occur.
Invoice numbers are trimmed, uppercase and office-unique. Payment references
are trimmed and unique per invoice, including reversed receipts.
Require nonnegative proposal fees and deposits with deposit ≤ fee.
Require issue and due dates in order for sent invoices. Freeze issued terms.
Record payments only on sent invoices.
Lock the project before the invoice. Sum unreversed payments in a fresh
statement and reject overpayment. A duplicated reference must never double count. Keep the
original amount, actor and date. Restrict reversal to a single audited change
with timestamp, reason and actor together. Void requires a reason and zero net
payments. Derive balance, partial, paid and overdue from effective payments
and office date. An unpaid balance becomes overdue after the due date. Exclude
drafts and voids from receivables. The `invoice_balances` view uses the
caller's permissions and returns zero balance for both. The
`preserve_billing_history` trigger prevents deletion and rewriting history.
Race two payments whose sum exceeds balance.
Only one can succeed.

### F11–F12 · Production records and support

- [Migration 15](../db/migrations/00015_production.sql) makes research topics
  unique per project. The project lock and version guard edits. Require matching
  projects at both ends of each adjoiner to recording link and each source
  file link. Recording references can link only an available operational
  document version. Check again on assignment. Make ancestry immutable.
  Preserve book, page, point and parcel references as text. Require a book/page pair or an
  instrument identifier for a recording. Require source and checker to finish
  research. Keep a single primary control per project using a partial unique
  index. Require a vertical datum with elevation and a positive scale when given.
  Preserve declared units. No implicit conversion.
- Derive title block and plat displays from project, assignments, primary
  control, recording references, notes, legend and area records. Do not store a
  second editable copy. Require positive lot area, nonnegative items, and at
  most one nonnegative square-foot limit or percentage in [0,100]. Sum included
  items only. Compare unrounded total with the explicit limit or lot area
  times percentage divided by 100. The `area_totals` view uses the caller's
  permissions. Without a limit, remaining area and compliance are unknown.
  A zero limit gives no usage percentage.
- [Migration 16](../db/migrations/00016_support.sql) ties reporter and assignee
  to office memberships. An issue starts open. Other states require an
  assignee. Resolved and closed issues require a resolution. Only open and
  in-progress issues count as active. Log only curated support fields.
  Exclude captured URLs, raw browser context and sensitive attachments.
  Scope an issue to its office and, where supplied,
  its project. Track assignee and state under issue version.
  Record each change of state or assignment in audit change_facts with
  old and new codes or staff IDs. Each immutable `issue_changes` row links
  one issue version to one audit event. The runtime reads the history fields
  without the audit event ID. Recheck project access on reads and replays.
  Training uses reviewed content with no progress records.

## Migration review

Use the [technical verification cases](technical.md) on PostgreSQL 19. Add
named CHECK constraints for row-local rules and approved state sets, partial
unique indexes above, and command tests for all cross-row rules. Verify the
generated sqlc types retain numeric precision, nullable fields and time zones.
Inspect query plans with realistic fan-out and skew before adding indexes.
Test both cross-office inserts and unauthorized reads. Exercise an upgrade
with duplicate primary contacts and incompatible values in synthetic fixtures.
Fail the upgrade with counts, never silently choose winners or log row data.
No import from the legacy database is authorized. Review every migration
alongside this diagram, grant changes, affected queries and rollback evidence.

### A4 storage and release records

Goose 00006 serializes storage configuration and administrator revocation
through storage_settings. A partial unique index caps primary selection at
one. Commands select the first enabled backend and refuse to strand enabled
secondaries. Backend coordinates are immutable to the runtime. The runtime
has no system grant write access. Goose 00007 binds upload reservations
and version rows to their own backend. History triggers guard identity,
immutable contents and terminal scan results. The scanner role alone has
release grants. Evidence references require a matching proposal document
and an available version through composite foreign keys. A migration changes
only the location. Its lease, progress, retained copy and audit trail are
durable. See [reconciliation](storage.md#migration-and-recovery).

### Upgrading from private documents to leads

Run Goose up with the complete migration directory on both new and existing
databases. Versions 00006 and 00007 are the released storage and document
migrations. The first released lead migration is 00008. It adds a nullable
source link to existing projects and leaves document versions and storage
references intact. Leave gaps 00004 and 00005 unused. Reapply `db/runtime.sql`
for the application role after migration and check readiness before serving.
Recreate disposable databases that ran the unpublished 00004 lead draft.
