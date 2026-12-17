# Decision register

The assignment directs the stack, modular monolith, employee-first sequence,
independent tests, review and security boundaries. [ADR 0001](adr/0001-local-development.md)
records the accepted isolation model. The maintainer approved A1, A2, A3 for Phase 1, A6, A7, revised B1 and B3 on 2026-12-15.
A4 was approved by the maintainer on 2026-12-16. The maintainer clarified B2 and included E10–E11 on 2026-12-16. On 2026-12-17 the maintainer confirmed N07 for synthetic tests only (A5) and USD for production invoices (B6). Apply the employee scenarios to remaining work while recording any genuinely unresolved choices.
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
waiver is implied by this register.

## Architecture and operations

| ID | Recommended decision | Alternative and effect | Blocks |
| --- | --- | --- | --- |
| A1 | **Approved.** [0002](adr/0002-modules.md) and [0006](adr/0006-delivery.md). One release, scoped SQL read models, generated and committed API edges | Separate releases need compatibility windows and client support policy. Independent projections need freshness and replay guarantees | First API and UI slice |
| A2 | **Approved.** Kinde is the sole initial provider. [0003](adr/0003-identity.md). One firm, office-owned clients and jobs, assignment restrictions, workforce OIDC with MFA, local revocation and [N01–N02 grants](technical.md) | Verify tenant MFA and designate recovery operators before rollout. Multi-firm isolation would change keys and every access path | Identity, schema and private data |
| A3 | **Approved for every Phase 1 business command.** [0004](adr/0004-consistency.md). One transaction per business command, optimistic versions, locking, principal-scoped 24-hour receipts for applicable commands and restricted append-only audit | Determine production retention policies before rollout | Production rollout requires retention decisions |
| A4 | **Approved.** [0005](adr/0005-documents.md). Runtime-configurable private S3-compatible storage, isolated scanning and verified migration | Configure external keys, scanner, private provider, retention and holds before rollout | Production rollout |
| A5 | **Approved by the maintainer for synthetic testing only, 2026-12-17.** [N07](technical.md) performance and recovery targets, encrypted backup and coordinated restore | Production targets, hosting and recovery ownership remain open. Tighter objectives change cost and architecture | Release readiness |
| A6 | **Approved by the maintainer on 2026-12-15** for the full GitHub CI pipeline on PR #2. [Protected integration](development.md) of application checks into root Just, mise, image and CI with offline acceptance preserved and trusted host verification of every proposed commit signature | An isolated smoke command alone leaves mandatory checks unenforced | Application verification |
| A7 | **Approved.** [0007](adr/0007-synthetic-data.md). Start clean with synthetic fixtures only. No production import in this assignment | If historical continuity is required, separately approve mappings, reconciliation, retention, cutover and rollback. Exclude secrets, live access links and production files | Any import or cutover |

## Business policy

| ID | Direction or implementation convention | Scope and consequences | Applies to |
| --- | --- | --- | --- |
| B1 | **Approved as revised.** [0008](adr/0008-numbering.md). One company sequence per calendar year for proposals `P-YY####` and direct projects `YY####`. Retain digits on conversion, preserve history and never reuse | Default America/New_York. Add a company time-zone control when the Admin dashboard ships | F04–F05 |
| B2 | **Maintainer direction, 2026-12-16.** [Job creation and conversion](b2-proposal-release.md). Direct jobs are active immediately. Only proposals require acceptance to convert | Keep the same digits and project UUID. No direct-job release or separate authorization | F05–F06 |
| B3 | **Approved.** Require closed or cancelled tasks and visits before cancellation or completion. Hold pauses new work. Billing continues until terminal archive with no draft invoice or outstanding balance. Restore with a reason. Keep stage age separate from job age | Apply the F05 transition table, review outcomes and reasons. A completed task alone never changes stage | F02, F05 |
| B4 | Office-local schedules and deadlines, half-open intervals and conflict checks across offices under F07 | All-day visits follow local midnights. Planned and confirmed bookings reserve staff. Calendar feeds and route automation remain deferred | F07 |
| B5 | Assigned employees record actual intervals in whole minutes. Preserve correction history and separate billable, field and total effort under F08 | Avoid inferred work from schedules or date-only records. Payroll, approval chains and automated invoicing are outside this workflow | F08 |
| B6 | **USD confirmed by the maintainer for production invoices, 2026-12-17.** Use exact USD cents, office-unique invoice numbers, manual receipts, reasoned reversals and no overpayment under F10 | Keep proposal deposits separate from posted receipts. No automatic tax, credits or accounting integration | F10 |
| B7 | **Included by the maintainer, 2026-12-16.** E10 and E11 cover manual QA, issue triage and training | No CAD, GIS or field-code engine | F11–F12 |

On 2026-12-16 the maintainer directed development through E12 with routine
implementation choices delegated. B4–B6 document the conventions used to
implement [employee scenarios](functional.md) under the [technical
contract](technical.md). Continue independent work while any new material
questions are consolidated for discussion. Production objectives remain a rollout question.
Rehearsing the synthetic targets does not establish production commitments.

B4 follows F07.B for half-open crew reservations across offices. B5 follows
F08.B and N02 for corrections while currently authorized. Reassignment
confers no residual editing access. B6 follows N02 and F10 for billing
authority and reporting. A stated proposal deposit is a term, not evidence
of a posted payment. The legacy [invoice manager](https://github.com/hbabb/SurveyOS-GNCPL/blob/eea9be4ce7cc13999dad05f02650fee067bf0a5e/tools/invoice-manager.php#L124-L125)
uses [two decimal places and a dollar sign](https://github.com/hbabb/SurveyOS-GNCPL/blob/eea9be4ce7cc13999dad05f02650fee067bf0a5e/includes/mvp-common.php#L76-L84).
The maintainer confirmed USD for production invoices. Store and reconcile
invoice balances, receipts and reversals in exact USD cents.
