# Employee operations and acceptance scenarios

These scenarios reconcile [legacy evidence](legacy.md) with the
[decision register](decisions.md) for the employee application. Each F
number identifies a capability. Each letter identifies an observable
acceptance case for independent testing. Verify expected results against
the implementation, including the controls and failure responses in
[technical.md](technical.md). Track execution evidence separately.

Use synthetic fixtures in two offices with distinct company numbers, matching staff
initials and client names. Grant each actor only the role under test. Repeat
every write with a stale version, a foreign parent and an unauthorized actor.
Expect no unauthorized disclosure, partial changes or duplicate business
events. Verify each permitted change against a fresh read, history and audit.
Use the office time zone and a frozen clock. Treat intervals as start-inclusive
and end-exclusive. Use exact USD cents for these scenarios and production invoices.

## F01 · Staff access

- **A.** A reviewed operator binds the workforce identity. An administrator
  activates the provisioned office membership by granting an office role. After sign-in the
  employee sees only permitted actions. Removing the sole authorizing grant
  blocks the next affected read and write, including from an open tab.
  When a reviewed operator disables the identity, access ends in every office.
  Logout invalidates the session. The same display name never confers membership.
- **B.** Administrative access alone reveals no job content. An auditor can
  inspect scoped events but cannot change grants, work or audit records.
  A coordinator can assign eligible staff in their office. Reject an inactive
  assignee even if still present on a historical record.
- **C.** Start with only the employee grant. In separate runs remove that
  role, end office membership or disable the identity. Deny former job reads,
  downloads and command replays.
  Re-enable access and grant the employee role again. Historical assignments
  must not restore access to former jobs, recents, visits, files or replay
  results. Require explicit new project assignment. A local administrator
  cannot disable a firm identity or change another office's membership.

- **D.** Resolve a synthetic verified Kinde sign-in by exact issuer and
  subject to an existing local user with an active employee relationship.
  Reject an unknown, disabled, retired or ambiguous binding, a matching email
  alone, missing MFA and a client-only identity. A provider role or organization
  cannot grant any office access. Rebinding under reviewed migration retains
  the local UUID and access history. A retired binding stops working.
- **E.** In a separate fixture grant Ada access to both offices with distinct
  permissions. Switch offices, clear old results and verify the new scope.
  Deny the same action in a different office without the local permission.
  A permitted office with no work shows a genuine empty state. An unavailable
  service, a forbidden operation and an expired session each look different.
  No portal route, shared test login or provider bearer token is available.

- **F.** An administrator manages only staff provisioned for that office.
  A role replacement requires the current version and a fresh operation key.
  Repeating it with the same key and payload returns the original version.
  A changed payload conflicts. A stale version on a new command fails.
  Removal of the last administrator and self-elevation are forbidden. Race
  concurrent removals and verify one eligible administrator remains.
  The auditor sees only scoped event metadata. A failed audit insert rolls
  back the business change, revocations and receipt.

## F02 · Employee home and job detail

- **A.** Start with the person's assigned work, overdue and upcoming tasks,
  ongoing visits and next scheduled work. A coordinator can switch to the
  office queue, including unassigned work, lead reminders and holds. At the
  due instant an unfinished task is due. After that instant it is overdue.
  Closed and cancelled work must not inflate outstanding totals.
- **B.** Search by job number, name, site or client. Filter by stage, duty,
  due window and hold. Show job age and time in stage separately. With 151
  matches, traverse every result exactly once in stable order on an unchanged
  dataset. Open a detail view and return with filters and position intact.
  Show the ten latest distinct jobs viewed by that user, excluding any
  that have become inaccessible. A coordinator who loses a duty but retains
  office-wide visibility keeps the recent job.
- **C.** Detail shows the client and site, service, target date, assignees,
  next task, stage history, authorized schedule, effort and document summaries.
  Counts agree with a drill-down using the same filters. Distinguish no matches,
  unavailable data and missing permissions. Omit financial cards for staff
  without the relevant grant. Add each card only with its owning workflow.
