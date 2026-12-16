# B2 · Direct jobs and proposal conversion

The maintainer clarified the two creation paths on 2026-12-16. The same
choice applies when converting a qualified lead or creating work for a client.

- A direct job receives YY#### and starts active in research immediately.
  No proposal, quote stage, separate authorization or release is required.
- Proposal work receives P-YY#### and starts in quote. Apply F06 to the
  current sent revision. Acceptance retains the digits, project identity
  and history. Both paths use the same annual allocation ledger.
- A coordinator records the external decision with the evidence specified
  in F06. Rejection leaves the job in quote. Apply B3 to cancellation.

For a new decision, use database time sampled after obtaining the project
and evidence locks and rechecking access. Use the same instant for expiry
validation and audit entry time. Keep the external decision time separate.
A replay of a prior committed decision follows A3.

The coordinator records an external decision. Phase 1 sends no email,
publishes no document and creates no portal account, invoice or payment.
Explicit client sharing and online assent stay in Phase 2.

## Acceptance examples

### [#14 · Draft and issue revisions](https://github.com/TechSolvd/SurveyOS-go/issues/14)

- Create a proposal-origin quote with an optional initial draft. A deposit
  above the fee fails the entire creation, including assignments and number
  allocation. A valid draft retains the original proposal number.
- Record external issue and freeze the sent terms. A counteroffer creates a
  new revision and supersedes the previous open revision in one transaction.
  Preserve the older terms. A rejected or expired offer permits a new draft.

### [#15 · Record decisions and release work](https://github.com/TechSolvd/SurveyOS-go/issues/15)

- For a sent offer valid through June 30 in the owning office, accept an
  otherwise valid decision recorded at 23:59:59 on June 30. Reject a fresh
  entry at 00:00 on July 1 even if the client decided on June 30. Reject
  decisions before issue, in the future, on hold or against withdrawn terms.
  If the request arrives at 23:59:59 but waits for the project lock until
  00:00, reject the new decision and leave the quote unchanged. Repeat on
  an office-local day with a daylight-saving transition.
- Require a ready, unretired proposal evidence version for the same job
  for either outcome. Deny cross-office, wrong-category and quarantined
  evidence. A failure after linking evidence rolls back the link, decision,
  identifier change and stage change. Preserve the failure audit.
- Accepting P-260001 adds 260001 to the same project and enters research
  once. Replaying the committed command after reauthorization returns the
  original result. A new decision cannot overwrite it. Racing acceptance
  with supersession leaves either the accepted revision or a replacement
  draft. Reject attempts to retire referenced evidence.
- Verify that an eligible cancellation preserves the accepted record.
  Exercise open-task and open-visit guards as those capabilities become
  available. E9 owns cross-module lifecycle completion.

## Existing constraints

Use [F05–F06](functional.md), [proposal data rules](database.md#f06--proposal-revisions),
[office grants and command replay](technical.md), [A3](adr/0004-consistency.md),
[A4](adr/0005-documents.md) and [B1](adr/0008-numbering.md).
