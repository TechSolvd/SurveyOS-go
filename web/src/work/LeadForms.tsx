import { useState } from "react";
import { listClients, listWorkers, type ClientPage, type Lead, type Worker } from "../api.gen";
import { Editor, field, useOffice, useRead, usePage } from "./shared";
import { dueInstant, localInput, possibleInstants } from "./time";
import { JobFields } from "./Project";

type Props = { lead: Lead; close: () => void; blocked?: string };

function OfficeTime({
  zone,
  initial,
  name,
}: {
  zone: string;
  initial?: string;
  name: "next" | "happenedAt";
}) {
  const [value, setValue] = useState(() => (initial ? localInput(initial, zone) : ""));
  const occurrences = possibleInstants(value, zone);
  const preferred =
    initial &&
    occurrences.find((iso) => Date.parse(iso) === Math.floor(Date.parse(initial) / 1000) * 1000);
  return (
    <>
      <label className="field">
        {name === "next" ? "Next contact (" + zone + ", optional)" : "Attempt time (" + zone + ")"}
        <input
          type="datetime-local"
          step={1}
          name={name}
          required={name === "happenedAt"}
          defaultValue={value}
          onChange={(e) => setValue(e.target.value)}
        />
      </label>
      {occurrences.length > 1 && (
        <label className="field">
          {name === "next" ? "Which occurrence for next contact?" : "Which occurrence for attempt?"}
          <select key={value} name={name + "Occurrence"} required defaultValue={preferred ?? ""}>
            <option value="" disabled>
              Choose the time offset
            </option>
            {occurrences.map((iso, i) => (
              <option key={iso} value={iso}>
                {i === 0 ? "First" : "Second"} ·{" "}
                {new Date(iso).toLocaleTimeString("en-US", {
                  timeZone: zone,
                  timeZoneName: "shortOffset",
                })}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  );
}

function officeInstant(
  form: FormData,
  name: "next" | "happenedAt",
  zone: string,
  initial?: string,
) {
  const selected = field(form, name + "Occurrence");
  const original =
    initial &&
    (!selected ||
      Math.floor(Date.parse(initial) / 1000) === Math.floor(Date.parse(selected) / 1000))
      ? initial
      : selected;
  return dueInstant(field(form, name), zone, original);
}

export function Intake({
  lead,
  close,
  blocked,
}: {
  lead?: Lead;
  close: () => void;
  blocked?: string;
}) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const { data, notice } = useRead<Worker[]>(["workers"], (init) =>
    listWorkers({ officeId: office.id }, init),
  );
  if (!data)
    return (
      <>
        {notice}
        <button className="button" onClick={close}>
          Cancel
        </button>
      </>
    );
  return (
    <>
      {notice}
      <Editor
        action={lead ? "lead.edit" : "lead.create"}
        blocked={blocked}
        label={lead ? "Save lead" : "Create lead"}
        parent={lead}
        cancel={close}
        done={close}
        input={(form) => {
          const get = (name: string) => field(form, name) || undefined;
          if (!form.has("ownerId")) throw Error("Choose another owner or select Unassigned.");
          if (!get("email") && !get("phone"))
            throw Error("Provide an email address or phone number.");
          return {
            prospectName: get("prospectName"),
            service: get("service"),
            company: get("company"),
            email: get("email"),
            phone: get("phone"),
            siteAddress: get("siteAddress"),
            county: get("county"),
            priority: get("priority"),
            source: get("source"),
            ownerId: get("ownerId"),
            estimatedFee: get("estimatedFee"),
            notes: get("notes"),
            nextFollowupAt: officeInstant(form, "next", zone, lead?.nextFollowupAt),
          };
        }}
      >
        <h3>{lead ? "Edit inquiry" : "New inquiry"}</h3>
        <p>Include an email address or phone number. A site is required to qualify.</p>
        <div className="fields">
          <label className="field">
            Prospect name
            <input required name="prospectName" defaultValue={lead?.prospectName} />
          </label>
          <label className="field">
            Company
            <input name="company" defaultValue={lead?.company} />
          </label>
          <label className="field">
            Email
            <input type="email" name="email" defaultValue={lead?.email} />
          </label>
          <label className="field">
            Phone
            <input type="tel" name="phone" defaultValue={lead?.phone} />
          </label>
          <label className="field">
            Service
            <input required name="service" defaultValue={lead?.service} />
          </label>
          <label className="field">
            Source
            <input name="source" defaultValue={lead?.source} />
          </label>
          <label className="field">
            Site address
            <input
              name="siteAddress"
              required={lead?.status === "qualified"}
              defaultValue={lead?.siteAddress}
            />
          </label>
          <label className="field">
            County
            <input name="county" defaultValue={lead?.county} />
          </label>
          <label className="field">
            Owner
            <select name="ownerId" defaultValue={lead?.ownerId ?? ""}>
              <option value="">Unassigned</option>
              {lead?.ownerId && !data.some((w) => w.staffId === lead.ownerId) && (
                <option disabled value={lead.ownerId}>
                  Choose another owner
                </option>
              )}
              {data.map((w) => (
                <option value={w.staffId} key={w.staffId}>
                  {w.displayName}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            Priority
            <select name="priority" defaultValue={lead?.priority ?? "normal"}>
              <option value="high">High</option>
              <option value="normal">Normal</option>
              <option value="low">Low</option>
            </select>
          </label>
          <label className="field">
            Estimated fee
            <input
              name="estimatedFee"
              inputMode="decimal"
              pattern="[0-9]{1,12}([.][0-9]{1,2})?"
              title="Up to 12 digits and two decimal places"
              defaultValue={lead?.estimatedFee}
            />
          </label>
          <OfficeTime name="next" zone={zone} initial={lead?.nextFollowupAt} />
        </div>
        <label className="field">
          Notes
          <textarea rows={3} name="notes" defaultValue={lead?.notes} />
        </label>
      </Editor>
    </>
  );
}

export function Attempt({ lead, close, blocked }: Props) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const [now] = useState(() => new Date(Math.floor(Date.now() / 1000) * 1000).toISOString());
  return (
    <Editor
      action="lead.followup"
      blocked={blocked}
      parent={lead}
      label="Save attempt"
      cancel={close}
      done={close}
      input={(form) => ({
        channel: field(form, "channel"),
        outcome: field(form, "outcome"),
        note: field(form, "note") || undefined,
        happenedAt: officeInstant(form, "happenedAt", zone, now),
        nextFollowupAt: officeInstant(form, "next", zone),
      })}
    >
      <h3>Contact attempt</h3>
      <p>Leave next contact empty to clear the current reminder.</p>
      <div className="fields">
        <label className="field">
          Channel
          <input required name="channel" placeholder="Phone or email" />
        </label>
        <label className="field">
          Outcome
          <input required name="outcome" />
        </label>
        <OfficeTime zone={zone} name="happenedAt" initial={now} />
        <OfficeTime name="next" zone={zone} />
      </div>
      <label className="field">
        Note
        <textarea rows={2} name="note" />
      </label>
    </Editor>
  );
}

const searchByteLimit = 200;

export function Convert({ lead, close, blocked }: Props) {
  const { office, open } = useOffice();
  const [q, set] = useState(() => {
    const name = lead.company ?? lead.prospectName;
    const { read } = new TextEncoder().encodeInto(name, new Uint8Array(searchByteLimit));
    return name.slice(0, read);
  });
  const [tooLong, setTooLong] = useState(false);
  const [choice, choose] = useState("");
  const page = usePage();
  const params = { officeId: office.id, q: q || undefined, cursor: page.cursor };
  const { data, notice } = useRead<ClientPage>(["clients", params], (init) =>
    listClients(params, init),
  );
  const active = data?.rows.filter((client) => !client.archived) ?? [];
  return (
    <div className="space-y-3">
      <h3>Convert to quote</h3>
      <p>
        Check for an existing client first. This creates a quote for {lead.service} at{" "}
        {lead.siteAddress}. The quote requires separate authorization before work begins.
      </p>
      <form
        className="line items-end"
        onSubmit={(event) => {
          event.preventDefault();
          const query = field(new FormData(event.currentTarget), "q");
          const exceedsLimit = new TextEncoder().encode(query).length > searchByteLimit;
          setTooLong(exceedsLimit);
          if (exceedsLimit) return;
          set(query);
          page.reset();
          choose("");
        }}
      >
        <label className="field flex-1 basis-40">
          Search clients
          <input type="search" name="q" defaultValue={q} />
        </label>
        <button className="button">Search</button>
      </form>
      {tooLong && <p role="alert">Search clients with at most {searchByteLimit} UTF-8 bytes.</p>}
      {notice}
      {data && page.controls(data.nextCursor)}
      <Editor
        action="lead.convert"
        blocked={
          blocked ??
          (lead.status !== "qualified"
            ? "This lead is no longer qualified. Review its details before converting."
            : undefined)
        }
        parent={lead}
        label="Create quote"
        cancel={close}
        done={(result) => open(result.id)}
        input={(form) => {
          if (
            !data ||
            notice ||
            !choice ||
            (choice !== "new" && !active.some((c) => c.id === choice))
          )
            throw Error("Select an available client or create one.");
          return {
            name: field(form, "name"),
            proposal: field(form, "number") === "proposal",
            ...(choice === "new"
              ? {
                  kind: field(form, "kind"),
                  clientName: field(form, "clientName"),
                  billingAddress: field(form, "billingAddress"),
                }
              : { clientId: choice }),
          };
        }}
      >
        {data && (
          <fieldset className="grid gap-1">
            <legend className="font-semibold">Client</legend>
            {!active.length && <p>No active clients on this page.</p>}
            {active.map((c) => (
              <label className="check" key={c.id}>
                <input
                  type="radio"
                  name="client"
                  checked={choice === c.id}
                  required
                  onChange={() => choose(c.id)}
                />
                {c.name} · {c.billingAddress}
              </label>
            ))}
            <label className="check">
              <input
                type="radio"
                name="client"
                checked={choice === "new"}
                required
                onChange={() => choose("new")}
              />
              Create a new client
            </label>
          </fieldset>
        )}
        {choice === "new" && (
          <div className="fields">
            <label className="field">
              Client type
              <select name="kind" defaultValue={lead.company ? "organization" : "person"}>
                <option value="organization">Organization</option>
                <option value="person">Individual</option>
              </select>
            </label>
            <label className="field">
              Client name
              <input required name="clientName" defaultValue={lead.company ?? lead.prospectName} />
            </label>
            <label className="field">
              Billing address
              <input required name="billingAddress" />
            </label>
          </div>
        )}
        <div className="fields">
          <JobFields />
        </div>
      </Editor>
    </div>
  );
}