- **D.** For 125 collected points against 100 estimated, show both numbers and
  125% of estimate, without automatically completing field work. With unknown
  or zero estimate, show the count and an unavailable ratio. Reject negative
  counts. Compare estimated field effort against actual field minutes from F08.

## F03 · Directory

- **A.** A coordinator creates an individual or organization with billing
  address and optional named contacts with phone or email. Search before
  creating. Similar names may prompt review but cannot silently merge records.
  Changing primary contact leaves at most one current primary per client.
- **B.** Reuse a client on two jobs. Retiring a contact or archiving the client
  preserves both histories and previously issued terms. Exclude retired choices
  from new assignments. Neither a contact nor an address grants sign-in rights.

## F04 · Lead intake and conversion

- **A.** Start new. Capture prospect, contact channel and service, with company, site,
  county, source, owner, priority, estimate, notes and next contact where known.
  A first attempt moves new to contacted. Record each channel, date, outcome,
  actor and next reminder together. Surface due reminders ordered by priority
  then earliest due. A missing reminder cannot masquerade as overdue.
- **B.** Flag incomplete inquiries as needs_details. Qualify when the site,
  service and contact are known. Record loss instead of deleting an inquiry.
  Exclude lost and converted leads from open reminders. Archive only terminal
  leads through a dedicated action. A general edit cannot set archive state.
- **C.** A coordinator converts a qualified lead once, selecting or creating
  the client and creating a linked project of the selected kind. Retain original inquiry
  details. Race two conversions. Expect one project and no orphan client.
  A counteroffer is a new proposal revision. Conversion alone is not a win.

## F05 · Projects, tasks and lifecycle

- **A.** A coordinator may also create either project kind for a known
  client. Require an automatically allocated company number, active client, job name, service
  and site. Capture county, target date and estimates when known. Concurrent
  creates must never alias the same number. Initial assignments must succeed
  or roll back with creation. Apply the same rule to an optional initial
  draft on a proposal. Check that an excessive deposit or expired draft
  leaves no job, assignments, revision or consumed number.
- **B.** Assign manager, researcher, crew, drafter and checker duties. Create,
  assign, reschedule, complete or cancel a task. An employee can complete
  their own assigned task. Completing a task or a visit alone never advances
  the job. Preserve the actor and time of each transition.
- **C.** Start tasks open, permit in_progress and then done, or cancellation
  before completion. A coordinator directs work through these stages.
  A direct job starts active in research immediately, including from a lead.
  It never requires a proposal, quote, separate authorization or release.
  Only proposal-origin work starts in quote and follows F06.

  | Current stage | Permitted next step |
  | --- | --- |
  | quote | research on F06 acceptance only |
  | research | field or, for office-only work, drafting with skip reason |
  | field | drafting |
  | drafting | review |
  | review | delivered on recorded review outcome, or drafting for reasoned rework |
  | delivered | complete |
  | complete, cancelled | None |

  Record the review outcome, actor and time before leaving review. Permit
  delivery only after approval. Reject a direct jump from quoting to field work.
  Require a reason for cancellation, allowed before delivery. Supersede any
  open proposal on cancellation. Closing or cancelling a job requires no open tasks or visits.
  Retain accepted terms, actual effort and billing history.
- **D.** Hold a nonterminal job with reason and resume to the same stage.
  Block advancement, new production activity and proposal decisions while
  held. Keep prior visits visible and flagged for rescheduling or cancellation.
  Coordinators may cancel open or in-progress tasks and outstanding visits
  during a hold. Resume before rescheduling visits or advancing tasks.
  Once all tasks and visits are closed, a coordinator may cancel the job
  before delivery without resuming it.
  Billing reconciliation remains possible on held and terminal jobs.
- **E.** Archive only complete or cancelled jobs without outstanding balances
  or draft invoices. Exclude them from active work and recents. A coordinator
  can search the archive and restore with reason. Deny edits while archived
  except restore. Restore retains terminal stage and all existing access
  restrictions. Historical reporting retains the underlying facts.

