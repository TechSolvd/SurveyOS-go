import { useState } from "react";
import {
  listLeads,
  ListLeadsQueue,
  type LeadReminder,
  type Inquiry,
  type Lead,
  type LeadPage,
} from "../api.gen";
import { Editor, timestamp, usePage, useRead, useWrite, useOffice } from "./shared";
import { Intake, Attempt, Convert } from "./LeadForms";

export function Reminders({
  count,
  items,
  due,
}: {
  count: number;
  items: LeadReminder[];
  due: () => void;
}) {
  const { office } = useOffice();
  return (
    <section className="record">
      <div className="line justify-between">
        <h2>Lead reminders · {count} due</h2>
        <button className="button" onClick={due}>
          View due leads
        </button>
      </div>
      <ul>
        {items.map((item) => (
          <li key={item.id} className="line border-t border-slate-200 py-2">
            <span className="badge">{item.priority}</span>
            <strong>{item.prospectName}</strong>
            <span>{item.service}</span>
            <span className="sm:ml-auto">{timestamp(item.nextFollowupAt, office)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

function Details({ info }: { info: Inquiry }) {
  return (
    <>
      <p>{[info.company, info.phone, info.email].filter(Boolean).join(" · ")}</p>
      <p>
        {[info.service, info.siteAddress ?? "Site needed", info.county].filter(Boolean).join(" · ")}
      </p>
      {info.source && <p>Source · {info.source}</p>}
      {info.estimatedFee && <p>Estimated fee · {info.estimatedFee}</p>}
      {info.notes && <p className="whitespace-pre-wrap">{info.notes}</p>}
    </>
  );
}

function History({ lead }: { lead: Lead }) {
  const { office } = useOffice();
  const original = lead.originalInquiry;
  return (
    <details>
      <summary className="cursor-pointer py-3 font-semibold">
        Original inquiry and attempts ({lead.followups.length})
      </summary>
      <div className="border-l-2 border-slate-300 pl-3">
        <strong>{original.prospectName}</strong>
        <p>
          {timestamp(lead.createdAt, office)} · {original.priority ?? "normal"} priority
        </p>
        <Details info={original} />
        {original.nextFollowupAt && (
          <p>Initial reminder · {timestamp(original.nextFollowupAt, office)}</p>
        )}
        <ol>
          {lead.followups.map((item) => (
            <li key={item.id} className="mt-2 border-t border-slate-200 py-2">
              <strong>
                {item.channel} · {item.outcome}
              </strong>
              <p>
                {item.displayName} · {timestamp(item.happenedAt, office)}
              </p>
              {item.note && <p className="whitespace-pre-wrap">{item.note}</p>}
              <p>
                {item.nextFollowupAt
                  ? "Next contact · " + timestamp(item.nextFollowupAt, office)
                  : "No reminder set"}
              </p>
            </li>
          ))}
        </ol>
      </div>
    </details>
  );
}

function LeadSummary({ lead, asOf, active }: { lead: Lead; asOf: string; active: boolean }) {
  const { office } = useOffice();
  const due = lead.nextFollowupAt && Date.parse(lead.nextFollowupAt) <= Date.parse(asOf);
  return (
    <>
      <div className="line justify-between">
        <h3>{lead.prospectName}</h3>
        <div className="line">
          <span className="badge">{lead.status.replace("_", " ")}</span>
          <span className="badge">{lead.priority} priority</span>
        </div>
      </div>
      <div>
        <Details info={lead} />
        <p>Owner · {lead.ownerName ?? (lead.ownerId ? "Previous employee" : "Unassigned")}</p>
        {active && (
          <p className={due ? "font-semibold text-orange-900" : ""}>
            {lead.nextFollowupAt
              ? (due ? "Due · " : "Next contact · ") + timestamp(lead.nextFollowupAt, office)
              : "No reminder set"}
          </p>
        )}
        {lead.archivedAt && <p>Archived · {timestamp(lead.archivedAt, office)}</p>}
      </div>
      <History lead={lead} />
    </>
  );
}

type Mode = "edit" | "attempt" | "convert" | "lost" | "archive" | "";
type Draft = { lead: Lead; mode: Mode };

function LeadRow({
  lead,
  asOf,
  missing,
  editing,
  set,
}: {
  lead: Lead;
  asOf: string;
  missing: boolean;
  editing: Mode;
  set: (mode: Mode) => void;
}) {
  const { open } = useOffice();
  const close = () => set("");
  const update = useWrite(close);
  const view = useWrite((result) => open(result.id));
  const terminal = lead.status === "lost" || lead.status === "converted";
  const qualified = lead.status === "qualified";
  const active = !missing && !terminal && !lead.archivedAt;
  const canArchive = !missing && terminal && !lead.archivedAt;
  const eligible = editing === "archive" ? canArchive : active;
  const blocked = missing
    ? "This lead has left this queue page. Your draft cannot be saved here."
    : !eligible
      ? "This lead no longer accepts this change. Review its current status."
      : undefined;
  return (
    <article className="record">
      {missing ? (
        <h3>Draft for {lead.prospectName}</h3>
      ) : (
        <LeadSummary lead={lead} asOf={asOf} active={active} />
      )}
      {active && (
        <>
          <fieldset disabled={update.locked || !!editing} className="line">
            <button className="button" onClick={() => set("edit")}>
              Edit lead
            </button>
            <button className="button" onClick={() => set("attempt")}>
              Record attempt
            </button>
            {lead.status !== "needs_details" && (
              <button
                className="button"
                onClick={() =>
                  update.send(
                    "lead.status",
                    { id: lead.id, input: { status: "needs_details" } },
                    lead.version,
                  )
                }
              >
                Needs details
              </button>
            )}
            {!qualified && (
              <button
                disabled={!lead.siteAddress}
                className="button primary"
                onClick={() =>
                  update.send(
                    "lead.status",
                    { id: lead.id, input: { status: "qualified" } },
                    lead.version,
                  )
                }
              >
                Qualify
              </button>
            )}
            {qualified && (
              <button className="button primary" onClick={() => set("convert")}>
                Convert lead
              </button>
            )}
            <button className="link" onClick={() => set("lost")}>
              Mark lost
            </button>
          </fieldset>
          {update.feedback}
        </>
      )}
      {editing === "edit" && <Intake lead={lead} blocked={blocked} close={close} />}
      {editing === "attempt" && <Attempt lead={lead} blocked={blocked} close={close} />}
      {editing === "convert" && <Convert lead={lead} blocked={blocked} close={close} />}
      {editing === "lost" && (
        <Editor
          action="lead.status"
          label="Confirm loss"
          blocked={blocked}
          parent={lead}
          done={close}
          cancel={close}
          input={() => ({ status: "lost" })}
        >
          <p>Close this inquiry and remove its reminder? This action is final.</p>
        </Editor>
      )}
      {editing === "archive" && (
        <Editor
          action="lead.archive"
          blocked={blocked}
          label="Confirm archive"
          parent={lead}
          done={close}
          cancel={close}
          input={() => ({})}
        >
          <p>Move this lead and its history to the archive?</p>
        </Editor>
      )}
      {canArchive && !editing && (
        <button className="button" onClick={() => set("archive")}>
          Archive lead
        </button>
      )}
      {!missing && lead.projectId && (
        <div>
          <button
            className="link"
            disabled={view.locked}
            onClick={() => view.send("project.view", { id: lead.projectId, input: {} })}
          >
            Open linked project
          </button>
          {view.feedback}
        </div>
      )}
    </article>
  );
}

export function Leads({ initial, hidden }: { initial: ListLeadsQueue; hidden: boolean }) {
  const [queue, select] = useState(initial);
  const [creating, set] = useState(false);
  const page = usePage();
  if (hidden) return null;
  return (
    <>
      <div className="line justify-between">
        <h2>Lead queue</h2>
        <button className="button primary" disabled={creating} onClick={() => set(true)}>
          New lead
        </button>
      </div>
      {creating && <Intake close={() => set(false)} />}
      <nav className="line" aria-label="Lead queues">
        {Object.values(ListLeadsQueue).map((value) => (
          <button
            key={value}
            aria-pressed={queue === value}
            className="button"
            onClick={() => {
              select(value);
              page.reset();
            }}
          >
            {value.charAt(0).toUpperCase() + value.slice(1)}
          </button>
        ))}
      </nav>
      <Rows key={queue + "/" + (page.cursor ?? "")} queue={queue} page={page} />
    </>
  );
}
function Rows({ queue, page }: { queue: ListLeadsQueue; page: ReturnType<typeof usePage> }) {
  const { office } = useOffice();
  const [drafts, setDrafts] = useState(() => new Map<string, Draft>());
  const params = { officeId: office.id, queue, cursor: page.cursor };
  const { data, notice } = useRead<LeadPage>(["leads", params], (init) => listLeads(params, init));
  if (!data) return notice;
  // Keep the same keyed editor across authorized page refreshes. Removed
  // rows supply draft defaults only and cannot authorize another write.
  const current = new Set(data.rows.map((lead) => lead.id));
  const removed = Array.from(drafts.values(), (draft) => draft.lead).filter(
    (lead) => !current.has(lead.id),
  );
  function edit(lead: Lead, mode: Mode) {
    setDrafts((previous) => {
      const next = new Map(previous);
      if (mode) next.set(lead.id, { lead, mode });
      else next.delete(lead.id);
      return next;
    });
  }
  return (
    <>
      {notice}
      <p role="status">
        {data.total} {queue} · {timestamp(data.asOf, office)} (
        {office.timeZone ?? "America/New_York"})
      </p>
      {!data.rows.length && <p>No leads on this page.</p>}
      {[...data.rows, ...removed].map((lead) => (
        <LeadRow
          lead={lead}
          key={lead.id}
          asOf={data.asOf}
          missing={!current.has(lead.id)}
          editing={drafts.get(lead.id)?.mode ?? ""}
          set={(mode) => edit(lead, mode)}
        />
      ))}
      {page.controls(data.nextCursor)}
    </>
  );
}
