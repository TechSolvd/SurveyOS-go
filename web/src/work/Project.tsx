import { useState, useRef, useEffect } from "react";
import {
  getProject,
  listWorkers,
  type Worker,
  type Job,
  type ProjectDetail,
  type WorkTask,
  type Assigned,
} from "../api.gen";
import { Editor, duties, field, timestamp, useRead, useOffice, useWrite } from "./shared";
import { ProposalPanel, TermsFields, readTerms } from "./Proposals";
import { ProjectVisits } from "./ProjectVisits";
import { ProjectEffort } from "./Effort";
import { Production } from "./Production";
import { StageChange } from "./StageChange";
import { Lifecycle } from "./Lifecycle";
import { ProjectSupport } from "./Support";
import { Documents } from "../documents/Documents";
import { dueInstant, localInput } from "./time";

function assignments(data: FormData) {
  return data.getAll("assignment").map((entry) => {
    if (typeof entry !== "string") throw Error("Invalid assignment");
    const [staffId, duty] = entry.split("/");
    if (!staffId || !duty) throw Error("Invalid assignment");
    return { staffId, duty };
  });
}

function DutyPicker({ workers, selected = [] }: { workers: Worker[]; selected?: Assigned[] }) {
  return (
    <fieldset className="space-y-3">
      <legend className="mb-2 font-semibold">Project duties</legend>
      {!workers.length && <p>No eligible employees in this office.</p>}
      {workers.map((worker) => (
        <fieldset key={worker.staffId}>
          <legend>{worker.displayName}</legend>
          <div className="line">
            {duties.map((duty) => (
              <label key={duty} className="check">
                <input
                  type="checkbox"
                  name="assignment"
                  value={worker.staffId + "/" + duty}
                  defaultChecked={selected.some(
                    (a) => a.staffId === worker.staffId && a.duty === duty,
                  )}
                />
                {duty}
              </label>
            ))}
          </div>
        </fieldset>
      ))}
    </fieldset>
  );
}

function optionalNumber(data: FormData, name: string) {
  const value = field(data, name);
  return value ? Number(value) : undefined;
}

export function Setup({
  clientId,
  project,
  cancel,
}: {
  clientId?: string;
  project?: ProjectDetail;
  cancel: () => void;
}) {
  const { office, open } = useOffice();
  const [proposal, setProposal] = useState(false);
  const [initial, setInitial] = useState(false);
  const { data, notice } = useRead<Worker[]>(["workers"], (init) =>
    listWorkers({ officeId: office.id }, init),
  );
  if (!data)
    return (
      <>
        {notice}
        <button className="button" onClick={cancel}>
          Cancel
        </button>
      </>
    );
  return project ? (
    <Editor
      parent={project.job}
      action="project.assign"
      label="Save duties"
      input={(data) => ({ assignments: assignments(data) })}
      done={cancel}
      cancel={cancel}
    >
      <p>Removing someone's last duty removes project access and unassigns their open tasks.</p>
      <DutyPicker workers={data} selected={project.assignments} />
    </Editor>
  ) : (
    <Editor
      action="project.create"
      label="Create project"
      cancel={cancel}
      done={(result) => open(result.id)}
      input={(form) => ({
        clientId,
        name: field(form, "name"),
        service: field(form, "service"),
        siteAddress: field(form, "siteAddress"),
        proposal,
        terms: proposal && initial ? readTerms(form) : undefined,
        county: field(form, "county") || undefined,
        targetDate: field(form, "targetDate") || undefined,
        estimatedFieldMinutes: optionalNumber(form, "minutes"),
        estimatedPoints: optionalNumber(form, "points"),
        assignments: assignments(form),
      })}
    >
      <h3>New project</h3>
      <p>Direct jobs start in research immediately. Proposed work starts in quote.</p>
      <div className="fields">
        <JobFields onChange={setProposal} />
        <label className="field">
          Service
          <input required name="service" />
        </label>
        <label className="field">
          Site address
          <input required name="siteAddress" />
        </label>
        <label className="field">
          County (optional)
          <input name="county" />
        </label>
        <label className="field">
          Target date (optional)
          <input name="targetDate" type="date" />
        </label>
        <label className="field">
          Estimated field minutes (optional)
          <input type="number" min="0" name="minutes" />
        </label>
        <label className="field">
          Estimated points (optional)
          <input type="number" min="0" name="points" />
        </label>
      </div>
      {proposal && (
        <>
          <label className="check">
            <input
              type="checkbox"
              checked={initial}
              onChange={(event) => setInitial(event.target.checked)}
            />
            Include initial proposal draft
          </label>
          {initial && <TermsFields />}
        </>
      )}
      <DutyPicker workers={data} />
    </Editor>
  );
}