- **F.** Follow the [B1 sequence](adr/0008-numbering.md) across both offices.
  Create proposal work and direct projects against active clients. Reject
  supplied identifiers. A proposal revision keeps its number. On acceptance
  preserve both identifiers on the same UUID. A second conversion cannot
  consume a number. Race a proposal and direct project, and verify no
  collision. Roll back an invalid initial assignment with the whole job.
  Verify midnight at the company time zone and non-reuse after cancellation.

## F06 · Proposal terms and outcomes

- **A.** A coordinator prepares a numbered revision under a proposal-origin quote.
  Keep its original P- number across revisions and after conversion.
  Require recipient, scope, deliverables, timeline, fee, deposit and validity.
  Preserve assumptions and exclusions. Reject negative amounts, a deposit above
  the fee or excess precision. Record external issue as sent, freezing terms.
  Replacing an open draft or sent offer supersedes it atomically. Preserve
  all previous revisions. A rejected or expired offer allows a new draft.
- **B.** A coordinator records acceptance or rejection of the current sent
  revision with decision maker, decision time, recorder and a ready, same-job
  proposal evidence version. Do not allow a decision before issue, in the
  future, after expiry or on withdrawn terms. Validity runs through the last
  office-local calendar day. After midnight reject late acceptance even if
  an expiry process has yet to run.
- **C.** Acceptance moves the project to research once. Rejection leaves it
  in quote. After acceptance, attempt to replace the accepted revision.
  Expect rejection, no new draft, unchanged accepted terms and evidence,
  and the project still in research. Repeat with a stale draft request.
  Racing acceptance against supersession cannot leave both a new
  draft and a contract. Simulate failure after saving evidence association.
  Expect neither decision nor stage change. No email, payment, automatic
  invoice, customer login or public link results from recording a decision.

## F07 · Schedule and crew

- **A.** A coordinator creates a planned visit for a working project with title,
  activity, staff and positive interval. Include field work, research, drafting,
  review, meeting, delivery, travel and other work. Support location and private
  notes. Confirm, reschedule, complete or cancel. Completed and cancelled
  events remain in history. Do not silently drop visits outside the first page.
- **B.** Planned and confirmed visits reserve assigned staff. For one worker,
  09:00–10:00 and 10:00–11:00 can coexist. Reject a competing 09:30–10:30
  across jobs or offices without exposing other job details. Reject the whole
  crew change on a single conflict. Cancellation releases capacity. Require
  explicit offsets for ambiguous local times. Reject nonexistent local times.
  All-day work spans consecutive local midnights even on 23- or 25-hour days.
- **C.** At 09:30 show the first visit as ongoing and the second as next.
  Ignore earlier, cancelled and completed entries when selecting next. Break
  equal starts by stable ID. Date ranges include events crossing a boundary.

## F08 · Time and corrections

- **A.** An assigned employee records their own actual work with activity,
  start and either end or positive whole minutes, billable flag and optional
  note. Distinguish field, travel, research, drafting, review, administration,
  client contact, rework and other. Reject missing start, both duration forms,
  future work, overlapping active entries and nonpositive elapsed time. A
  manual 45 minutes at 10:00 ends at 10:45. Legacy date-only totals cannot
  be safely mapped to an interval. Preserve that requirement for review and
  never fabricate a midnight start.
- **B.** Correct one's own entry by reasoned void and linked replacement in
  one transaction while authorized. A duplicate correction cannot take effect
  twice. Preserve both versions. Changing billability alone cannot void effort.
  Repeat correction and void on held, completed and cancelled work. Keep
  new entries blocked in each case. Deny both edits after archival or
  loss of assignment.
- **C.** With 60 billable field minutes, 30 nonbillable field minutes, 20
  billable travel minutes and 15 void field minutes, expect 110 worked, 80
  billable, 90 actual field, 60 billable field and 20 travel minutes. Group
  elapsed minutes by activity before rounding hours for display. Scheduled
  travel contributes zero until recorded. Coordinators can review totals and
  billing sees permitted billable effort only.

