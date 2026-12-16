import { useState } from "react";
import {
  listDocuments,
  type DocumentHistory,
  type Job,
  type ProjectDetail,
  type ProposalRevision,
  type ProposalTerms,
} from "../api.gen";
import { OfficeTime, officeInstant } from "./OfficeTime";
import { Editor, field, timestamp, useOffice, usePage, useRead } from "./shared";

const paragraphs = [
  ["scope", "Scope"],
  ["deliverables", "Deliverables"],
  ["timeline", "Timeline"],
  ["assumptions", "Assumptions"],
  ["exclusions", "Exclusions"],
] as const;

function cents(value: string) {
  if (!/^[0-9]{1,12}(\.[0-9]{1,2})?$/.test(value))
    throw Error("Use nonnegative amounts with at most 12 whole digits and two decimal places.");
  const [whole, fraction = ""] = value.split(".");
  return Number(whole + fraction.padEnd(2, "0"));
}

export function readTerms(form: FormData): ProposalTerms {
  const fee = field(form, "fee");
  const deposit = field(form, "deposit");
  if (cents(deposit) > cents(fee)) throw Error("The deposit cannot exceed the fee.");
  return {
    recipient: field(form, "recipient"),
    validUntil: field(form, "validUntil"),
    scope: field(form, "scope"),
    deliverables: field(form, "deliverables"),
    timeline: field(form, "timeline"),
    assumptions: field(form, "assumptions") || undefined,
    exclusions: field(form, "exclusions") || undefined,
    fee,
    deposit,
  };
}

export function TermsFields({ terms }: { terms?: ProposalTerms }) {
  const { office } = useOffice();
  return (
    <fieldset className="fields">
      <legend>Proposal terms</legend>
      <label className="field">
        Recipient
        <input name="recipient" required defaultValue={terms?.recipient} />
      </label>
      <label className="field">
        Valid through ({office.timeZone ?? "America/New_York"})
        <input name="validUntil" type="date" required defaultValue={terms?.validUntil} />
      </label>
      <label className="field">
        Fee
        <input name="fee" inputMode="decimal" required defaultValue={terms?.fee} />
      </label>
      <label className="field">
        Deposit
        <input name="deposit" inputMode="decimal" required defaultValue={terms?.deposit} />
      </label>
      {paragraphs.map(([name, label]) => {
        const optional = name === "assumptions" || name === "exclusions";
        return (
          <label className="field" key={name}>
            {label}
            {optional && " (optional)"}
            <textarea name={name} required={!optional} defaultValue={terms?.[name]} />
          </label>
        );
      })}
    </fieldset>
  );
}

function Revision({ item, latest }: { item: ProposalRevision; latest: boolean }) {
  const { office } = useOffice();
  const { terms } = item;
  return (
    <details className="record" open={latest}>
      <summary>
        Revision {item.revision} · {item.status} · {timestamp(item.createdAt, office)}
      </summary>
      <dl className="proposal-terms">
        <div>
          <dt>Recipient</dt>
          <dd>{terms.recipient}</dd>
        </div>
        <div>
          <dt>Valid through</dt>
          <dd>{terms.validUntil}</dd>
        </div>
        <div>
          <dt>Fee</dt>
          <dd>{terms.fee}</dd>
        </div>
        <div>
          <dt>Deposit</dt>
          <dd>{terms.deposit}</dd>
        </div>
        {paragraphs.map(
          ([name, label]) =>
            terms[name] && (
              <div key={name}>
                <dt>{label}</dt>
                <dd>{terms[name]}</dd>
              </div>
            ),
        )}
      </dl>
      {item.sentAt && <p>Sent {timestamp(item.sentAt, office)}</p>}
      {item.decidedAt && (
        <p>
          Decision by {item.decisionMaker} · {timestamp(item.decidedAt, office)}
          <br />
          Recorded by {item.recordedBy}
          {item.recordedAt && " · " + timestamp(item.recordedAt, office)}
          <br />
          Evidence version {item.evidenceVersionId}
        </p>
      )}
    </details>
  );
}

