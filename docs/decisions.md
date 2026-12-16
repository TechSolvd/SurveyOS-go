# Decision register

The assignment directs the stack, modular monolith, employee-first sequence,
independent tests, review and security boundaries. [ADR 0001](adr/0001-local-development.md)
records the accepted isolation model. The maintainer approved A1, A2, A3 for Phase 1, A6, A7, revised B1 and B3 on 2026-12-15.
A4 was approved by the maintainer on 2026-12-16. Other decisions remain proposed.
The recommendations form a coherent candidate design. A legacy screen or
an example in a test scenario does not constitute approval.

Follow [decision management](../AGENTS.md#decision-management). Resolve
open business and architecture questions in conversation with the maintainer.
A PR merge cannot settle an unresolved choice. Once communicated, record
the decision, scope, approver, date and any exception beside each ID and
proceed with implementation. Include the documentation and affected
contract updates in that implementation PR. Keep the backlog aligned.
Promote reviewed ADRs into the protected ADR directory through the authorized
maintainer workflow. Keep revisions and supersession links. No ADR or gate
waiver is implied by this review.

## Architecture and operations

| ID | Recommended decision | Alternative and effect | Blocks |
| --- | --- | --- | --- |
| A1 | **Approved.** [0002](adr/0002-modules.md) and [0006](adr/0006-delivery.md). One release, scoped SQL read models, generated and committed API edges | Separate releases need compatibility windows and client support policy. Independent projections need freshness and replay guarantees | First API and UI slice |
| A2 | **Approved.** Kinde is the sole initial provider. [0003](adr/0003-identity.md). One firm, office-owned clients and jobs, assignment restrictions, workforce OIDC with MFA, local revocation and [N01–N02 grants](technical.md) | Verify tenant MFA and designate recovery operators before rollout. Multi-firm isolation would change keys and every access path | Identity, schema and private data |
| A3 | **Approved for every Phase 1 business command.** [0004](adr/0004-consistency.md). One transaction per business command, optimistic versions, locking, principal-scoped 24-hour receipts for applicable commands and restricted append-only audit | Determine production retention policies before rollout | Production rollout requires retention decisions |
| A4 | **Approved.** [0005](adr/0005-documents.md). Runtime-configurable private S3-compatible storage, isolated scanning and verified migration | Configure external keys, scanner, private provider, retention and holds before rollout | Production rollout |
| A5 | [N07](technical.md) performance and recovery targets, encrypted backup and coordinated restore | Confirm expected scale, hosting and recovery owner. Tighter objectives change cost and architecture | Release readiness |
| A6 | **Approved by the maintainer on 2026-12-15** for the full GitHub CI pipeline on PR #2. [Protected integration](development.md) of application checks into root Just, mise, image and CI with offline acceptance preserved and trusted host verification of every proposed commit signature | An isolated smoke command alone leaves mandatory checks unenforced | Application verification |
| A7 | **Approved.** [0007](adr/0007-synthetic-data.md). Start clean with synthetic fixtures only. No production import in this assignment | If historical continuity is required, separately approve mappings, reconciliation, retention, cutover and rollback. Exclude secrets, live access links and production files | Any import or cutover |

## Business policy

| ID | Recommended decision | Consequence or alternative to resolve | Blocks |
| --- | --- | --- | --- |
| B1 | **Approved as revised.** [0008](adr/0008-numbering.md). One company sequence per calendar year for proposals `P-YY####` and direct projects `YY####`. Retain digits on conversion, preserve history and never reuse | Default America/New_York. Add a company time-zone control when the Admin dashboard ships | F04–F05 |
| B2 | [Proposed release policy](b2-proposal-release.md). Record external acceptance against one sent, valid revision with ready evidence. Counteroffers supersede through revision. Require acceptance before production | Identify any no-quote exceptions, authorized approvers, expiry cutoff and cancellation rights. Public assent and wording are separate phase 2 decisions | F06 and work release |
| B3 | **Approved.** Require closed or cancelled tasks and visits before cancellation or completion. Hold pauses new work. Billing continues until terminal archive with no draft invoice or outstanding balance. Restore with a reason. Keep stage age separate from job age | Apply the F05 transition table, review outcomes and reasons. A completed task alone never changes stage | F02, F05 |
| B4 | Office-local deadlines and schedules, half-open intervals and no overlapping planned or confirmed crew bookings | Confirm office zones, planned collisions, all-day visits and permitted overrides. Keep calendar feeds and route automation deferred | F07 |
| B5 | Employee-entered whole minutes, with separate billable field and total effort. Corrections retain history | Resolve date-only work, corrections after reassignment, travel, rounding, approval and locking rules before payroll or invoicing reliance. No automatic billing from schedule | F08 |
| B6 | USD cents, office-unique invoice numbers, manual receipts, reversals with reasons and no overpayment | Confirm billing authority, deposits, tax, credits, adjustments and performance definitions. Accounting system integration is deferred | F10 |
| B7 | Keep manual research and production QA, issue triage and training conditional late phase 1 | Decide which records employees need at launch, who may check them and whether support belongs in another tool. No CAD, GIS or field-code engine | F11–F12 |

Resolve each item before its dependent work. Unrelated design, synthetic fixture
planning and isolated tooling can proceed. [Functional scenarios](functional.md)
and [technical criteria](technical.md) describe the proposed outcomes in detail.
