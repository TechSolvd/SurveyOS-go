import type { Submission } from "./shared";
import { age } from "./time";
import { useState, useEffect, useRef, type RefObject, type ReactNode } from "react";
import { useTable } from "@tanstack/react-table";
import {
  getDashboard,
  type Office,
  type Employee,
  type Job,
  type Dashboard,
  type GetDashboardParams,
} from "../api.gen";
import {
  Context,
  duties,
  useOffice,
  useRead,
  usePage,
  useSearchLimit,
  useWrite,
  timestamp,
} from "./shared";
import { Leads, Reminders } from "./Leads";
import { TimeTotals } from "./Effort";
import { Directory } from "./Directory";
import { Support } from "./Support";
import { Project } from "./Project";
import { Agenda, VisitSummary } from "./Agenda";
import { JobArchive } from "./Lifecycle";

type Filters = Omit<GetDashboardParams, "officeId" | "cursor">;
function choices(office: Office) {
  return {
    queue: office.coordinator && office.employee ? ["mine", "office"] : [],
    stage: [
      "quote",
      "research",
      "field",
      "drafting",
      "review",
      "delivered",
      "complete",
      "cancelled",
    ],
    duty: duties,
    due: ["overdue", "today", "upcoming"],
    hold: ["yes", "no"],
  };
}
function initial(office: Office) {
  const route = new URLSearchParams(location.search);
  return Object.fromEntries(
    Object.entries(choices(office)).flatMap(([name, allowed]) => {
      const value = route.get(name);
      return value && allowed.includes(value) ? [[name, value]] : [];
    }),
  );
}

export function Work({
  office,
  employee,
  scope,
  denied,
  pendingRequests,
}: {
  office: Office;
  employee: Employee;
  scope: string;
  denied: ReactNode;
  pendingRequests: Map<string, Submission>;
}) {
  const [restricted, deny] = useState(false);
  const [project, open] = useState("");
  const [view, setView] = useState<
    "Jobs" | "Clients" | "Leads" | "Due" | "Schedule" | "Job archive" | "Support"
  >("Jobs");
  const views = office.coordinator
    ? (["Jobs", "Schedule", "Clients", "Leads", "Job archive", "Support"] as const)
    : (["Jobs", "Schedule", "Support"] as const);
  if (restricted) return denied;
  return (
    <Context.Provider
      value={{ employee, office, scope, pendingRequests, deny: () => deny(true), open }}
    >
      <div className="workspace">
        {!project && (
          <nav aria-label="Workspace" className="line">
            {views.map((name) => (
              <button
                key={name}
                className="button"
                aria-pressed={view === name || (name === "Leads" && view === "Due")}
                onClick={() => setView(name)}
              >
                {name}
              </button>
            ))}
          </nav>
        )}
        {project && <Project id={project} back={() => open("")} />}
        {view === "Schedule" && <Agenda hidden={!!project} />}
        {view === "Job archive" && office.coordinator && !project && <JobArchive />}
        {view === "Support" && !project && <Support />}
        {view === "Clients" && office.coordinator && <Directory hidden={!!project} />}
        {view === "Jobs" && <Home hidden={!!project} due={() => setView("Due")} />}
        {(view === "Leads" || view === "Due") && office.coordinator && (
          <Leads key={view} hidden={!!project} initial={view === "Due" ? "due" : "open"} />
        )}
      </div>
    </Context.Provider>
  );
}

function Home({ hidden, due }: { hidden: boolean; due: () => void }) {
  const { office } = useOffice();
  const [filters, set] = useState<Filters>(() => initial(office));
  const page = usePage();
  const searchLimit = useSearchLimit();
  const lastOpened = useRef("");
  function apply(values: Filters) {
    const route = new URL(location.href);
    for (const name of Object.keys(choices(office))) {
      const value = values[name as keyof Filters];
      if (value) route.searchParams.set(name, String(value));
      else route.searchParams.delete(name);
    }
    history.replaceState(history.state, "", route);
    set(values);
    page.reset();
  }
  if (hidden) return null;
  const options = choices(office);
  return (
    <>
      <form
        className="space-y-3"
        onSubmit={(event) => {
          event.preventDefault();
          const values = Object.fromEntries(new FormData(event.currentTarget));
          if (typeof values.q === "string" && !searchLimit.accepts(values.q.trim())) return;
          apply(
            Object.fromEntries(
              Object.entries(values).flatMap(([k, v]) =>
                typeof v === "string" && v.trim() ? [[k, v.trim()]] : [],
              ),
            ),
          );
        }}
      >
        <div className="line items-end">
          <label className="field flex-1 basis-52">
            Search jobs
            <input
              type="search"
              name="q"
              defaultValue={filters.q}
              placeholder="Job number, name, site or client"
            />
          </label>
          <button className="button primary">Search</button>
          <button
            className="button"
            type="reset"
            onClick={(event) => {
              event.preventDefault();
              const form = event.currentTarget.form!;
              form.querySelectorAll("input, select").forEach((control) => {
                if (control instanceof HTMLInputElement || control instanceof HTMLSelectElement)
                  control.value = control.getAttribute("name") === "queue" ? "mine" : "";
              });
              searchLimit.accepts("");
              apply({});
            }}
          >
            Clear
          </button>
        </div>
        <div className="grid grid-cols-2 gap-3 md:flex">
          {Object.entries(options).map(
            ([name, list]) =>
              list.length > 0 && (
                <label className="field flex-1" key={name}>
                  {name.charAt(0).toUpperCase() + name.slice(1)}
                  <select name={name} defaultValue={filters[name as keyof Filters] ?? ""}>
                    {name !== "queue" && <option value="">All</option>}
                    {list.map((value) => (
                      <option key={value} value={value}>
                        {value.charAt(0).toUpperCase() + value.slice(1)}
                      </option>
                    ))}
                  </select>
                </label>
              ),
          )}
        </div>
      </form>
      {searchLimit.notice}
      <Results filters={filters} page={page} lastOpened={lastOpened} due={due} />
    </>
  );
}

