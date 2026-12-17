import {
  listDocuments,
  type DocumentHistory,
  type ProductionRecord,
  type ProjectDetail,
} from "../api.gen";
import { Editor, field, useOffice, usePage, useRead } from "./shared";

export const kinds = {
  research: "Research item",
  recording: "Recording reference",
  adjoiner: "Adjoining owner",
  link: "Link recording",
  control: "Control point",
  note: "Plat note",
  legend: "Legend entry",
  limits: "Area limits",
  surface: "Surface",
};
export type Kind = keyof typeof kinds;
type Field = readonly [
  keyof ProductionRecord,
  string,
  ("optional" | "date" | "multiline" | "position")?,
];

const source = ["source", "Source"] as const;
export const fields: Record<Kind, readonly Field[]> = {
  research: [
    ["topic", "Topic"],
    ["finding", "Finding", "optional"],
    ["source", "Source", "optional"],
  ],
  recording: [
    ["kind", "Recording kind"],
    ["jurisdiction", "Jurisdiction"],
    ["book", "Book", "optional"],
    ["page", "Page", "optional"],
    ["instrument", "Instrument", "optional"],
    ["recordedOn", "Recorded on", "date"],
    source,
  ],
  adjoiner: [
    ["ownerName", "Owner name"],
    ["parcelReference", "Parcel identifier", "optional"],
    ["address", "Address", "optional"],
    ["zoning", "Zoning", "optional"],
    ["lot", "Lot", "optional"],
    ["subdivision", "Subdivision", "optional"],
    source,
  ],
  link: [],
  control: [
    ["pointNumber", "Point number"],
    ["marker", "Marker", "optional"],
    ["northing", "Northing"],
    ["easting", "Easting"],
    ["elevation", "Elevation", "optional"],
    ["systemName", "Reference system"],
    ["horizontalDatum", "Horizontal datum"],
    ["verticalDatum", "Vertical datum", "optional"],
    ["geoidModel", "Geoid model", "optional"],
    ["scaleFactor", "Scale factor", "optional"],
    ["units", "Units"],
    ["observedOn", "Observed on", "date"],
    source,
  ],
  note: [
    ["kind", "Note kind"],
    ["position", "Position", "position"],
    ["body", "Note text", "multiline"],
  ],
  legend: [
    ["code", "Code"],
    ["symbol", "Symbol", "optional"],
    ["label", "Label"],
  ],
  limits: [
    ["watershed", "Watershed", "optional"],
    ["lotSqft", "Lot area (sq ft)"],
    ["allowedSqft", "Allowed area (sq ft)", "optional"],
    ["allowedPercent", "Allowed percentage", "optional"],
    source,
  ],
  surface: [
    ["category", "Surface category"],
    ["description", "Description"],
    ["areaSqft", "Surface area (sq ft)"],
  ],
};

const topics = [
  "Intake",
  "Subject parcel",
  "Deeds",
  "Plats",
  "Abutters",
  "Zoning",
  "Flood",
  "Subdivisions",
  "Control",
  "Easements",
  "Field preparation",
  "Drafting",
  "QA",
];
const statuses = ["not_started", "in_progress", "needs_review", "complete", "not_applicable"];