function TaskEditor({
  project,
  task,
  close,
}: {
  project: ProjectDetail;
  task?: WorkTask;
  close: () => void;
}) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const workers = new Map(project.assignments.map((a) => [a.staffId, a.displayName]));
  return (
    <Editor
      parent={project.job}
      childId={task?.id}
      action={task ? "task.edit" : "task.create"}
      label={task ? "Save task" : "Create task"}
      cancel={close}
      done={close}
      input={(data) => ({
        title: field(data, "title"),
        assigneeId: field(data, "assigneeId") || undefined,
        dueAt: dueInstant(field(data, "dueAt"), zone, task?.dueAt),
      })}
    >
      <label className="field">
        Task title
        <input name="title" required defaultValue={task?.title} />
      </label>
      <div className="fields">
        <label className="field">
          Assigned employee
          <select name="assigneeId" defaultValue={task?.assigneeId ?? ""}>
            <option value="">Unassigned</option>
            {Array.from(workers, ([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          Due (optional, {zone})
          <input
            type="datetime-local"
            step={1}
            name="dueAt"
            defaultValue={task?.dueAt && localInput(task.dueAt, zone)}
          />
        </label>
      </div>
    </Editor>
  );
}

function TaskRow({ task, project }: { task: WorkTask; project: ProjectDetail }) {
  const { office, employee } = useOffice();
  const [editing, edit] = useState(false);
  const { send, locked, feedback } = useWrite(() => edit(false));
  const name = project.assignments.find((a) => a.staffId === task.assigneeId)?.displayName;
  const own = !!employee.staffId && task.assigneeId === employee.staffId;
  const active = task.status === "open" || task.status === "in_progress";
  const canWork = editable(project.job);
  const canCancel = office.coordinator && ongoing(project.job);
  const change = (status: string) =>
    send(
      "task.status",
      { id: project.job.id, childId: task.id, input: { status } },
      project.job.version,
    );
  return (
    <li className="record">
      <div>
        <h3>{task.title}</h3>
        <p>
          {task.status.replace("_", " ")} ·{" "}
          {own ? "You" : (name ?? (task.assigneeId ? "Previous assignee" : "Unassigned"))} ·{" "}
          {task.dueAt ? timestamp(task.dueAt, office) : "No deadline"}
        </p>
      </div>
      {active &&
        (canCancel || (canWork && own)) &&
        (canWork && editing ? (
          <TaskEditor task={task} project={project} close={() => edit(false)} />
        ) : (
          <fieldset disabled={locked} className="line">
            {canWork && office.coordinator && (
              <button className="button" onClick={() => edit(true)}>
                Edit task
              </button>
            )}
            {canWork && office.coordinator && task.status === "open" && (
              <button className="button" onClick={() => change("in_progress")}>
                Start
              </button>
            )}
            {canWork && (office.coordinator || own) && (
              <button className="button" onClick={() => change("done")}>
                Complete
              </button>
            )}
            {canCancel && (
              <button
                className="link"
                onClick={() => {
                  if (confirm("Cancel this task?")) change("cancelled");
                }}
              >
                Cancel task
              </button>
            )}
          </fieldset>
        ))}
      {feedback}
    </li>
  );
}

function ongoing(job: Job) {
  return !job.archivedAt && job.stage !== "complete" && job.stage !== "cancelled";
}

function editable(job: Job) {
  return !job.held && ongoing(job);
}

function Summary({ job }: { job: Job }) {
  const { office } = useOffice();
  return (
    <header className="space-y-3">
      <p className="eyebrow">
        {job.jobNumber} · {job.stage}
        {job.held ? " · On hold" : ""}
      </p>
      <h2>{job.name}</h2>
      <p>
        {job.clientName} · {job.service}
        <br />
        {job.siteAddress}
        {job.county && " · " + job.county}
      </p>
      <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
        {(
          [
            ["Target", job.targetDate],
            ["Estimated field minutes", job.estimatedFieldMinutes],
            ["Estimated points", job.estimatedPoints],
            ["Next task due", job.nextDueAt && timestamp(job.nextDueAt, office)],
          ] as const
        ).map(([key, value]) => (
          <div className="metric" key={key}>
            <dt>{key}</dt>
            <dd>{value ?? "—"}</dd>
          </div>
        ))}
      </dl>
    </header>
  );
}

export function Project({ id, back }: { id: string; back: () => void }) {
  const { office, employee, scope } = useOffice();
  const { data, notice } = useRead<ProjectDetail>(
    ["project", id],
    (init) => getProject(id, { officeId: office.id }, init),
    (value) => value.job.id === id,
  );
  const [editor, set] = useState("");
  const backButton = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    backButton.current?.focus();
  }, []);
  return (
    <>
      <button ref={backButton} className="link" onClick={back}>
        ← Back to results
      </button>
      {notice}
      {data && (
        <>
          <Summary job={data.job} />
          {office.coordinator && (
            <>
              <Lifecycle job={data.job} back={back} />
              <ProposalPanel project={data} />
              <StageChange key={data.job.held ? "held" : "active"} job={data.job} />
            </>
          )}
          <ProjectVisits project={data} />
          <Documents
            workClosed={!editable(data.job)}
            versionCount={data.documentVersionCount}
            office={office}
            employee={employee}
            scope={scope}
            projectId={id}
          />
          <section className="space-y-3">
            <h2>Assignments</h2>
            <p>
              {data.assignments.map((a) => a.displayName + " · " + a.duty).join(", ") ||
                "Unassigned"}
            </p>
            {office.coordinator &&
              editable(data.job) &&
              (editor === "assign" ? (
                <Setup project={data} cancel={() => set("")} />
              ) : (
                <button className="button" onClick={() => set("assign")}>
                  Edit duties
                </button>
              ))}
          </section>
          <section className="space-y-3">
            <h2>Tasks · {data.job.openTasks} open</h2>
            <p>Times in {office.timeZone ?? "America/New_York"}</p>
            {office.coordinator &&
              editable(data.job) &&
              (editor === "task" ? (
                <TaskEditor project={data} close={() => set("")} />
              ) : (
                <button className="button primary" onClick={() => set("task")}>
                  Add task
                </button>
              ))}
            {!data.tasks.length ? (
              <p>No tasks to show.</p>
            ) : (
              <ul className="space-y-2">
                {data.tasks.map((task) => (
                  <TaskRow key={task.id} project={data} task={task} />
                ))}
              </ul>
            )}
          </section>
          <ProjectEffort project={data} editable={editable(data.job)} />
          <Production project={data} />
          <section>
            <h2>Stage history</h2>
            {data.history.map((event) => (
              <p key={event.occurredAt}>
                {event.stage} · {timestamp(event.occurredAt, office)}
              </p>
            ))}
          </section>
          <ProjectSupport project={data} />
        </>
      )}
    </>
  );
}

export function JobFields({ onChange }: { onChange?: (proposal: boolean) => void }) {
  return (
    <>
      <label className="field">
        Number format
        <select
          name="number"
          required
          defaultValue=""
          onChange={(event) => onChange?.(event.target.value === "proposal")}
        >
          <option value="" disabled>
            Choose a type
          </option>
          <option value="proposal">Proposed work · P-YY####</option>
          <option value="direct">Direct project · YY####</option>
        </select>
      </label>
      <label className="field">
        Job name
        <input required name="name" />
      </label>
    </>
  );
}
