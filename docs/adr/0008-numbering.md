# ADR 0008 · Company proposal and project numbers

Accepted by the maintainer under revised B1 on 2026-12-15.

## Allocation

A work record has a stable UUID. Its public number comes from one PostgreSQL
allocation ledger across all offices. In the company calendar year, increment
one counter from 0001 through 9999. Render the last two year digits followed
by the four counter digits. A proposal starts with `P-`. A direct project has
no prefix. Callers explicitly choose the kind and never choose the number.

Use the start time of the SQL statement that allocates the number and one
company IANA time zone, initially `America/New_York`. For example, a request
that waits on a client lock until January 1 before issuing the project INSERT
uses the new year. An INSERT issued on December 31 that waits on the number
counter until January 1 retains its December allocation year. Office deadlines and browser clocks cannot change the
numbering year. The future company Admin dashboard will expose this setting
to authorized company administrators with version, audit and replay controls.
Existing identifiers never change when the setting changes.

Serialize allocations in the creation transaction. A candidate must be free
in both namespaces, including all historical reservations. A unique numeric
key enforces this even on concurrent requests. Keep committed reservations
through cancellation, archive and restoration. Failed transactions publish
nothing. At capacity or a century collision, fail closed. A larger format
would require a business decision. Per-office sequences and computing a
maximum in application code would allow collisions.

## Conversion

Keep the proposal number across every revision. On accepted conversion append
the bare digits to the same work record's identifier history. Retain the
original prefixed identifier and the link to its revisions. Consume no new
sequence value, even if acceptance occurs in a later year. Apply this within
the accepted proposal command under [ADR 0004](0004-consistency.md).
The database primitive alone neither approves a proposal nor releases work.
The decision and evidence workflow remains in E5 under B2.

## Acceptance example

| Operation | Issued number |
| --- | --- |
| North proposal | P-260001 |
| South proposal | P-260002 |
| North direct project | 260003 |
| Convert first proposal | 260001 |
| Next proposal | P-260004 |
| Convert second proposal | 260002 |
| First 2027 allocation | 270001 or P-270001 |

Exercise both orders at the year boundary, cross-office concurrency, failed
creation, cancellation, archive, duplicate conversion and exhaustion. Check
the ledger, current identifiers and retained proposal history after commit.