function ResearchFields({
  project,
  initial,
}: {
  project: ProjectDetail;
  initial?: ProductionRecord;
}) {
  const staff = new Map(project.assignments.map((a) => [a.staffId, a.displayName]));
  return (
    <>
      <datalist id="research-topics">
        {topics.map((topic) => (
          <option key={topic} value={topic} />
        ))}
      </datalist>
      <label className="field">
        Research status
        <select name="status" defaultValue={initial?.status ?? "not_started"}>
          {statuses.map((status) => (
            <option key={status} value={status}>
              {status.replaceAll("_", " ")}
            </option>
          ))}
        </select>
      </label>
      <label className="field">
        Checker
        <select name="checkedById" defaultValue={initial?.checkedById ?? ""}>
          <option value="">Unchecked</option>
          {Array.from(staff, ([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>
      </label>
      <p>Completion requires a source and a checker assigned to the project.</p>
    </>
  );
}

function OperationalFile({ projectId }: { projectId: string }) {
  const { office } = useOffice();
  const page = usePage();
  const { data, notice } = useRead<DocumentHistory>(
    ["recordingFiles", projectId, page.cursor],
    (init) => listDocuments(office.id, projectId, "operational", { cursor: page.cursor }, init),
  );
  const ready = data?.versions.filter(
    (item) => item.state === "ready" && !item.retired && item.category === "operational",
  );
  return (
    <>
      {notice}
      <label className="field">
        Operational file (optional)
        <select key={page.cursor ?? ""} name="file" defaultValue="">
          <option value="">No file</option>
          {ready?.map((item) => (
            <option key={item.id} value={item.documentId + "/" + item.id}>
              {item.title} · v{item.number} · {item.filename}
            </option>
          ))}
        </select>
      </label>
      {page.controls(data?.nextCursor)}
    </>
  );
}

export function recordingName(item: ProductionRecord) {
  return [
    item.jurisdiction,
    item.kind,
    item.book && "Book " + item.book + " page " + item.page,
    item.instrument,
  ]
    .filter(Boolean)
    .join(" · ");
}

function ReferenceFields({ records }: { records: ProductionRecord[] }) {
  return (
    <>
      <label className="field">
        Adjoining owner
        <select required name="adjoinerId" defaultValue="">
          <option value="" disabled>
            Choose an owner
          </option>
          {records
            .filter((r) => r.recordType === "adjoiner")
            .map((r) => (
              <option key={r.id} value={r.id}>
                {[r.ownerName, r.parcelReference, r.address].filter(Boolean).join(" · ")}
              </option>
            ))}
        </select>
      </label>
      <label className="field">
        Recording reference
        <select required name="recordingId" defaultValue="">
          <option value="" disabled>
            Choose a recording
          </option>
          {records
            .filter((r) => r.recordType === "recording")
            .map((r) => (
              <option key={r.id} value={r.id}>
                {recordingName(r)}
              </option>
            ))}
        </select>
      </label>
    </>
  );
}

function readRecord(recordType: Kind, form: FormData): ProductionRecord {
  const record: ProductionRecord = { recordType };
  for (const [key] of fields[recordType]) {
    const value = field(form, key);
    if (value) Object.assign(record, { [key]: key === "position" ? Number(value) : value });
  }
  switch (recordType) {
    case "research":
      record.status = field(form, "status");
      record.checkedById = field(form, "checkedById") || undefined;
      if (record.status === "complete" && (!record.source || !record.checkedById))
        throw Error("Enter the source and choose a checker before completing this item.");
      break;
    case "recording":
      if (!!record.book !== !!record.page || (!record.book && !record.instrument))
        throw Error("Enter a book and page together or an instrument identifier.");
      if (field(form, "file"))
        [record.documentId, record.documentVersionId] = field(form, "file").split("/");
      break;
    case "control":
      if (record.elevation && !record.verticalDatum)
        throw Error("Enter a vertical datum for the elevation.");
      break;
    case "limits":
      if (record.allowedSqft && record.allowedPercent) throw Error("Use only one area limit.");
      break;
    case "link":
      record.recordingId = field(form, "recordingId");
      record.adjoinerId = field(form, "adjoinerId");
      break;
    case "surface":
      record.included = form.has("included");
  }
  return record;
}

export function ProductionForm({
  project,
  kind,
  initial,
  close,
}: {
  project: ProjectDetail;
  kind: Kind;
  initial?: ProductionRecord;
  close: () => void;
}) {
  return (
    <Editor
      action="project.production"
      parent={project.job}
      label="Save record"
      done={close}
      cancel={close}
      input={(form) => ({ record: readRecord(kind, form) })}
    >
      <h3>{kinds[kind]}</h3>
      {kind === "limits" && (
        <p>Enter either a direct area or a percentage. Leave both blank if the limit is unknown.</p>
      )}
      {kind === "recording" && <p>Provide a book and page together or an instrument identifier.</p>}
      <div className="fields">
        {fields[kind].map(([name, label, type]) => (
          <label className="field" key={name}>
            {label}
            {(type === "optional" || type === "date") && " (optional)"}
            {type === "multiline" ? (
              <textarea name={name} required defaultValue={String(initial?.[name] ?? "")} />
            ) : (
              <input
                name={name}
                type={type === "date" ? "date" : type === "position" ? "number" : "text"}
                min={type === "position" ? 1 : undefined}
                list={name === "topic" ? "research-topics" : undefined}
                readOnly={name === "topic" && !!initial}
                required={type !== "optional" && type !== "date"}
                defaultValue={String(initial?.[name] ?? "")}
              />
            )}
          </label>
        ))}
        {kind === "research" && <ResearchFields project={project} initial={initial} />}
        {kind === "recording" && <OperationalFile projectId={project.job.id} />}
        {kind === "link" && <ReferenceFields records={project.production?.records ?? []} />}
        {kind === "surface" && (
          <label className="check">
            <input name="included" type="checkbox" defaultChecked />
            Include in total
          </label>
        )}
      </div>
    </Editor>
  );
}
