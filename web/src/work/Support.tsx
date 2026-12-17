import { useId, useState } from "react";
import {
  getProject,
  listIssues,
  listWorkers,
  type Issue,
  type IssuePage,
  type ProjectDetail,
  type Worker,
} from "../api.gen";
import { Editor, field, timestamp, useOffice, usePage, useRead, useWrite } from "./shared";
import { Training, modules } from "./Training";

const kinds = new Map([
  ["bug", "Bug"],
  ["data", "Data issue"],
  ["question", "Workflow question"],
  ["feature", "Feature request"],
]);
const priority = ["low", "normal", "high", "urgent"];
const clean = "Leave out client details, file contents, URLs, credentials and session data.";

function Report({
  project,
  close,
  done,
}: {
  project?: ProjectDetail;
  close: () => void;
  done: () => void;
}) {
  const list = useId();
  const [module, setModule] = useState("");
  return (
    <Editor
      action="issue.create"
      label="Submit report"
      done={done}
      cancel={close}
      input={(form) => ({
        kind: field(form, "kind"),
        module: field(form, "module"),
        priority: field(form, "priority"),
        title: field(form, "title"),
        description: field(form, "description"),
        reproduction: field(form, "reproduction") || undefined,
        expected: field(form, "expected") || undefined,
        actual: field(form, "actual") || undefined,
        projectId: form.has("linkJob") ? project?.job.id : undefined,
      })}
    >
      <h3>New report</h3>
      <p>{clean} No browser details are included automatically.</p>
      <div className="fields">
        <label className="field">
          Report type
          <select name="kind" required>
            {Array.from(kinds, ([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          Priority
          <select name="priority" defaultValue="normal">
            {priority.map((p) => (
              <option key={p} value={p}>
                {p.charAt(0).toUpperCase() + p.slice(1)}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          Module
          <input
            name="module"
            list={list}
            required
            value={module}
            onChange={(e) => setModule(e.target.value)}
          />
          <datalist id={list}>
            {modules.map((name) => (
              <option key={name} value={name} />
            ))}
          </datalist>
        </label>
        <label className="field">
          Report title
          <input name="title" required />
        </label>
      </div>
      {module && <Training module={module} project={project} />}
      {project ? (
        <label className="check">
          <input type="checkbox" name="linkJob" />
          Link this report to job {project.job.jobNumber}
        </label>
      ) : (
        <p>To link a report to a job, open Support on that job.</p>
      )}
      <label className="field">
        Description
        <textarea required name="description" />
      </label>
      <label className="field">
        Steps to reproduce (optional)
        <textarea name="reproduction" />
      </label>
      <div className="fields">
        <label className="field">
          Expected result (optional)
          <textarea name="expected" />
        </label>
        <label className="field">
          Actual result (optional)
          <textarea name="actual" />
        </label>
      </div>
    </Editor>
  );
}

function Assignment({
  issue,
  project,
  close,
}: {
  issue: Issue;
  project?: ProjectDetail;
  close: () => void;
}) {
  const { office } = useOffice();
  const { data, notice } = useRead<Worker[]>(["workers"], (init) =>
    listWorkers({ officeId: office.id }, init),
  );
  const eligible = data?.filter((worker) =>
    issue.archivedStaffIds
      ? issue.archivedStaffIds.includes(worker.staffId)
      : !project || project.assignments.some((a) => a.staffId === worker.staffId),
  );
  return (
    <>
      {notice}
      {eligible?.length ? (
        <Editor
          action="issue.assign"
          label="Save owner"
          parent={issue}
          done={close}
          cancel={close}
          input={(form) => ({ assigneeId: field(form, "assigneeId") })}
        >
          <label className="field">
            Report owner
            <select name="assigneeId" required defaultValue="">
              <option value="" disabled>
                Choose an eligible employee
              </option>
              {eligible.map((w) => (
                <option key={w.staffId} value={w.staffId} disabled={issue.assigneeId === w.staffId}>
                  {w.displayName}
                </option>
              ))}
            </select>
          </label>
        </Editor>
      ) : (
        <>
          {eligible && <p>No eligible employees available.</p>}
          <button className="button" onClick={close}>
            Cancel
          </button>
        </>
      )}
    </>
  );
}

function LinkedAssignment({
  issue,
  projectId,
  close,
}: {
  issue: Issue;
  projectId: string;
  close: () => void;
}) {
  const { office } = useOffice();
  const { data, notice } = useRead<ProjectDetail>(
    ["project", projectId],
    (init) => getProject(projectId, { officeId: office.id }, init),
    (value) => value.job.id === projectId,
  );
  return (
    <>
      {notice}
      {data ? (
        <Assignment issue={issue} project={data} close={close} />
      ) : (
        <button className="button" onClick={close}>
          Cancel
        </button>
      )}
    </>
  );
}

function Triage({ issue }: { issue: Issue }) {
  const [mode, setMode] = useState<"assign" | "resolve">();
  const close = () => setMode(undefined);
  const { send, feedback, locked } = useWrite(close);
  function advance(status: string) {
    send("issue.status", { id: issue.id, input: { status } }, issue.version);
  }
  if (issue.status === "closed") return null;
  if (mode === "assign")
    return issue.projectId && !issue.archivedStaffIds ? (
      <LinkedAssignment issue={issue} projectId={issue.projectId} close={close} />
    ) : (
      <Assignment issue={issue} close={close} />
    );
  if (mode === "resolve" && issue.status === "in_progress")
    return (
      <Editor
        action="issue.status"
        parent={issue}
        label="Save resolution"
        done={close}
        cancel={close}
        input={(form) => ({ status: "resolved", resolution: field(form, "resolution") })}
      >
        <p>{clean}</p>
        <label className="field">
          Resolution explanation
          <textarea name="resolution" required />
        </label>
      </Editor>
    );
  return (
    <>
      <fieldset className="line" disabled={locked}>
        <button className="button" onClick={() => setMode("assign")}>
          {issue.assigneeId ? "Change owner" : "Assign owner"}
        </button>
        {issue.status === "open" && issue.assigneeId && (
          <button className="button" onClick={() => advance("in_progress")}>
            Start work
          </button>
        )}
        {issue.status === "in_progress" && (
          <button className="button" onClick={() => setMode("resolve")}>
            Resolve report
          </button>
        )}
        {issue.status === "resolved" && (
          <button className="button" onClick={() => advance("closed")}>
            Close report
          </button>
        )}
      </fieldset>
      {feedback}
    </>
  );
}

function ReportCard({ issue, project }: { issue: Issue; project?: ProjectDetail }) {
  const { office, employee, open } = useOffice();
  const view = useWrite((result) => open(result.id));
  const projectId = issue.projectId;
  const owner = (id?: string) =>
    id
      ? id === employee.staffId
        ? "You"
        : id === issue.assigneeId
          ? issue.assigneeName
          : "Previous owner"
      : "Unassigned";
  return (
    <li className="record">
      <div className="line">
        <span className="badge">{issue.status.replace("_", " ")}</span>
        <span className="badge">{issue.priority} priority</span>
        <span>
          {issue.module} · {kinds.get(issue.kind)}
        </span>
      </div>
      <h3>{issue.title}</h3>
      <p>
        Reported by {issue.reportedBy === employee.staffId ? "You" : issue.reporterName} ·{" "}
        {timestamp(issue.reportedAt, office)}
      </p>
      <p>Owner · {owner(issue.assigneeId)}</p>
      {issue.archivedStaffIds && <p>Archived job {issue.jobNumber}</p>}
      {projectId && !project && !issue.archivedStaffIds && (
        <button
          className="link"
          disabled={view.locked}
          onClick={() => view.send("project.view", { id: projectId, input: {} })}
        >
          Open linked job {issue.jobNumber}
        </button>
      )}
      {view.feedback}
      <p>{issue.description}</p>
      {issue.reproduction && <p>Reproduction · {issue.reproduction}</p>}
      {issue.expected && <p>Expected · {issue.expected}</p>}
      {issue.actual && <p>Actual · {issue.actual}</p>}
      {issue.resolution && <p>Resolution · {issue.resolution}</p>}
      <Training module={issue.module} project={project} />
      <details className="training">
        <summary>Report history ({issue.history.length})</summary>
        <ol>
          {issue.history.map((change) => (
            <li key={change.version}>
              {timestamp(change.changedAt, office)} · {change.status.replace("_", " ")} ·{" "}
              {owner(change.assigneeId)}
              {change.resolution && <p>{change.resolution}</p>}
            </li>
          ))}
        </ol>
      </details>
      {office.coordinator && <Triage issue={issue} />}
    </li>
  );
}

export function Support({ project }: { project?: ProjectDetail }) {
  const { office } = useOffice();
  const [adding, setAdding] = useState(false);
  const [saved, setSaved] = useState(false);
  const [queue, setQueue] = useState<"active" | "all" | "closed">("all");
  const page = usePage();
  const params = { officeId: office.id, projectId: project?.job.id, queue, cursor: page.cursor };
  const { data, notice } = useRead<IssuePage>(["issues", params], (init) =>
    listIssues(params, init),
  );
  function submitted() {
    setSaved(true);
    page.reset();
    setQueue("all");
    setAdding(false);
  }
  return (
    <section className="support">
      <h2>
        {office.coordinator ? "Office reports" : "My reports"}
        {project ? " for this job" : ""}
      </h2>
      <Training project={project} />
      {adding ? (
        <Report project={project} done={submitted} close={() => setAdding(false)} />
      ) : (
        <button
          className="button primary"
          onClick={() => {
            setAdding(true);
            setSaved(false);
          }}
        >
          Report an issue
        </button>
      )}
      {saved && <p role="status">Report submitted. Find all your reports in Support.</p>}
      <div className="line">
        {(["all", "active", "closed"] as const).map((key) => (
          <button
            className="button"
            key={key}
            aria-pressed={queue === key}
            onClick={() => {
              page.reset();
              setQueue(key);
            }}
          >
            {key === "all" ? "All reports" : key === "active" ? "Active" : "Resolved and closed"}
          </button>
        ))}
      </div>
      {notice}
      {data && (
        <>
          <p role="status">
            {data.activeCount} active · {data.total} matching reports
          </p>
          {data.rows.length ? (
            <ul className="support">
              {data.rows.map((issue) => (
                <ReportCard key={issue.id} issue={issue} project={project} />
              ))}
            </ul>
          ) : (
            <p>No matching reports.</p>
          )}
          {page.controls(data.nextCursor)}
        </>
      )}
    </section>
  );
}

export function ProjectSupport({ project }: { project: ProjectDetail }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <section>
      <button className="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        Project support
      </button>
      {expanded && <Support project={project} />}
    </section>
  );
}
