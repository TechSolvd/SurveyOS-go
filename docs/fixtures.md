# Synthetic employee dashboard fixture

Use synthetic inputs only under A7 for [E1 and E2](backlog.md). Claude can use
these inputs to derive independent tests from the [functional cases](functional.md)
and [technical criteria](technical.md). No seed data or tests run from this file.

Freeze time at 2026-01-15T15:00:00Z, 10:00 in America/New_York. Both offices
use that zone. Reset before each case. Use the labels below to look up the
distinct IDs returned by the system. Use synthetic identities and local
test doubles only.

## E1 · Empty home and identity

Create North and South offices. Give North staff Ada Test, Cal Test and
Dee Test exactly one grant each, respectively employee, coordinator and
administrator. Give Ari Test only the South employee grant. Ada and Ari
share initials. No staff member belongs to both offices.

- F01.A–B, N01–N03. With no jobs, Ada sees North and an empty home.
  Ari sees South. Neither sees the other office. Dee can manage North
  grants but cannot inspect business records.
- N01, N03. After logout, a request using the former session returns 401.
  An authenticated attempt by Ada to change grants returns 403. Neither
  request changes any grant.

In separate F01.F cases, add a North auditor and second administrator.
Race removal of each administrator, then repeat a successful role replacement
with reordered roles and the same key. Expect one success record per committed
command and no duplicate version advance. An auditor may see action and
outcome in North without seeing raw change facts or another office's events.

## E2 · Matching names and distinct work

Start from E1. In each office create a distinct active client named Fixture
Company. Give each job the local client, boundary survey service, the initial
stage for its kind (quote for P-260001 and research for both direct jobs) and a target date of 2026-01-22. Use the company sequence in [ADR 0008](adr/0008-numbering.md). Use distinct fictional site labels.

| Office | Job | Name | Site | Crew duty |
| --- | --- | --- | --- | --- |
| North | P-260001 | Marker East | Test Site A | Ada |
| North | 260002 | Marker West | Test Site B | Unassigned |
| South | 260003 | Marker South | Test Site C | Ari |

On North P-260001 assign Ada three open tasks due at 09:59, 10:00 and 10:01
on the frozen local date. Add a done task and a cancelled task due at 09:00.

- F02.A–C, F05.B. Ada sees one job and three unfinished tasks, one overdue,
  one due now and one upcoming. Cal sees two jobs in the North office queue.
  Completing Ada's first task removes the overdue item and leaves the job
  in quote. Compare counts with the matching detail lists.
- F02.B–C, F03.B, N02–N03. Searching Marker returns only permitted jobs.
  Ada's search for Marker South returns zero matches. Requests for North
  260002 and South 260003 by ID return 404 for Ada. Dee sees neither job.
  Check that foreign site labels and IDs never appear in results or recents.
- F01.C, N02. Have Ada open North P-260001. Remove her employee grant, then
  restore the grant and sign in again. Expect no jobs or recents until
  reassignment. A fresh crew assignment restores only North P-260001 access.
- F02.B, N03. In a separate run add North 260004 through 260152, each named
  Marker followed by its number, with distinct sites and no assignee.
  Cal's North office search for Marker returns 151 distinct jobs over
  seven default pages, six of 25 and one of 1. Repeat unchanged and compare
  the ordered IDs. Ari's job must never appear.

## E3 · Follow-up and conversion

For [#10](https://github.com/TechSolvd/SurveyOS-go/issues/10) use Cal in
North. Give a second coordinator a separate South lead. At the fixture
instant, put a low-priority reminder yesterday and two high-priority
reminders at 14:00Z and 15:00Z today. Include an open lead without a
reminder and one due tomorrow. Expect both high priorities first, earliest
first, then low. Neither missing nor future contacts count as due. No South
record appears. Ada cannot list leads or read the preview.

Log two attempts by Cal. Record the first actor, time, channel, outcome
and next contact. Omit next contact on the second attempt. Both attempts
survive and the lead leaves the due queue. Verify new becomes contacted,
then move to needs_details. Reject qualification without a site. Edit
the inquiry, confirm original values still exist, then qualify. In a
separate case record loss and archive. Reject archive of open records.

For [#11](https://github.com/TechSolvd/SurveyOS-go/issues/11) race two
conversions of the same qualified lead. Test identical and distinct keys.
A retry returns the same project. Competing writes produce one project, one
number and no duplicate client. Test selecting an active local client and
creating a new one. Reject foreign and archived clients. Inject failure at
project, history and receipt insertion. The qualified lead stays due, the
counter stays unchanged and no partial client, project or success audit
survives. Successful conversion removes the reminder. Archive the lead and
check that the original inquiry, attempts and project reference remain.
