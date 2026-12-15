# What the PHP system tells us

This analysis uses the [legacy source snapshot](https://github.com/hbabb/SurveyOS-GNCPL/tree/eea9be4ce7cc13999dad05f02650fee067bf0a5e).
Paths and line ranges below refer to that revision. Bare filenames live under
`tools/` unless marked as root files. The [functional specification](functional.md)
uses the same IDs. Its reconciliations are proposals pending [review](decisions.md).

## Coverage and limits

The recursive Git tree reported 341 entries, including 101 PHP files.
We surveyed 89 PHP files structurally and traced the business paths below.
Excluded were six configuration files, the archived dashboard, Susie,
data preview, two database diagnostics and the UI installer. Backup copies,
packaged releases, credentials, seed and stored content are outside this
analysis. No legacy code was run. A source discrepancy identifies a risk
or a conflicting rule, without establishing which revision, schema,
deployment controls or usage existed in production.

The simplest way to follow a job is through `mvp-home.php` lines 71–93.
A lead requires contact and a quote. A job brings together a client, site,
proposal, research, people, dates, field and drafting work, review, delivery
and billing. `portal-home.php` and `command-center.php` add project selection
and a project-specific view. The boards, editors and reports often write
or interpret the same facts independently.

## Employee workflows and contradictions

| ID | Source evidence | Consequence and proposed reconciliation |
| --- | --- | --- |
| F01 | `staff-user-manager.php` 1–10 requires an administrator. `includes/staff-auth.php` 46–137, 156–211 combines table setup, test users, a session role and a bridge to editor access. | The general staff check accepts a session without a permission check for the requested module. Retain named staff, administration and login history. Provision explicitly and recheck current permissions and scope per operation. |
| F02 | `portal-home.php` 136–141, 172–273 keys recent work by initials. `job-board.php` 10–40 filters on customer wording and caps results at 150. `command-center.php` 127–169 combines proposal, hours, counts and field progress. | Initials can collide. Make one dashboard with per-person recents, job drilldown, internal stages and authorized totals. Preserve estimates and actuals separately. |
| F03 | `project-create.php` 142–190 selects or creates a client. `client-account-manager.php` 146–245, 411–618, 691–711 maintains a separate company, contact, project and accounting access graph. | A billing contact, the commissioning client and a person allowed to read a job have different responsibilities. Reuse one directory. Keep access grants separate from business relationships. |
| F04 | `lead-manager.php` 86–125, 156–235 tracks priority, contact attempts, missing details, quotes, counters, wins, loss and hold. General save permits archived status but only the archive action sets the timestamp used by the list. | An archived label can remain in the queue. Derive removal from one terminal decision. Preserve dated follow-ups. Replace manual win labels with a unique conversion link and actual proposal outcome. |
| F05 | `project-create.php` 115–140, 316–409 creates client, project, steps, title block and optional draft/update under one transaction. Allocation scans both project and proposal maxima. | Preserve atomic setup. Concurrent scans can choose the same number. Allocate under serialization and enforce uniqueness. Generate presentation fields from their source. |
| F05 | `project-editor.php` 144–245 edits internal and customer text, dated milestones and steps. `job-lifecycle-manager.php` 69–135 accepts posted stage text, then calls archive separately. `includes/project-archive.php` 55–169 replaces stages and can restore a fallback accepted status. | A job can have multiple incompatible stages or retain a partial change after failure. Use validated transitions, a separate hold, and reversible archival without changing stage or regranting access. |
| F06 | `proposal-editor.php` 157–228, 270–294 uses scope, converted status and project text. `proposal-generator.php` 132–190 writes scope summary, deposit, assumptions and validity. `includes/database.php` 139–175 reads the latest ID and scope. | A customer's displayed scope can be stale. Preserve all terms in one versioned offer. A new draft must never change the terms of a recorded decision. |
| F06 | `proposal-link-setup.php` 128–142 writes sent regardless of prior state. `proposal/review.php` 45–153 checks for prior acceptance before separate writes to proposal, project, updates and messages. | State, validity and concurrent decisions are insufficiently guarded. Record an evidenced staff action against one current, valid revision with a conditional state change and atomic history. |
| F07 | `schedule-editor.php` 143–239 records type, time, status, visibility, location and notes. `schedule-board.php` 12–22 takes the earliest 100. `command-center.php` 214–234 excludes cancellation but allows past and complete events as next. | Recent work can disappear behind history. Use date windows, crew conflict checks and separate upcoming, ongoing and historical views. |
| F08 | `time-editor.php` 167–214, 252–311 uses intervals or hours, marks void as nonbillable and writes billable field hours back to projects. `time-dashboard.php` 96–166, 189–285 backfills alternate columns, accepts daily totals, rejects zero on insert yet permits zero on edit, deletes entries and sums all minutes. `command-center.php` 235–264 sums billable minutes. | Void and legitimate nonbillable work are indistinguishable in one flow. Keep one attributable interval ledger, explicit void and replacement, and separate totals. Derive actual field time. |
| F08 | `route-estimator.php` 247–274, 320–399 can post estimated travel as billable time starting now. | Planning is useful but estimated driving time does not demonstrate work. Record actual travel explicitly. |
| F09 | `file-manager.php` 186–334 accepts a 35 MiB limit, extension list, labels, visibility and token changes. `download/file.php` 20–62 checks token and file visibility independently of project archival and recipient. | A file can remain available after the project disappears from lists. Preserve classification and access history. Require private, screened versions with fresh authorization. Legacy size and formats are evidence only. |
| F10 | `invoice-manager.php` 81–179 accepts independent status, amount, paid total and dates, and permits deletion. `performance-dashboard.php` 11–40 includes drafts and sent or viewed offers with accepted fees, sums invoices including voids, and counts all time. | Separate pipeline, contract value, issued invoices and receipts. Derive balances, overdue state and effort from transactions. Avoid treating proposal value as earned revenue. |
| F02/F10 | `includes/mvp-common.php` 57–75 returns zero on missing tables and exceptions. `performance-dashboard.php` 37 onward resets figures on failure. | Distinguish unavailable metrics from successful empty results. Unauthorized metrics must be absent. |
| F11 | `research-manager.php` 409–494 pulls title block data and writes back. `titleblock-editor.php` 245–334 can also copy project values. `control-manager.php` 417–515 and `impervious-manager.php` 381–518 feed more duplicates. | Preserve source citations and reviewer decisions. Derive drawing labels from reviewed sources with explicit revision boundaries. Avoid bidirectional overwrites. |
| F12 | `issue-submit.php` 1–56 and `issue-tracker.php` 109–137, 181–298, 372–395 capture module, reproduction, expected and actual behavior, priority, assignee and outcome. `training-center.php` 143–236 recomputes research and issue counts. | One issue log can serve in-context reporting and training. Preserve resolution history and reuse research metrics. |

Runtime schema repair in the client, time and staff paths makes the schema
dependent on access order. Inventory any future import against an approved,
sanitized schema description first. Reject ambiguous client matches, missing
parent records, inconsistent approvals and time without attribution for
human reconciliation. Do not infer facts from a backfill or transfer data
as part of discovery.

## Deferred surfaces

**Customer portal, phase 2.** Preserve the distinction between project-specific
and multi-project access, scoped accounting, readiness review, published
milestones, proposal response, scheduled work, released deliverables and
customer communications. `client-portal.php` 147–224 and 296–305 filters
the list by contact or company and links to a detail page. Root `index.php`
9–46 and `includes/database.php` 48–105 select by project number without
the corresponding membership test. The schedule count also omits visibility.
`project-editor.php` 246–282 can copy a private update into customer status.
Apply the same authorization and publication rules to details, counts,
attachments, history and every linked resource. The customer messages page
is a read-only preview and `pages/customer/proposal.php` 47–55 points to
separate approval. Two-way messaging and electronic assent need explicit
decisions. No public routes or migrated links in phase 1.

**Automation and integrations, phase 3.** Retain the following use cases for
later validation. Names here identify evidence and do not prescribe protocols.

- `calendar-feed-setup.php`, `feeds/project-calendar.php` 27–69 and
  `routing-board.php` describe calendar subscriptions, planned travel,
  mileage and crew routing. Revocation, cancelled events and local dates
  need explicit consumer tests.
- `api/` exposes project center, research, title block, notes, control,
  adjoiners, impervious, legend, plat items and field code checks. Compare
  the corresponding export tools and `arch/cad/GeoNexaToolPac.Cad/Commands/`
  before specifying a new contract. The latter also names deed plotting,
  diagnostics, ribbon and production checks. Archived source is historical evidence.
- `cad-job-manager.php` 119–293, bulk and single-job BAT tools and the two
  local Python tool directories indicate job folder naming, drawing setup
  and launch needs. Retain metadata and intent. Avoid command generation
  from project input.
- `field-code-checker.php` 82–109, 435–472 and `api/field-code-check.php` 42
  use separate validation paths. Compare current and legacy codes, aliases,
  suffixes, linework commands and severity against one reviewed dictionary
  and synthetic point corpus before introducing either consumer.
- `county-resources-manager.php`, `deed-reference-extractor.php` and
  `pointcloud-manager.php` describe county research links, candidate record
  extraction and viewer registration. Require review before extracted
  references enter records. External GIS, document parsing, point-cloud
  hosting and public sharing remain separate future decisions.

Developer diagnostics, patch installation, backup scripts, sample identities,
shared editor access and duplicate launch screens have no identified
business outcome to reproduce.