function Results({
  filters,
  page,
  lastOpened,
  due,
}: {
  filters: Filters;
  page: ReturnType<typeof usePage>;
  lastOpened: RefObject<string>;
  due: () => void;
}) {
  const { office, open } = useOffice();
  const params = { officeId: office.id, ...filters, cursor: page.cursor };
  const { data, notice } = useRead<Dashboard>(
    ["dashboard", params],
    (init) => getDashboard(params, init),
    (response) => response.officeId === office.id && response.total >= response.rows.length,
  );
  const write = useWrite((result) => {
    lastOpened.current = result.id;
    open(result.id);
  });
  const list = useRef<HTMLFieldSetElement>(null);
  useEffect(() => {
    if (!data || !lastOpened.current || !list.current) return;
    const buttons = list.current.querySelectorAll<HTMLButtonElement>("button[data-job]");
    const target = Array.from(buttons).find((item) => item.dataset.job === lastOpened.current);
    (target ?? list.current).focus();
    lastOpened.current = "";
  }, [data, lastOpened]);
  if (!data) return notice;
  const view = (id: string) => write.send("project.view", { id, input: {} });
  const filtered = Object.keys(filters).some((key) => key !== "queue");
  return (
    <>
      {notice}
      {office.coordinator &&
        (filters.queue === "office" || !office.employee) &&
        data.dueLeadCount !== undefined && (
          <Reminders count={data.dueLeadCount} items={data.leadReminders ?? []} due={due} />
        )}
      <div className="dashboard-counts">
        {(
          [
            ["Jobs", data.total],
            ["Overdue", data.overdue],
            ["Due now", data.dueNow],
            ["Upcoming", data.upcoming],
            ["On hold", data.heldCount],
            ["Open visits", data.openVisits],
          ] as const
        ).map(
          ([name, count]) =>
            count !== undefined && (
              <div className="metric" key={name}>
                <span>{name}</span>
                <strong>{count}</strong>
              </div>
            ),
        )}
      </div>
      {office.employee && data.personalEffort && (
        <TimeTotals title="My time across office assignments" totals={data.personalEffort} />
      )}
      <p className="text-sm" role="status">
        {filters.queue === "office" || (office.coordinator && !office.employee)
          ? "Office queue"
          : "My assignments"}{" "}
        · Tasks as of {timestamp(data.asOf, office)} ({office.timeZone ?? "America/New_York"})
      </p>
      {write.feedback}
      <fieldset ref={list} tabIndex={-1} disabled={write.locked} className="min-w-0 space-y-4">
        <VisitSummary data={data} view={view} />
        {data.rows.length ? (
          <Jobs rows={data.rows} asOf={data.asOf} view={view} />
        ) : (
          <div className="message" role="status">
            <h2>{filtered ? "No matching jobs" : "No assigned work"}</h2>
            <p>
              {filtered
                ? "Try changing your search or filters."
                : "Jobs and tasks in " + office.name + " will appear here."}
            </p>
          </div>
        )}
        {page.controls(data.nextCursor)}
        {!!data.recent?.length && (
          <section className="space-y-2">
            <h2>Recently viewed</h2>
            <div className="line">
              {data.recent.map((job) => (
                <button
                  className="link"
                  key={job.id}
                  data-job={job.id}
                  onClick={() => view(job.id)}
                >
                  {job.jobNumber} · {job.name}
                </button>
              ))}
            </div>
          </section>
        )}
      </fieldset>
    </>
  );
}

function Jobs({ rows, asOf, view }: { rows: Job[]; asOf: string; view: (id: string) => void }) {
  const { office } = useOffice();
  const table = useTable({
    features: {},
    columns: [
      { accessorKey: "jobNumber" },
      { accessorKey: "siteAddress" },
      { accessorKey: "stage" },
      { accessorKey: "openTasks" },
    ],
    data: rows,
    getRowId: (job) => job.id,
  });
  return (
    <table className="jobs">
      <thead>
        <tr>
          {["Job", "Client & site", "Progress", "Tasks & visits"].map((name) => (
            <th key={name} scope="col">
              {name}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {table.getRowModel().rows.map(({ original: job }) => (
          <tr key={job.id}>
            <td>
              <button className="link" data-job={job.id} onClick={() => view(job.id)}>
                <span>{job.jobNumber}</span>
                <br />
                {job.name}
              </button>
              <p>{job.service}</p>
            </td>
            <td>
              {job.clientName}
              <p>{job.siteAddress}</p>
            </td>
            <td>
              <span className="badge">
                {job.stage}
                {job.held ? " · On hold" : ""}
              </span>
              <p>
                Job age {age(job.createdAt, asOf, office.timeZone)}d · In stage{" "}
                {age(job.stageEnteredAt, asOf, office.timeZone)}d
              </p>
            </td>
            <td>
              {job.openTasks} open {job.openTasks === 1 ? "task" : "tasks"}
              {job.nextDueAt && <p>Next {timestamp(job.nextDueAt, office)}</p>}
              {job.openVisits !== undefined && (
                <p>
                  {job.openVisits} open {job.openVisits === 1 ? "visit" : "visits"}
                </p>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
