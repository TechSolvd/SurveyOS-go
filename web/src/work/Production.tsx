import { useState } from "react";
import type { ProductionRecord, ProjectDetail } from "../api.gen";
import { fields, kinds, ProductionForm, recordingName, type Kind } from "./ProductionForm";
import { useOffice, useWrite } from "./shared";

type Snapshot = NonNullable<ProjectDetail["production"]>;
const sections: Kind[] = [
  "research",
  "recording",
  "adjoiner",
  "control",
  "note",
  "legend",
  "limits",
  "surface",
];
const percent = (value?: string) => (value === undefined ? "Unavailable" : value + "%");

function PlatSummary({ project, data }: { project: ProjectDetail; data: Snapshot }) {
  const { job, assignments } = project;
  const primary = data.records.find((item) => item.recordType === "control" && item.isPrimary);
  return (
    <section className="record">
      <h3>
        Title block · {job.jobNumber} · {job.name}
      </h3>
      <p>
        {job.clientName} · {job.service} · {job.siteAddress}
        {job.county && " · " + job.county}
      </p>
      <p>
        {assignments.map((a) => a.duty + " · " + a.displayName).join(", ") || "No assigned staff"}
      </p>
      <p>
        Primary control ·{" "}
        {primary
          ? [
              primary.pointNumber,
              primary.marker,
              primary.systemName,
              primary.horizontalDatum,
              primary.units,
            ]
              .filter(Boolean)
              .join(" · ")
          : "Unassigned"}
      </p>
      <p>
        Readiness · {percent(data.readiness)}. This tracks research progress only. It does not
        certify the survey.
      </p>
      {data.area && (
        <dl className="area-totals">
          {[
            ["Lot (sq ft)", data.area.lotSqft],
            ["Allowance (sq ft)", data.area.allowance],
            ["Included (sq ft)", data.area.usedSqft],
            ["Remaining (sq ft)", data.area.remainingSqft],
            ["Of allowance", percent(data.area.usagePercent)],
            ["Of lot", percent(data.area.lotPercent)],
          ].map(([title, amount]) => (
            <div className="metric" key={title}>
              <dt>{title}</dt>
              <dd>{amount ?? "Unknown"}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}

function References({ item, records }: { item: ProductionRecord; records: ProductionRecord[] }) {
  const linked = new Set(
    records
      .filter((r) => r.recordType === "link" && r.adjoinerId === item.id)
      .map((r) => r.recordingId),
  );
  const recordings = records.filter((r) => r.recordType === "recording" && linked.has(r.id));
  const missing = [];
  if (!recordings.some((record) => /\bdeeds?\b/i.test(record.kind ?? ""))) missing.push("deed");
  if (!recordings.some((record) => /\bplats?\b/i.test(record.kind ?? ""))) missing.push("plat");
  return (
    <>
      {recordings.map((record) => (
        <p key={record.id}>{recordingName(record)}</p>
      ))}
      {!!missing.length && (
        <p className="notice">Review missing {missing.join(" and ")} references.</p>
      )}
    </>
  );
}

function RecordDetails({
  item,
  kind,
  project,
}: {
  item: ProductionRecord;
  kind: Kind;
  project: ProjectDetail;
}) {
  const checker = project.assignments.find((a) => a.staffId === item.checkedById);
  return (
    <>
      <dl className="survey-facts">
        {fields[kind].map(
          ([name, label]) =>
            item[name] !== undefined &&
            item[name] !== "" && (
              <div key={name}>
                <dt>{label}</dt>
                <dd>{item[name]}</dd>
              </div>
            ),
        )}
      </dl>
      {kind === "research" && (
        <p>
          Status · {item.status?.replaceAll("_", " ")}
          {item.checkedById && " · Checked by " + (checker?.displayName ?? item.checkedById)}
        </p>
      )}
      {kind === "recording" && item.documentVersionId && (
        <p>Operational file version · {item.documentVersionId}</p>
      )}
      {kind === "adjoiner" && (
        <References item={item} records={project.production?.records ?? []} />
      )}
      {kind === "control" && item.isPrimary && <p>Primary control</p>}
      {kind === "surface" && <p>{item.included ? "Included" : "Excluded"}</p>}
    </>
  );
}

type Edit = { kind: Kind; initial?: ProductionRecord };
function ProductionRecords({
  project,
  data,
  editable,
}: {
  project: ProjectDetail;
  data: Snapshot;
  editable: boolean;
}) {
  const [editor, edit] = useState<Edit>();
  const { send, locked, feedback } = useWrite(() => undefined);
  const save = (record: ProductionRecord) =>
    send("project.production", { id: project.job.id, input: { record } }, project.job.version);
  const limits = data.records.find((item) => item.recordType === "limits");
  const canLink =
    data.records.some((r) => r.recordType === "recording") &&
    data.records.some((r) => r.recordType === "adjoiner");
  const canEdit = editable && !editor && !locked;
  return (
    <>
      <PlatSummary project={project} data={data} />
      {feedback}
      {editable && !editor && (
        <fieldset className="line" disabled={locked}>
          <legend>Manage survey records</legend>
          {(Object.keys(kinds) as Kind[]).map((kind) => (
            <button
              key={kind}
              className="button"
              disabled={(kind === "surface" && !limits) || (kind === "link" && !canLink)}
              onClick={() => edit({ kind, initial: kind === "limits" ? limits : undefined })}
            >
              {kinds[kind]}
            </button>
          ))}
        </fieldset>
      )}
      {editable && editor && (
        <ProductionForm
          project={project}
          kind={editor.kind}
          initial={editor.initial}
          close={() => edit(undefined)}
        />
      )}
      {!data.records.length && (
        <p>
          No production records yet. Enter the lot area under Area limits before adding surfaces.
        </p>
      )}
      {sections.map((kind) => {
        const records = data.records.filter((r) => r.recordType === kind);
        if (!records.length) return null;
        if (kind === "note") records.sort((a, b) => (a.position ?? 0) - (b.position ?? 0));
        return (
          <section key={kind} className="survey-records">
            <h3>
              {kinds[kind]} · {records.length}
            </h3>
            {records.map((item) => (
              <article key={item.id ?? kind} className="record">
                <RecordDetails item={item} kind={kind} project={project} />
                {canEdit && kind === "research" && (
                  <button className="button" onClick={() => edit({ kind, initial: item })}>
                    Update {item.topic}
                  </button>
                )}
                {canEdit && kind === "control" && !item.isPrimary && (
                  <button
                    className="button"
                    onClick={() => save({ recordType: "primary", controlId: item.id })}
                  >
                    Use {item.pointNumber} as primary
                  </button>
                )}
                {canEdit && kind === "surface" && (
                  <button
                    className="button"
                    onClick={() =>
                      save({ recordType: "include", surfaceId: item.id, included: !item.included })
                    }
                  >
                    {item.included ? "Exclude" : "Include"} {item.description}
                  </button>
                )}
              </article>
            ))}
          </section>
        );
      })}
    </>
  );
}

export function Production({ project }: { project: ProjectDetail }) {
  const { office } = useOffice();
  const [expanded, set] = useState(false);
  const { job, production } = project;
  if (!production) return null;
  const editable =
    !!office.coordinator &&
    !job.held &&
    ["research", "field", "drafting", "review", "delivered"].includes(job.stage);
  return (
    <section className="survey-records">
      <h2>Survey production</h2>
      <button className="button" aria-expanded={expanded} onClick={() => set(!expanded)}>
        {expanded ? "Hide plat summary" : "Open plat summary"}
      </button>
      {expanded && <ProductionRecords project={project} data={production} editable={editable} />}
    </section>
  );
}