## F09 · Private project documents

- **A.** Upload a titled operational record, proposal evidence or billing file
  under the corresponding grant. Show pending review until verified. A second
  version with the same name keeps the first intact. A rejected replacement
  cannot displace the last ready version. Test malformed bytes, empty files,
  size boundaries, scanner outage and a missing object. None can release
  unverified bytes.
- **B.** Download a ready version only after matching its document, project,
  category and current access. Removing assignment denies a previously valid
  request. An employee with operational access cannot list evidence names or
  read invoice bytes. Retirement blocks normal download. Reject retirement
  that would invalidate referenced proposal evidence.

## F10 · Billing and performance

- **A.** Billing prepares a draft with office-unique number, recipient, job
  and positive amount. Sending freezes terms and requires an issue date and
  due date in order. Record a positive receipt against a sent invoice by
  reference and date. Reject overpayment and duplicate posting. Reverse once
  with reason. Void only with reason and zero effective receipts. Preserve
  original amounts and actors. No payment processing or general ledger.
- **B.** On a 500.00 invoice, receipt of 200.00 leaves 300.00 partial. That
  balance becomes overdue the day after due date. Another 300.00 marks paid
  and clears overdue. Reversing it restores the previous balance. A draft
  of 600.00 and void of 400.00 contribute zero to issued amounts.
- **C.** For distinct projects with one draft of 100, sent offer of 200,
  accepted offer of 300 and rejected offer of 400, expect open quoted value
  200 and contracted value 300. Compute decision win rate by project using
  latest accepted or rejected decision per job, here 1 of 2 or 50%. Exclude
  superseded revisions. With no decisions display unavailable. Report issued
  and collected amounts separately. One job with multiple workers, visits and
  receipts contributes its fee once. A failed query must never yield a
  plausible zero. These are office-wide historical summaries for authorized
  roles, distinct from the active job queue.

## F11 · Internal survey records

- **A.** On an active, unheld job a coordinator tracks intake, subject
  parcel, deed and plat records,
  abutters, zoning, flood, subdivisions, control, easements, field preparation,
  drafting and QA. Mark items not_started, in_progress, needs_review, complete
  or not_applicable. Require source and checker to complete. One complete,
  one needing review and one inapplicable gives 50% readiness. With no
  applicable items show unavailable. Never infer professional approval.
- **B.** Link recording jurisdiction, kind, book and page or instrument,
  source and optional ready operational file to the correct project. Preserve
  leading zeros. Track adjoining owners, parcel identifiers, deed/plat links,
  zoning and subdivision or lot. Surface missing references for review as in
  `adjoiner-training-center.php` 220–271. Reject cross-project links.
- **C.** Keep benchmarks and other control points with identifiers, coordinates,
  units, reference system, datum and source. Require a vertical datum for
  elevation. Prevent two primaries. Derive title block and plat summaries
  from these facts, assignments, ordered notes and legend entries. A change
  to the primary must remove the stale value on the next read.
- **D.** Following `impervious-manager.php` 546–581, total included surfaces
  only. For 10,000 square feet at 20%, included areas 1,500 and 600 and an
  excluded 100, expect 2,100 used, −100 remaining, 105% of allowance and
  21% of lot. Accept a direct limit instead of a percentage. Reject competing
  limits. Missing limit gives unknown remaining area. Zero allowance has no
  defined usage ratio. Never substitute a jurisdictional rule or auto-certify.

## F12 · Support and training

- **A.** Report a bug, data issue, workflow question or feature request with
  module, priority, title, description and optional reproduction, expected and
  actual outcomes. A project reference requires assignment for employee
  reporters. Show employees only their own permitted reports. Do not attach
  session, URL or customer data automatically.
- **B.** Coordinator triage assigns an eligible owner. Move open to in_progress,
  resolved with explanation, then closed. Count open and in-progress once each.
  Link reviewed training guidance to the same workflow. Include F11 readiness
  checks from [E10](backlog.md). Do not infer individual proficiency
  from project completion.
