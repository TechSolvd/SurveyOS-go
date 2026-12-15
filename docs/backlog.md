# Employee delivery backlog

E0 landed in PR #2. E1 is in progress. IDs identify dependencies, not sprint dates.
Use [decision IDs](decisions.md), [functional scenarios](functional.md) and
[technical criteria](technical.md) as the trace from discovery to verification.
Within each priority, take the earliest unblocked work. Every item inherits
N02 scope, N03 interface behavior and N06 audit requirements. Apply N04 to
every mutation and N05 to any file path.
Use the [synthetic dashboard fixture](fixtures.md) to plan E1 and E2 coverage.

| Priority / ID | Deliverable | Depends on | Exit evidence beyond the common gates |
| --- | --- | --- | --- |
| P0 E0 | Integrate pinned tools and independent offline test workflow on host and CI | A6 | Trusted host verification of every proposed commit signature, clean install, generated drift and failing-check probes, PostgreSQL 19 isolation, both review paths |
| P0 E1 | Employee access and dashboard shell | E0, A1, A2, A7 and A3 for writes | F01, N01–N04. Two offices, revoked session, denied direct access and genuine empty home |
| P0 E2 | Client lookup, contacts, quote job, assignment and first dashboard list/detail | E1, B1, B3 | F03, F05 creation without initial proposal, tasks, F02 search, paging and access. Concurrent duplicate job rejected |
| P1 E3 | Lead follow-up queue and atomic conversion into the existing quote path | E2 | F04 plus dashboard reminders. Racing conversion produces one job |
| P1 E4 | Private document ingestion, scanning, retrieval and version history | E2, A4 | F09, N05. Denied, quarantined, interrupted and corrupt paths exercised |
| P1 E5 | Proposal revisions, evidence, external decisions and controlled work release | E2, E4, B2 | F06, F05 optional initial draft and stage changes. Concurrent decision and supersession produce one consistent result |
| P1 E6 | Visit scheduling and assigned work agenda | E5, B4 | F07 and F02. Cross-office staff conflicts, adjacent slots, cancellation and daylight saving changes |
| P1 E7 | Time capture, corrections, field metrics and personal totals | E5, B5 | F08 and F02. Corrected time contributes once. Point and effort measures remain independent |
| P1 E8 | Invoice controls, receipts, balances and restricted performance reporting | E5, E7, B6 | F10. Verify duplicate, concurrent and reversed payments and aggregate reconciliation |
| P1 E9 | Complete hold, cancellation, archive, restoration and dashboard reconciliation across modules | E6–E8 | F02 and F05. Compare each count with scoped detail before and after transitions |
| P2 E10 | Conditional manual production QA | E4, E5, B7 | F11. Validate source links, control units, review and area calculations without integrations |
| P2 E11 | Conditional issue triage and reviewed training material | E2, B7 | F12. Restricted reports, redaction and resolution history. Link readiness checks only when E10 ships |
| P1 E12 | Employee release rehearsal | E3, E9, A5, A7, plus any selected E10–E11 | N01–N07, synthetic full journey, restore drill, migration rehearsal, independent reviews on final revision |

### E1 delivery boundaries

- A1, A2 and A7 approved. Implemented the Kinde adapter and deterministic tests,
  exact identity bindings, local authorization, office picker, generated API
  and empty dashboard on synthetic data. F01.D–E and N01–N03 have
  synthetic coverage. Live tenant validation and durable sessions remain open.
- A3 gates durable session and grant writes, revocation, administrator
  safeguards, replay and audit transactions. Exercise F01.A–C and N04/N06
  including concurrent removal of the final administrator before closing E1.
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
