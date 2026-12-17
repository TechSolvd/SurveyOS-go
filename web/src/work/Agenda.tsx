import { useState } from "react";
import { listVisits, type Dashboard, type Visit, type VisitPage } from "../api.gen";
import { field, useOffice, usePage, useRead, useWrite } from "./shared";
import { dayBoundary } from "./visitTime";
import { localInput } from "./time";

type OpenProject = (id: string) => void;

export function VisitDetails({ visit, view }: { visit: Visit; view?: OpenProject }) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const display = new Intl.DateTimeFormat("en-US", {
    timeZone: zone,
    month: "short",
    day: "numeric",
    year: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "shortOffset",
  });
  return (
    <div>
      {view ? (
        <button className="link" onClick={() => view(visit.projectId)}>
          {visit.jobNumber} · {visit.title}
        </button>
      ) : (
        <h3>{visit.title}</h3>
      )}
      <p>
        <span className="badge">{visit.status}</span> · {visit.activity}
        {visit.held && " · Project on hold"}
        {!visit.staffIds.length &&
          office.coordinator &&
          visit.status === "planned" &&
          " · Needs crew"}
      </p>
      <p>
        {visit.allDay
          ? "All day · " + localInput(visit.startsAt, zone).slice(0, 10)
          : display.format(new Date(visit.startsAt)) +
            " – " +
            display.format(new Date(visit.endsAt))}
      </p>
      {visit.location && <p>{visit.location}</p>}
      {office.coordinator && visit.notes && <p>Private notes · {visit.notes}</p>}
    </div>
  );
}

export function VisitSummary({ data, view }: { data: Dashboard; view: OpenProject }) {
  const { ongoingVisits, nextVisit } = data;
  if (!ongoingVisits?.length && !nextVisit) return null;
  return (
    <section className="agenda-summary" aria-label="Visit highlights">
      {!!ongoingVisits?.length && (
        <div className="record">
          <h2>Ongoing visits</h2>
          {ongoingVisits.map((visit) => (
            <VisitDetails key={visit.id} visit={visit} view={view} />
          ))}
        </div>
      )}
      {nextVisit && (
        <div className="record">
          <h2>Next visit</h2>
          <VisitDetails visit={nextVisit} view={view} />
        </div>
      )}
    </section>
  );
}

type Filters = {
  queue: "mine" | "office" | "unstaffed";
  first: string;
  last: string;
};

export function Agenda({ hidden }: { hidden: boolean }) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const [filters, setFilters] = useState<Filters>({
    queue: office.coordinator && !office.employee ? "office" : "mine",
    first: "",
    last: "",
  });
  const [error, setError] = useState("");
  const page = usePage();
  if (hidden) return null;
  return (
    <>
      <h2>Visit schedule</h2>
      <p>Times in {zone}. Include any visit that overlaps these dates.</p>
      <form
        className="agenda-filter"
        onSubmit={(event) => {
          event.preventDefault();
          const form = new FormData(event.currentTarget);
          const first = field(form, "first");
          const last = field(form, "last");
          const queue = field(form, "queue");
          try {
            if (first) dayBoundary(first, zone);
            if (last) dayBoundary(last, zone, true);
            if (first && last && first > last)
              throw Error("The last day must be on or after the first day.");
            setFilters({
              first,
              last,
              queue: queue === "office" || queue === "unstaffed" ? queue : "mine",
            });
            setError("");
            page.reset();
          } catch (e) {
            setError(e instanceof Error ? e.message : "Review the date range.");
          }
        }}
      >
        {office.coordinator && (
          <label className="field">
            Visits
            <select name="queue" defaultValue={filters.queue}>
              {office.employee && <option value="mine">My visits</option>}
              <option value="office">Whole office</option>
              <option value="unstaffed">Needs crew</option>
            </select>
          </label>
        )}
        <label className="field">
          First day
          <input name="first" type="date" defaultValue={filters.first} />
        </label>
        <label className="field">
          Last day
          <input name="last" type="date" defaultValue={filters.last} />
        </label>
        <button className="button primary">Filter visits</button>
      </form>
      {error && (
        <p role="alert" className="notice">
          {error}
        </p>
      )}
      <VisitList filters={filters} page={page} />
    </>
  );
}

function VisitList({ filters, page }: { filters: Filters; page: ReturnType<typeof usePage> }) {
  const { office, open } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const params = {
    officeId: office.id,
    queue: filters.queue,
    from: filters.first ? dayBoundary(filters.first, zone) : undefined,
    until: filters.last ? dayBoundary(filters.last, zone, true) : undefined,
    cursor: page.cursor,
  };
  const { data, notice } = useRead<VisitPage>(["visits", params], (init) =>
    listVisits(params, init),
  );
  const { send, locked, feedback } = useWrite((result) => open(result.id));
  const view = (id: string) => send("project.view", { id, input: {} });
  return (
    <>
      {notice}
      {feedback}
      {data && (
        <fieldset disabled={locked} className="agenda-list">
          <legend>Visits · {data.total}</legend>
          {!data.rows.length && <p>No visits for this selection.</p>}
          {data.rows.map((visit) => (
            <article key={visit.id} className="record">
              <VisitDetails visit={visit} view={view} />
            </article>
          ))}
          {page.controls(data.nextCursor)}
        </fieldset>
      )}
    </>
  );
}
