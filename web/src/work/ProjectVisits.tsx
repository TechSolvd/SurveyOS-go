import { useState } from "react";
import type { ProjectDetail, Visit } from "../api.gen";
import { Editor, field, useOffice, useWrite } from "./shared";
import { VisitDetails } from "./Agenda";
import { OfficeTime, officeInstant } from "./OfficeTime";
import { localInput } from "./time";
import { dayBoundary, visitInterval } from "./visitTime";

const activities = [
  "field",
  "research",
  "drafting",
  "review",
  "meeting",
  "delivery",
  "travel",
  "other",
];

function active(visit: Visit) {
  return visit.status === "planned" || visit.status === "confirmed";
}

function crew(project: ProjectDetail) {
  return new Map(
    project.assignments.map((assignment) => [assignment.staffId, assignment.displayName]),
  );
}

function VisitEditor({
  project,
  original,
  close,
}: {
  project: ProjectDetail;
  original?: Visit;
  close: () => void;
}) {
  const { office } = useOffice();
  const zone = office.timeZone ?? "America/New_York";
  const [allDay, setAllDay] = useState(original?.allDay ?? false);
  const workers = crew(project);
  const current = project.visits?.find((v) => v.id === original?.id);
  const blocked =
    project.job.held || (original && (!current || !active(current)))
      ? "This visit can no longer be scheduled. Review the updated project."
      : !workers.size
        ? "Assign project duties before scheduling a visit."
        : undefined;
  return (
    <Editor
      parent={project.job}
      action={original ? "visit.edit" : "visit.create"}
      childId={original?.id}
      label={original ? "Save visit" : "Create visit"}
      blocked={blocked}
      done={close}
      cancel={close}
      input={(form) => {
        const staffIds = form.getAll("crew").map(String);
        if (!staffIds.length || staffIds.some((id) => !workers.has(id)))
          throw Error("Select at least one current crew member.");
        const interval = allDay
          ? visitInterval(
              dayBoundary(field(form, "day"), zone),
              dayBoundary(field(form, "day"), zone, true),
              zone,
            )
          : visitInterval(
              officeInstant(form, "startsAt", zone, original?.startsAt),
              officeInstant(form, "endsAt", zone, original?.endsAt),
              zone,
            );
        return {
          ...interval,
          title: field(form, "title"),
          activity: field(form, "activity"),
          location: field(form, "location") || undefined,
          notes: field(form, "notes") || undefined,
          staffIds,
          allDay,
        };
      }}
    >
      <h3>{original ? "Edit visit" : "Plan a visit"}</h3>
      <p>
        Planned and confirmed visits reserve crew time across offices. Saving sets this visit to
        planned.
      </p>
      <div className="fields">
        <label className="field">
          Visit title
          <input required name="title" defaultValue={original?.title} />
        </label>
        <label className="field">
          Visit activity
          <select required name="activity" defaultValue={original?.activity ?? ""}>
            <option value="" disabled>
              Choose an activity
            </option>
            {activities.map((value) => (
              <option key={value} value={value}>
                {value}
              </option>
            ))}
          </select>
        </label>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={allDay}
          onChange={(event) => setAllDay(event.target.checked)}
        />
        All day
      </label>
      {allDay ? (
        <label className="field">
          Visit date ({zone})
          <input
            required
            type="date"
            name="day"
            defaultValue={original && localInput(original.startsAt, zone).slice(0, 10)}
          />
        </label>
      ) : (
        <div className="fields">
          <OfficeTime name="startsAt" zone={zone} initial={original?.startsAt} />
          <OfficeTime name="endsAt" zone={zone} initial={original?.endsAt} />
        </div>
      )}
      <fieldset>
        <legend>Crew</legend>
        <div className="line">
          {Array.from(workers, ([id, name]) => (
            <label key={id} className="check">
              <input
                type="checkbox"
                name="crew"
                value={id}
                defaultChecked={original?.staffIds.includes(id)}
              />
              {name}
            </label>
          ))}
        </div>
      </fieldset>
      <label className="field">
        Location (optional)
        <input name="location" defaultValue={original?.location} />
      </label>
      <label className="field">
        Private notes (coordinators only)
        <textarea name="notes" defaultValue={original?.notes} />
      </label>
    </Editor>
  );
}

function VisitActions({
  project,
  visit,
  edit,
}: {
  project: ProjectDetail;
  visit: Visit;
  edit: () => void;
}) {
  const { send, locked, feedback } = useWrite(() => undefined);
  const { job } = project;
  const set = (status: string) =>
    send("visit.status", { id: job.id, childId: visit.id, input: { status } }, job.version);
  return (
    <>
      <fieldset className="line" disabled={locked}>
        {!job.held && (
          <>
            <button className="button" onClick={edit}>
              Edit visit
            </button>
            {!!visit.staffIds.length && visit.status === "planned" && (
              <button className="button" onClick={() => set("confirmed")}>
                Confirm visit
              </button>
            )}
            {!!visit.staffIds.length && (
              <button className="button" onClick={() => set("completed")}>
                Complete visit
              </button>
            )}
          </>
        )}
        <button
          className="link"
          onClick={() => {
            if (confirm("Cancel this visit and release the reserved time?")) set("cancelled");
          }}
        >
          Cancel visit
        </button>
      </fieldset>
      {feedback}
    </>
  );
}

export function ProjectVisits({ project }: { project: ProjectDetail }) {
  const { office } = useOffice();
  const [editor, setEditor] = useState<Visit | null>();
  const { job, visits = [] } = project;
  const workers = crew(project);
  const working = !["quote", "complete", "cancelled"].includes(job.stage);
  const manage = office.coordinator && working;
  if (!working && !visits.length) return null;
  return (
    <section className="agenda-list">
      <h2>
        {office.coordinator ? "Project visits" : "My visits"} · {visits.length}
      </h2>
      {editor !== undefined && manage ? (
        <VisitEditor
          project={project}
          original={editor ?? undefined}
          close={() => setEditor(undefined)}
        />
      ) : (
        manage &&
        !job.held && (
          <button className="button" onClick={() => setEditor(null)}>
            Plan visit
          </button>
        )
      )}
      {!visits.length && <p>No visits to show.</p>}
      {visits.map((visit) => (
        <article className="record" key={visit.id}>
          <VisitDetails visit={visit} />
          {!!visit.staffIds.length && (
            <p>
              Crew · {visit.staffIds.map((id) => workers.get(id) ?? "Previous assignee").join(", ")}
            </p>
          )}
          {manage && active(visit) && editor === undefined && (
            <VisitActions project={project} visit={visit} edit={() => setEditor(visit)} />
          )}
        </article>
      ))}
    </section>
  );
}
