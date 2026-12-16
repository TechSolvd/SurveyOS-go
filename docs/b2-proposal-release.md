# B2 · Proposal decisions and release to research

**Unresolved.** This document preserves the earlier proposal. Its merge
did not approve B2. Follow [decision management](../AGENTS.md#decision-management)
and record the maintainer’s conversational decision in the
[decision register](decisions.md) with the applicable E5 implementation.

## Choices for the maintainer

| Question | Recommended Phase 1 rule | Consequence |
| --- | --- | --- |
| Which jobs can enter research? | Only a proposal-origin quote with recorded acceptance of its current sent revision. Allow no direct-job exception. | A direct job keeps its number and stays in quote. If direct work must proceed, specify who can release it and what evidence is required before approving an exception. |
| Who may record a decision? | A coordinator with current access to the owning office and project records the named external client representative’s decision. Require evidence of the representative’s authority in the attached record. | Staff identity and external decision maker remain separate. If authority is unclear, leave the offer undecided. |
| When does an offer expire? | Use the owning office’s calendar. Both the external decision and its recording must precede the start of the day after the validity date. | A delayed expiry job cannot extend validity. An earlier decision date cannot rescue a late entry. |
| Who can cancel? | The authorized coordinator applies the existing B3 project cancellation rules. Supersede open offers on cancellation. Preserve accepted terms and evidence. | Reject cancellation from delivery onward or with open tasks or visits. A client rejection alone leaves the job in quote. |

The proposed authority check extends F06.B. The coordinator would review
the evidence for authority to act for this client before recording either
outcome. The system would check the recorder’s grant and the evidence version.
It would make no automated determination of the signer’s authority.
If approved, add this staff responsibility to F06.B.

For a new decision, use database time sampled after obtaining the project
and evidence locks and rechecking access. Use the same instant for expiry
validation and audit entry time. Keep the external decision time separate.
A replay of a prior committed decision follows A3.

The coordinator records an external decision. Phase 1 sends no email,
publishes no document and creates no portal account, invoice or payment.
Explicit client sharing and online assent stay in Phase 2.

## Proposed acceptance examples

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
The examples guide independent acceptance design if B2 is approved.
