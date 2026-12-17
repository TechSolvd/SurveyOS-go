import { useState } from "react";
import type { EffortTotals, Job, ProjectDetail, TimeEntry } from "../api.gen";
import { Editor, field, timestamp, useOffice } from "./shared";
import { OfficeTime, officeInstant } from "./OfficeTime";

const activities = [
  "field",
  "travel",
  "research",
  "drafting",
  "review",
  "administration",
  "client_contact",
  "rework",
  "other",
] as const;
const activityName = (activity: string) =>
  activity.charAt(0).toUpperCase() + activity.slice(1).replace("_", " ");

export function TimeTotals({ title, totals }: { title: string; totals: EffortTotals }) {
  return (
    <section className="effort">
      <h3>{title}</h3>
      <dl>
        {(
          [
            ["Worked", totals.workedMinutes],
            ["Billable", totals.billableMinutes],
            ["Field", totals.fieldMinutes],
            ["Billable field", totals.billableFieldMinutes],
            ["Travel", totals.travelMinutes],
          ] as const
        ).map(([label, minutes]) => (
          <div key={label} className="metric">
            <dt>{label}</dt>
            <dd>{minutes} min</dd>
          </div>
        ))}
      </dl>
      {totals.workedMinutes > 0 && (
        <details>
          <summary>Hours by activity</summary>
          <ul>
            {Object.entries(totals.byActivity).map(([activity, minutes]) => (
              <li key={activity}>
                {activityName(activity)} · {(minutes / 60).toFixed(2)} h ({minutes} min)
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}

function comparison(actual?: number, estimate?: number) {
  const ratio =
    actual !== undefined && estimate
      ? ((actual * 100) / estimate).toLocaleString("en-US", { maximumFractionDigits: 1 }) + "%"
      : "Ratio unavailable";
  return `${actual ?? "—"} of ${estimate ?? "—"} · ${ratio}`;
}

function FieldProgress({
  job,
  editable,
  fieldMinutes,
}: {
  job: Job;
  editable: boolean;
  fieldMinutes?: number;
}) {
  const { office } = useOffice();
  const [editing, setEditing] = useState(false);
  const close = () => setEditing(false);
  return (
    <section className="record">
      <h3>Field progress</h3>
      <p>Collected points · {comparison(job.collectedPoints, job.estimatedPoints)}</p>
      {fieldMinutes !== undefined && (
        <p>
          {office.coordinator ? "Field minutes" : "My field minutes"} ·{" "}
          {comparison(fieldMinutes, job.estimatedFieldMinutes)}
        </p>
      )}
      {office.coordinator &&
        editable &&
        (editing ? (
          <Editor
            action="project.points"
            parent={job}
            label="Save point count"
            done={close}
            cancel={close}
            input={(data) => ({ collectedPoints: Number(field(data, "collectedPoints")) })}
          >
            <label className="field">
              Total collected points
              <input
                required
                type="number"
                name="collectedPoints"
                min="0"
                max="2147483647"
                step="1"
                defaultValue={job.collectedPoints}
              />
            </label>
          </Editor>
        ) : (
          <button className="button" onClick={() => setEditing(true)}>
            Update points
          </button>
        ))}
    </section>
  );
}

function TimeEditor({
  job,
  entry,
  close,
  voidOnly = false,
}: {
  job: Job;
  entry?: TimeEntry;
  close: () => void;
  voidOnly?: boolean;
}) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const [manual, setManual] = useState(!entry);
  return (
    <Editor
      parent={job}
      childId={entry?.id}
      cancel={close}
      done={close}
      action={voidOnly ? "time.void" : entry ? "time.correct" : "time.create"}
      label={voidOnly ? "Confirm void" : entry ? "Save correction" : "Save time"}
      input={(data) => {
        const reason = entry ? field(data, "reason") : undefined;
        if (entry && !reason) throw Error("Enter a reason for this change.");
        if (voidOnly) return { reason };
        const activity = activities.find((value) => value === field(data, "activity"));
        const startedAt = officeInstant(data, "startedAt", zone, entry?.startedAt);
        const endedAt = manual ? undefined : officeInstant(data, "endedAt", zone, entry?.endedAt);
        const minutes = manual ? Number(field(data, "minutes")) : undefined;
        if (!startedAt || (!manual && !endedAt)) throw Error("Enter the work interval.");
        const start = Date.parse(startedAt);
        const end = endedAt ? Date.parse(endedAt) : start + (minutes ?? 0) * 60000;
        if (start % 60000 || end % 60000 || end <= start)
          throw Error("Use whole minutes and finish after the start.");
        if (end > Date.now()) throw Error("Only record work that has already finished.");
        return {
          activity,
          startedAt,
          endedAt,
          minutes,
          billable: data.has("billable"),
          note: field(data, "note") || undefined,
          reason,
        };
      }}
    >
      {!voidOnly && (
        <>
          <label className="field">
            Activity
            <select name="activity" defaultValue={entry?.activity ?? ""} required>
              <option value="" disabled>
                Select activity
              </option>
              {activities.map((activity) => (
                <option key={activity} value={activity}>
                  {activityName(activity)}
                </option>
              ))}
            </select>
          </label>
          <div className="fields">
            <OfficeTime zone={zone} name="startedAt" initial={entry?.startedAt} />
            <label className="field">
              Duration method
              <select
                value={manual ? "minutes" : "end"}
                onChange={(event) => setManual(event.target.value === "minutes")}
              >
                <option value="minutes">Whole minutes</option>
                <option value="end">Finish time</option>
              </select>
            </label>
            {manual ? (
              <label className="field">
                Minutes worked
                <input
                  name="minutes"
                  type="number"
                  step="1"
                  min="1"
                  max="2147483647"
                  required
                  defaultValue={entry?.minutes}
                />
              </label>
            ) : (
              <OfficeTime zone={zone} name="endedAt" initial={entry?.endedAt} />
            )}
            <label className="check">
              <input name="billable" type="checkbox" defaultChecked={entry?.billable} />
              Billable
            </label>
          </div>
          <label className="field">
            Note (optional)
            <textarea name="note" defaultValue={entry?.note} />
          </label>
        </>
      )}
      {entry && (
        <>
          <p>
            {voidOnly
              ? "Remove this entry from totals and keep its history."
              : "The original will stay in history and only the replacement will count."}
          </p>
          <label className="field">
            Reason for change
            <textarea required name="reason" />
          </label>
        </>
      )}
    </Editor>
  );
}

function Entry({ entry, job, editable }: { entry: TimeEntry; job: Job; editable: boolean }) {
  const { office } = useOffice();
  const [mode, setMode] = useState<"correct" | "void">();
  return (
    <li className="record">
      <h3>
        {activityName(entry.activity)} · {entry.minutes} min ·{" "}
        {entry.billable ? "Billable" : "Nonbillable"}
      </h3>
      <p>
        {timestamp(entry.startedAt, office)} – {timestamp(entry.endedAt, office)}
      </p>
      {entry.note && <p>{entry.note}</p>}
      {entry.replacesId && <p>Replacement entry</p>}
      {entry.voidedAt ? (
        <p>
          Voided {timestamp(entry.voidedAt, office)} · {entry.voidReason}
        </p>
      ) : (
        editable &&
        (mode ? (
          <TimeEditor
            job={job}
            entry={entry}
            voidOnly={mode === "void"}
            close={() => setMode(undefined)}
          />
        ) : (
          <div className="line">
            <button className="button" onClick={() => setMode("correct")}>
              Correct time
            </button>
            <button className="link" onClick={() => setMode("void")}>
              Void entry
            </button>
          </div>
        ))
      )}
    </li>
  );
}

export function ProjectEffort({
  project,
  editable,
}: {
  project: ProjectDetail;
  editable: boolean;
}) {
  const { employee, office } = useOffice();
  const [adding, setAdding] = useState(false);
  const { job, effort, timeEntries } = project;
  const assigned =
    office.employee && project.assignments.some((a) => a.staffId === employee.staffId);
  return (
    <section className="effort">
      <h2>Time and field work</h2>
      <FieldProgress job={job} editable={editable} fieldMinutes={effort?.fieldMinutes} />
      {effort && (
        <TimeTotals
          title={office.coordinator ? "Project effort" : "My effort on this job"}
          totals={effort}
        />
      )}
      {assigned && (
        <>
          <h3>My time entries</h3>
          <p>
            Times in {office.timeZone ?? "America/New_York"}. Scheduled visits do not count as
            worked time.
          </p>
          {editable &&
            (adding ? (
              <TimeEditor job={job} close={() => setAdding(false)} />
            ) : (
              <button className="button primary" onClick={() => setAdding(true)}>
                Record time
              </button>
            ))}
          {timeEntries?.length ? (
            <ul className="effort">
              {timeEntries.map((entry) => (
                <Entry key={entry.id} job={job} entry={entry} editable={editable} />
              ))}
            </ul>
          ) : (
            <p>No time recorded yet.</p>
          )}
        </>
      )}
    </section>
  );
}
