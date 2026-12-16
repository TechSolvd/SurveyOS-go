# Employee delivery backlog

E0 landed in PR #2. E1 landed in PR #3. E2 landed in PR #32. E3 landed in PR #33.
E4 passed [final acceptance](https://github.com/TechSolvd/SurveyOS-go/issues/41)
after PRs #43 and #44. Keep [production readiness](https://github.com/TechSolvd/SurveyOS-go/issues/42)
separate. The [private feedback follow-up](https://github.com/TechSolvd/SurveyOS-go/issues/46)
can proceed independently of [B2](b2-proposal-release.md) for E5.
Use [decision management](../AGENTS.md#decision-management) for unresolved
choices. A merged proposal does not make dependent work ready.
Project management [reconciles merged work](../AGENTS.md#post-merge-reconciliation)
against the [live roadmap](https://github.com/orgs/TechSolvd/projects/1/views/4).
IDs identify dependencies, not sprint dates.
Use [decision IDs](decisions.md), [functional scenarios](functional.md) and
[technical criteria](technical.md) as the trace from discovery to verification.
Within each priority, take the earliest unblocked work. Every item inherits
N02 scope, N03 interface behavior and N06 audit requirements. Apply N04 to
every mutation and N05 to any file path.
Use the [synthetic dashboard fixture](fixtures.md) for E1 through E3 coverage.

| Priority / ID | Deliverable | Depends on | Exit evidence beyond the common gates |
| --- | --- | --- | --- |
| P0 E0 | Integrate pinned tools and independent offline test workflow on host and CI | A6 | Trusted host verification of every proposed commit signature, clean install, generated drift and failing-check probes, PostgreSQL 19 isolation, both review paths |
| P0 E1 | Employee access and dashboard shell | E0, A1, A2, A7 and A3 for writes | F01, N01–N04. Two offices, revoked session, denied direct access and genuine empty home |
| P0 E2 | Clients, contacts, proposal-origin and direct job creation, duties, tasks and dashboard | E1, B1, B3 | F03, F05 creation without initial proposal, tasks, F02 search, paging and access. Shared annual allocation, scoped recents and atomic assignment rollback |
| P1 E3 | Lead follow-up queue and atomic conversion into the existing quote path | E2 | F04 plus dashboard reminders. Racing conversion produces one job |
| P1 E4 | Storage administration, verified migration, private document ingestion, scanning, retrieval and version history | E2, A4 | F09, N05. Denied, quarantined, interrupted and corrupt paths exercised |
| P1 E5 | Proposal revisions, evidence, external decisions and controlled work release | E2, E4, B2 | F06, F05 optional initial draft and stage changes. Concurrent decision and supersession produce one consistent result |
| P1 E6 | Visit scheduling and assigned work agenda | E5, B4 | F07 and F02. Cross-office staff conflicts, adjacent slots, cancellation and daylight saving changes |
| P1 E7 | Time capture, corrections, field metrics and personal totals | E5, B5 | F08 and F02. Corrected time contributes once. Point and effort measures remain independent |
| P1 E8 | Invoice controls, receipts, balances and restricted performance reporting | E5, E7, B6 | F10. Verify duplicate, concurrent and reversed payments and aggregate reconciliation |
| P1 E9 | Complete hold, cancellation, archive, restoration and dashboard reconciliation across modules | E6–E8 | F02 and F05. Compare each count with scoped detail before and after transitions |
| P2 E10 | Conditional manual production QA | E4, E5, B7 | F11. Validate source links, control units, review and area calculations without integrations |
| P2 E11 | Conditional issue triage and reviewed training material | E2, B7 | F12. Restricted reports, redaction and resolution history. Link readiness checks only when E10 ships |
| P1 E12 | Employee release rehearsal | E3, E9, A5, A7, plus any selected E10–E11 | N01–N07, synthetic full journey, restore drill, migration rehearsal, independent reviews on final revision |

### E3 delivery boundaries

- [#10](https://github.com/TechSolvd/SurveyOS-go/issues/10) covers coordinator
  intake, dated attempts, the office reminder queue, loss and terminal archive.
- [#11](https://github.com/TechSolvd/SurveyOS-go/issues/11) reuses the E2
  client directory and quote creation services. The unique source relationship
  survives archiving. Conversion does not decide a proposal or start production.
- ADR 0004 covers these commands under the Phase 1 extension. ADR 0008
  determines the number at allocation. E4 and E5 retain responsibility for
  documents and proposal decisions.

### E2 delivery boundaries

- Approved B1 and B3 apply. E2 creates work in quote with either a reserved
  proposal number or a direct project number. Creation does not authorize
  production. E3 reuses the allocator. E5 owns terms, revisions, evidence and
  decision-driven conversion, subject to B2. E9 completes B3 across modules.
- The company Admin dashboard must expose the numbering time zone, initially
  America/New_York. This is a company policy, separate from office grants.
- E2 covers coordinator directory management, employee eligibility, assignment
  cleanup, task transitions, filtered dashboard paging, details and recents.
  Verify F01.C on regrant and F02–F05 against the two-office fixtures.

### E1 delivery boundaries

- A1, A2, A3 for Phase 1 and A7 approved. E1 implements workforce sign-in,
  server sessions, reviewed enrollment and disablement, office grants,
  restricted audit history and the empty dashboard. Synthetic tests cover
  F01.A–F access boundaries, N01–N04 and the E1 audit paths in N06.
  Repeat F01.B–C against assigned work, files and historical access when
  those resources exist.
- Determine production retention policies before rollout. The 24-hour
  receipt window covers command replay only.
- Before employee rollout verify the configured Kinde issuer, registered
  callback, signed MFA assurance and recovery ownership. Keep portal work
  and provider migration outside Phase 1.

Start with the dashboard shell and add cards with each owner. Until E9,
keep unsafe cross-module transitions unavailable. A selected conditional item
inherits the release priority. Neither E10 nor E11 blocks unrelated work.

For each item, freeze approved criteria, obtain Claude's independent tests,
verify expected failures, then implement, run deterministic checks and review
the committed revision under the [quality contract](quality-gates.md). Record
test IDs, revision, result, finding dispositions and re-review. Keep the item
open on unavailable evidence. Release or merge requires separate authorization.

After employee readiness, rediscover phase 2 against the [portal evidence](legacy.md).
Specify customer identity, membership, release controls and consent before
exposing a single record. Phase 3 follows with separately reviewed Civil 3D,
field codes, PostGIS, GIS and external contracts. Both remain outside this build.