function Evidence({ job }: { job: Job }) {
  const { office } = useOffice();
  const page = usePage();
  const { data, notice, refetch } = useRead<DocumentHistory>(
    ["proposalEvidence", job.id, page.cursor],
    (init) => listDocuments(office.id, job.id, "proposal", { cursor: page.cursor }, init),
  );
  const choices = data?.versions.filter(
    (item) => item.category === "proposal" && item.state === "ready" && !item.retired,
  );
  return (
    <>
      {notice}
      <label className="field">
        Evidence version
        <select key={page.cursor ?? ""} required name="evidenceVersionId" defaultValue="">
          <option value="" disabled>
            Choose a ready version
          </option>
          {choices?.map((item) => (
            <option key={item.id} value={item.id}>
              {item.title} · v{item.number} · {item.filename} · {timestamp(item.createdAt, office)}
            </option>
          ))}
        </select>
      </label>
      {data && !choices?.length && (
        <p>
          No ready versions on this page. Upload evidence under Private documents or check again
          after scanning.
        </p>
      )}
      {page.controls(data?.nextCursor)}
      <button type="button" className="button" onClick={() => void refetch()}>
        Refresh evidence
      </button>
    </>
  );
}

type Edit = { action: "draft" | "send" | "decide"; revision?: ProposalRevision };

function ProposalEditor({
  edit,
  project,
  close,
}: {
  edit: Edit;
  project: ProjectDetail;
  close: () => void;
}) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const { job } = project;
  const current = project.proposals?.[0];
  const { revision, action } = edit;
  const blocked =
    job.held ||
    job.stage !== "quote" ||
    (action !== "draft" && (current?.id !== revision?.id || current?.status !== revision?.status))
      ? "This action is no longer available. Review the current project and revision."
      : undefined;
  return (
    <Editor
      action={"proposal." + action}
      parent={job}
      blocked={blocked}
      label={
        action === "draft" ? "Save draft" : action === "send" ? "Confirm sent" : "Save decision"
      }
      childId={action === "draft" ? undefined : revision?.id}
      done={close}
      cancel={close}
      input={(form) => {
        if (action === "draft") return { terms: readTerms(form) };
        if (action === "send") return {};
        const evidenceVersionId = field(form, "evidenceVersionId");
        if (!evidenceVersionId) throw Error("Choose a ready version for this decision.");
        return {
          evidenceVersionId,
          outcome: field(form, "outcome"),
          decisionMaker: field(form, "decisionMaker"),
          decidedAt: officeInstant(form, "decidedAt", zone),
        };
      }}
    >
      {action === "draft" && (
        <>
          {current && ["draft", "sent"].includes(current.status) && (
            <p>Saving a new draft supersedes revision {current.revision}.</p>
          )}
          <TermsFields terms={revision?.terms} />
        </>
      )}
      {action === "send" && (
        <p>
          Confirm that revision {revision?.revision} has been sent to {revision?.terms.recipient}.
          This records the issue and freezes the terms. No email will be sent.
        </p>
      )}
      {action === "decide" && (
        <>
          <h3>External decision for revision {revision?.revision}</h3>
          <p>
            Acceptance starts research under job {job.jobNumber.slice(2)}. Rejection keeps the
            project in quote.
          </p>
          <div className="fields">
            <label className="field">
              Decision
              <select name="outcome" required defaultValue="">
                <option value="" disabled>
                  Choose a decision
                </option>
                <option value="accepted">Accepted</option>
                <option value="rejected">Rejected</option>
              </select>
            </label>
            <label className="field">
              Decision maker
              <input required name="decisionMaker" />
            </label>
            <OfficeTime name="decidedAt" zone={zone} />
            <Evidence job={job} />
          </div>
        </>
      )}
    </Editor>
  );
}

export function ProposalPanel({ project }: { project: ProjectDetail }) {
  const [edit, setEdit] = useState<Edit>();
  const { job, proposals = [] } = project;
  const latest = proposals[0];
  const proposed = job.jobNumber.startsWith("P-");
  if (!proposed && !latest) return null;
  return (
    <section className="proposal-panel">
      <h2>Proposal {latest?.number ?? job.jobNumber}</h2>
      {!latest && <p>No proposal revisions yet.</p>}
      {proposals.map((item) => (
        <Revision key={item.id} item={item} latest={item === latest} />
      ))}
      {edit ? (
        <ProposalEditor edit={edit} project={project} close={() => setEdit(undefined)} />
      ) : (
        proposed &&
        job.stage === "quote" &&
        !job.held && (
          <div className="line">
            {latest?.status === "draft" && (
              <button
                className="button primary"
                onClick={() => setEdit({ action: "send", revision: latest })}
              >
                Mark as sent
              </button>
            )}
            {latest?.status === "sent" && (
              <button
                className="button primary"
                onClick={() => setEdit({ action: "decide", revision: latest })}
              >
                Record decision
              </button>
            )}
            <button
              className="button"
              onClick={() => setEdit({ action: "draft", revision: latest })}
            >
              {latest ? "New revision" : "Draft proposal"}
            </button>
          </div>
        )
      )}
    </section>
  );
}
