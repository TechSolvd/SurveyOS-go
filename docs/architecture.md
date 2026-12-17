# SurveyOS-Go architecture

The maintainer specified a modular monolith and the stack below. A1 approves the module and API boundaries. A2 approves employee identity
and office scope. A7 restricts data to synthetic examples. See [decisions](decisions.md) for approval dependencies.

## Employee application

```text
Employee browser   ── same origin, HTTPS ──► Go process
  React + TypeScript                          Chi → generated HTTP adapter
  TanStack Router, Query, Table, Form                   ↓
  shadcn/ui + Tailwind in CSS files            authorized use case
  Orval client                                        ↙      ↘
                                               pgx + sqlc    private documents
                                                    ↓        quarantine / scan
                                              PostgreSQL 19
```

Use the latest stable Go at toolchain pinning. Keep `cmd/surveyos` for wiring and
startup, `internal/httpapi` for transport and `internal/<module>` for behavior
and its SQL. Share only infrastructure such as connection management and request
correlation. Modules expose Go functions with typed inputs and small consumer-owned
interfaces at actual integration points. Keep deployment, failure recovery and
tracing in one process. Use a single PostgreSQL database with one ordered
Goose migration sequence. Validate migrations against [the data model](database.md).

## Employee sign-in

The backend starts an OIDC code flow through the Access-owned Provider
interface. The Kinde adapter alone handles discovery, keys and assurance
claims. Access accepts a verified issuer/subject pair with MFA and resolves
the local user and employee in PostgreSQL. The browser only receives an
opaque session cookie and a session-bound CSRF value. The API projects
current office permissions for navigation and checks them independently
for each request. The dashboard reads projects and task totals in one PostgreSQL snapshot.

Use the deterministic adapter only in tests. [ADR 0003](adr/0003-identity.md)
covers migration, MFA and later separation of client and employee access.
[ADR 0007](adr/0007-synthetic-data.md) excludes production data.
[ADR 0004](adr/0004-consistency.md) governs all Phase 1 business commands. The PostgreSQL
adapter serializes grants by actor and key, locks the office and staff in
stable order, rechecks authority and commits the version, session revocations,
audit and receipt together. Provider requests run outside these locks.
Only reviewed operators can bind or disable a workforce identity.

[ADR 0008](adr/0008-numbering.md) gives Work ownership of the company
number ledger. Directory owns client and contact versions. Work uses an
active client in the same office and locks eligible employees before
changing duties or tasks. Dashboard reads reapply scope to rows, counts,
detail and recent views. The explicit view command belongs to Work.

Lead intake uses the same coordinator-only office scope as the directory.
The dashboard preview and due queue share the reminder predicate, ordering
and database clock. The office command in `internal/command` opens
the transaction and supplies the conversion callback to Work. Work locks
the selected client via Directory and locks the qualified lead. The command
coordinates audited operations through the Work conversion interface. `internal/directory`
owns all client and contact writes. Work creates the selected project kind and records the
lead transition. Each step uses the caller's transaction. It creates no nested command receipts. The
client, project and lead audit records share a request ID. A successful
retry returns only the previously committed project reference.

## Ownership

| Module | Owns and can change | Reads or invokes |
| --- | --- | --- |
| Access | Local users, external identities, staff relationships, offices, permissions, grants and sessions | Audit |
| Directory | Clients and contacts | Access |
| Work | Leads, projects, duties, lifecycle, tasks and per-viewer recents | Directory, Access |
| Proposals | Revisions, terms and recorded decisions | Work, Documents |
| Planning | Visits and assigned employees | Work, Access |
| Time | Effort recorded against work | Work, Access |
| Documents | Private file metadata, versions and availability | Work, Access |
| Billing | Invoice records and balances | Work, Directory, Time |
| Production (F11) | Project research, records, field observations and production details | Work, Documents |
| Support (F12) | Issue reports and resolution | Access, Work |
| Dashboard | Filtered read queries only | Scope and permitted projections from each owner |
| Audit | Append and restricted inspection of events | Actor context supplied by caller |

A command spanning owners lives outside those modules. It opens one
transaction, invokes the owners through small interfaces and appends audit
evidence. Any failure aborts the command. Owners never import the coordinating
package or write another owner's tables.

- On acceptance, Proposals records the decision and Work advances the job.
  On cancellation, Work verifies task closure, Planning verifies visit
  closure and Proposals supersedes open offers before the job is cancelled.
- Before Work archives a terminal job, Planning verifies closed visits and
  Billing checks for draft invoices or unpaid balances under the project lock.
- On employee revocation, Access invalidates sessions, Work clears affected
  duties, recents and open task allocations, and Planning releases affected
  planned and confirmed crew allocations under the [F01C rules](database.md).
  Preserve historical records.

Documents checks project access before releasing a file even when a caller
knows its ID. Counts and drill-downs use the same scope. The dashboard reads
recents from Work and never synchronizes copies of business state. The table
describes logical ownership. Planning and proposal code live in
`internal/work` alongside the project aggregate. The command coordinator
in `internal/command` supplies the transaction for effort and production
writes. Billing and support also use the command transaction. Reads apply
current office permissions and project scope before returning projections.

A scheduled visit reserves crew time. Only an employee's actual entry
contributes worked minutes. Correction preserves the original record and
links its replacement. Billing reads a restricted billable summary and
records payments independently. Production links to ready operational
document versions on the same project. Support links a report to a project
only when a permitted reporter supplies that reference. The training view
can explain readiness without generating staff evaluations.

## Contract and change path

1. Apply [decision management](../AGENTS.md#decision-management) to the
   relevant [product and architecture choices](decisions.md). Ask Claude
   to derive independent cases from approved observable outcomes.
2. Update the specification and OpenAPI in `api/`. Generate Chi bindings with
   oapi-codegen and the TypeScript client with Orval from the same revision.
   The adapter converts transport shapes into typed commands. Keep generated
   models at the edge. A database column alone never creates a response field.
3. For a storage change, update DBML, data rules, Goose migrations and sqlc
   queries together. Verify the migration from the last supported release
   and a fresh database. Review privileges and audit projections with each change.
4. Implement one vertical slice. In `web/src`, group by employee workflow.
   Route state contains shareable filters with no private search text. Query owns
   server state, Table renders server pages and Form provides early feedback.
   Revalidate at the server. Invalidate related queries after a successful write.
   Use Vite+ with Oxlint, Oxfmt and Vitest. Use Playwright for browser journeys.
5. Run [application checks](development.md) and the [quality contract](quality-gates.md).
   Preserve before/after evidence, unresolved findings and exact revision.
   Update the [backlog](backlog.md), decisions and acceptance references in the same change.

## Scope boundary

Phase 1 has no public project lookup, proposal-signing link, customer session,
external calendar feed, GIS layer, drawing bridge or workstation command
generator. A recorded external decision describes evidence already obtained by
staff. It does not authorize a public endpoint. Revisit customer identity and
field disclosure in phase 2. Revisit Civil 3D, field codes, PostGIS, GIS and
other business integrations in phase 3. Neither phase warrants placeholder
tables or public contracts now.

## Private document implementation

[ADR 0005](adr/0005-documents.md) assigns Documents the version lifecycle.
The Documents command layer coordinates Work's project history operation
with metadata, audit and receipts. The vault package is the storage and
background work part of Documents. It resolves each version's backend and
owns the administration root, verification leases and reconciliation.
The storage package contains the filesystem and AWS SDK v2 adapters.
Screening validates bounded inputs and sends quarantined bytes to the
isolated scanner. The process runs release work with its own database pool.
See [operations](storage.md) for trust boundaries and recovery.
