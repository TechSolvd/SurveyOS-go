# B4 and B5 · Scheduled visits and actual work

**Proposed for separate maintainer decisions.** A crew booking reserves a
person’s time. Only an employee’s actual entry contributes worked minutes.
Approving one policy does not approve the other. E6 and E7 each depend on
E5. Record each disposition, approver, date and exceptions in the
[decision register](decisions.md) before synchronizing contracts and
implementation issues.

## B4 · When may a coordinator reserve a crew?

| Choice | Recommendation | Effect |
| --- | --- | --- |
| Calendar | Use the project office’s configured IANA zone for scheduling and local deadlines. Confirm each office’s zone before use. | A browser clock or the company numbering zone cannot move a booking. Require an explicit offset in a repeated hour and reject a nonexistent local time. |
| Capacity | Reserve every eligible crew member for planned and confirmed visits. Include the start and exclude the end. Allow no overlap override. | Check the worker across jobs and offices. One conflict rejects the entire change without revealing the competing job. Recheck on edits, confirmation and reassignment. |
| All-day visits | Reserve from local midnight until the following local midnight. | The elapsed duration may be 23 or 25 hours. Adding a fixed 24 hours would book the wrong interval. |
| Cancellation and holds | Release a cancelled visit’s capacity. Keep existing reservations visible and flagged on hold until rescheduled or cancelled. | A hold blocks new production. Cancelling a visit alone never cancels the project. Existing B3 project cancellation guards still apply. |

### Proposed checks for [#16](https://github.com/TechSolvd/SurveyOS-go/issues/16) and [#17](https://github.com/TechSolvd/SurveyOS-go/issues/17)

Use a separate synthetic fixture with one America/New_York office and one
America/Chicago office. Assign an eligible worker to a job in each office.
Keep the [original dashboard fixture](fixtures.md) unchanged.

- On January 15, 2026, reserve 09:00–10:00 in New York. A Chicago
  booking at 08:30–09:30 conflicts. A booking at 09:00–10:00 in Chicago
  starts when the New York visit ends. At 09:30 New York time, show the
  first as ongoing and the second as next. At 10:00 show the second as
  ongoing. Check both offices independently for unauthorized detail.
- Race two overlapping requests for that worker. Exactly one succeeds.
  The losing crew has no partial allocation. Cancel the winner and try
  again. Preserve the cancelled visit in history.
- In America/New_York, check all-day visits on March 8 and November 1,
  2026. Reject March 8 at 02:30. Distinguish November 1 at 01:30 with
  offsets −04:00 and −05:00. Include visits crossing the search boundary
  and traverse all pages. Exclude completed and cancelled visits from next.
- Apply [F01C](database.md#f01c--revocation-and-re-entry) when the worker’s
  last duty on one job ends. Remove that worker from that job’s planned
  and confirmed visits. Return affected confirmations to planned. Keep
  the rest of the crew booked. Verify that the worker’s booking on the
  other office’s job survives.
  Queue unstaffed visits for review. They cannot be confirmed or completed.
  Preserve history. Restoring the role alone restores neither bookings nor access.

## B5 · What counts as work and who may correct it?

| Choice | Recommendation | Effect |
| --- | --- | --- |
| Entry | Require a minute-aligned start and either an end or positive whole minutes. Use actual elapsed time. | Reject future work, overlapping active entries and date-only totals. Never fabricate a midnight start. |
| Travel and rounding | Record actual travel explicitly with its billable flag. Sum integer minutes before displaying hours. | Scheduled travel and route estimates add zero. Keep minutes authoritative and avoid per-entry rounding. |
| Corrections | Permit only the original employee with current access and assignment to void and replace an entry with a reason. | After reassignment, deny correction and replay without authorization. Preserve the original. Escalate unresolved corrections for review without giving coordinators edit rights. |
| Review and locking | Keep E7 operational. Allow scoped coordinator review and limit billing visibility to permitted billable effort. | Introduce no approval state or period lock in E7. Decide approval authority, lock dates and reopening rules before relying on these records for payroll or invoicing. |

One B5 question remains for the maintainer. May an authorized employee
record or correct actual work completed before a project went on hold
while that hold is active? B3 still blocks new production activity.

If the maintainer adopts the operational scope above, project management
should retain the unresolved approval and locking questions under B5.
Before any proposal to use time for invoicing, surface those questions
for the maintainer alongside B6. This leaves manual billing scope unchanged.

### Proposed checks for [#18](https://github.com/TechSolvd/SurveyOS-go/issues/18) and [#19](https://github.com/TechSolvd/SurveyOS-go/issues/19)

- A historical 10:00 entry for 45 minutes ends at 10:45. Allow a second
  entry at 10:45. Reject one at 10:44 even in another office, without
  disclosing the other record. On the repeated November hour above,
  01:30 −04:00 through 01:30 −05:00 is 60 elapsed minutes.
- Race two individually valid commands for one employee across offices.
  Extend a 10:00–10:30 entry to 10:45 while adding an entry for
  10:30–11:00 on the same date in the same time zone. Exactly one write
  commits. A failed replacement leaves the original active. Replay
  a successful correction once and verify one linked replacement. Changing
  billability alone preserves total effort.
- Use 60 billable field minutes, 30 nonbillable field minutes, 20 billable
  travel minutes and 15 void field minutes. Expect 110 worked, 80 billable,
  90 actual field, 60 billable field and 20 travel minutes. Confirm that
  125 points against 100 estimated displays 125% without completing work.
  A zero or missing estimate leaves the ratio unavailable.

See [F01–F02 and F05–F08](functional.md), [scheduling and time data rules](database.md),
[N02–N04](technical.md) and [A3](adr/0004-consistency.md). Calendar feeds,
route automation and payroll integrations remain outside these decisions.
