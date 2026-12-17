import { useState } from "react";
import { getDashboard, type Dashboard, type Job } from "../api.gen";
import { Editor, field, timestamp, useOffice, usePage, useSearchLimit, useRead } from "./shared";

const actions = {
  hold: {
    label: "Hold project",
    explanation:
      "Pause work at the current stage. Review scheduled visits for cancellation or rescheduling.",
  },
  resume: {
    label: "Resume project",
    explanation: "Continue at the same stage. Check the crew schedule before restarting work.",
  },
  archive: {
    label: "Archive project",
    explanation:
      "Remove the project from queues and recent jobs. Close open tasks and visits, resolve invoice drafts and settle outstanding balances first.",
  },
  restore: {
    label: "Restore project",
    explanation:
      "Return the project to search results. Its terminal stage and access restrictions stay in place.",
  },
};

type Action = keyof typeof actions;

function LifecycleAction({
  job,
  action,
  archived,
}: {
  job: Job;
  action: Action;
  archived?: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const { label, explanation } = actions[action];
  const reason =
    action === "hold" ? "Hold reason" : action === "restore" ? "Restore reason" : undefined;
  if (!editing)
    return (
      <button className="button" onClick={() => setEditing(true)}>
        {label}
      </button>
    );
  return (
    <Editor
      parent={job}
      action={"project." + action}
      label={"Confirm " + action}
      blocked={
        action === "archive" && (job.openTasks > 0 || (job.openVisits ?? 0) > 0)
          ? "Complete or cancel all open tasks and visits first."
          : undefined
      }
      input={(form) => {
        if (!reason) return {};
        const text = field(form, "reason");
        if (!text) throw Error("Enter a reason.");
        return { reason: text };
      }}
      cancel={() => setEditing(false)}
      done={() => {
        setEditing(false);
        if (action === "archive") archived?.();
      }}
    >
      <h3>{label}</h3>
      <p>{explanation}</p>
      {reason && (
        <label className="field">
          {reason}
          <textarea required name="reason" />
        </label>
      )}
    </Editor>
  );
}

export function Lifecycle({ job, back }: { job: Job; back: () => void }) {
  const action = job.held
    ? "resume"
    : job.stage === "complete" || job.stage === "cancelled"
      ? "archive"
      : "hold";
  return (
    <section aria-label="Project lifecycle" className="space-y-2">
      {job.held && job.holdReason && <p>Hold reason · {job.holdReason}</p>}
      <LifecycleAction key={action} action={action} job={job} archived={back} />
    </section>
  );
}

export function JobArchive() {
  const { office } = useOffice();
  const [search, setSearch] = useState("");
  const page = usePage();
  const searchLimit = useSearchLimit();
  const params = {
    officeId: office.id,
    queue: "archive",
    q: search || undefined,
    cursor: page.cursor,
  };
  const { data, notice } = useRead<Dashboard>(
    ["dashboard", params],
    (init) => getDashboard(params, init),
    (result) =>
      result.officeId === office.id &&
      result.rows.every(
        (job) => !!job.archivedAt && (job.stage === "complete" || job.stage === "cancelled"),
      ),
  );
  return (
    <section aria-label="Archived jobs" className="space-y-4">
      <h2>Archived jobs</h2>
      <form
        className="line items-end"
        onSubmit={(event) => {
          event.preventDefault();
          const query = field(new FormData(event.currentTarget), "q");
          if (!searchLimit.accepts(query)) return;
          setSearch(query);
          page.reset();
        }}
      >
        <label className="field flex-1 basis-52">
          Search archived jobs
          <input
            name="q"
            type="search"
            placeholder="Job or proposal number, name, site or client"
          />
        </label>
        <button className="button primary">Search archive</button>
      </form>
      {searchLimit.notice}
      {notice}
      {data && (
        <>
          <p role="status">
            {data.total
              ? data.total + " archived " + (data.total === 1 ? "job" : "jobs")
              : search
                ? "No matching archived jobs"
                : "No archived jobs"}
          </p>
          {data.rows.map((job) => (
            <article className="record" key={job.id}>
              <h3>
                {job.jobNumber} · {job.name}
              </h3>
              <p>
                {job.clientName} · {job.siteAddress}
              </p>
              <p>
                <span className="badge">{job.stage}</span>
                {job.archivedAt && " · Archived " + timestamp(job.archivedAt, office)}
              </p>
              <LifecycleAction job={job} action="restore" />
            </article>
          ))}
          {page.controls(data.nextCursor)}
        </>
      )}
    </section>
  );
}
