import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  downloadDocument,
  listDocuments,
  retireDocument,
  uploadDocument,
  type DocumentHistory,
  type DocumentVersion,
  type Employee,
  type Office,
} from "../api.gen";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { isCurrent, request, endSession } from "../session";
import { field, timestamp, usePage } from "../work/shared";
import { Records, type Actions } from "./shared";

type Props = { workClosed?: boolean; employee: Employee; office: Office; scope: string };
type Category = "operational" | "proposal" | "billing";
const labels = { operational: "Operational", proposal: "Proposal evidence", billing: "Billing" };
type Path = [officeId: string, projectId: string, category: Category];

function Download({
  employee,
  path,
  item,
  deny,
}: {
  employee: Employee;
  path: Path;
  item: DocumentVersion;
  deny: () => void;
}) {
  const client = useQueryClient();
  const [state, set] = useState<"idle" | "downloading" | "error">("idle");
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  async function download() {
    const controller = new AbortController();
    active.current = controller;
    set("downloading");
    try {
      const response = await downloadDocument(...path, item.documentId, item.id, {
        ...request,
        signal: controller.signal,
      });
      if (response.status === 401) return endSession(client, employee);
      if (response.status === 403 || response.status === 404) return deny();
      if (
        response.status !== 200 ||
        !response.headers.get("Content-Disposition")?.startsWith("attachment")
      )
        throw Error("Unavailable");
      const bytes = response.data;
      if (bytes.size !== item.size) throw Error("Incomplete");
      if (controller.signal.aborted || !isCurrent(client, employee)) return;
      const anchor = document.createElement("a");
      anchor.href = URL.createObjectURL(bytes);
      anchor.download = item.filename;
      anchor.click();
      setTimeout(() => URL.revokeObjectURL(anchor.href), 1000);
      set("idle");
    } catch {
      set("error");
    }
  }
  return (
    <>
      <button className="link" disabled={state === "downloading"} onClick={() => void download()}>
        {state === "downloading" ? "Downloading…" : "Download v" + item.number}
      </button>
      {state === "error" && <span role="alert">Download failed. Try again.</span>}
    </>
  );
}

function Upload({
  path,
  version,
  actions,
  original,
  close,
  done,
}: {
  path: Path;
  version: number;
  actions: Actions;
  original?: DocumentVersion;
  close: () => void;
  done: () => void;
}) {
  const [expected, setExpected] = useState(version);
  const [error, setError] = useState("");
  return (
    <form
      className="editor"
      onSubmit={(event) => {
        event.preventDefault();
        if (actions.locked || expected !== version) return;
        const form = new FormData(event.currentTarget);
        const file = form.get("file");
        if (!(file instanceof File) || file.size === 0) return setError("Choose a nonempty file.");
        const title = original?.title ?? field(form, "title");
        if (!title || Array.from(title).length > 200)
          return setError("Enter a title of 1 to 200 characters.");
        setError("");
        const body = { title, file, ...(original ? { documentId: original.documentId } : {}) };
        actions.submit(
          expected,
          (headers) => uploadDocument(...path, body, headers, request),
          done,
        );
      }}
    >
      <fieldset disabled={actions.locked} className="document-fields">
        {original ? (
          <h3>New version of {original.title}</h3>
        ) : (
          <label className="field">
            Document title
            <input name="title" required />
          </label>
        )}
        <label className="field">
          File (PDF, JPEG or PNG)
          <input name="file" type="file" required accept=".pdf,.png,.jpg,.jpeg" />
        </label>
        <p>
          Images may contain up to 16 megapixels. Files stay in quarantine until validation and
          malware scanning finish.
        </p>
        {expected !== version && (
          <button type="button" className="button" onClick={() => setExpected(version)}>
            Apply my draft to version {version}
          </button>
        )}
        <div className="line">
          <button className="button primary" disabled={expected !== version}>
            Upload for review
          </button>
          <button type="button" className="button" onClick={close}>
            Cancel
          </button>
        </div>
      </fieldset>
      {error && (
        <p role="alert" className="notice">
          {error}
        </p>
      )}
    </form>
  );
}

function History({
  workClosed,
  employee,
  office,
  path,
  history,
  page,
  actions,
}: Props & {
  path: Path;
  history: DocumentHistory;
  page: ReturnType<typeof usePage>;
  actions: Actions;
}) {
  const [editor, setEditor] = useState<DocumentVersion | null>();
  const documents = new Map<string, DocumentVersion[]>();
  for (const item of history.versions) {
    if (item.retired || item.category !== path[2]) continue;
    const versions = documents.get(item.documentId) ?? [];
    versions.push(item);
    documents.set(item.documentId, versions);
  }
  const canWrite = !workClosed || path[2] === "billing";
  const canRetire = canWrite && (path[2] === "billing" || office.coordinator);
  function closeEditor() {
    setEditor(undefined);
  }
  return (
    <>
      {!canWrite ? (
        <p>These documents are read-only while the project is on hold or closed.</p>
      ) : editor !== undefined ? (
        <Upload
          path={path}
          version={history.version}
          actions={actions}
          done={closeEditor}
          original={editor ?? undefined}
          close={() => setEditor(undefined)}
        />
      ) : (
        <button
          className="button primary"
          disabled={actions.locked}
          onClick={() => setEditor(null)}
        >
          New document
        </button>
      )}
      {documents.size === 0 ? (
        <p>
          {page.cursor ? "No further versions on this page." : "No documents in this category."}
        </p>
      ) : (
        Array.from(documents, ([id, items]) => {
          const [latest] = items.sort((a, b) => b.number - a.number);
          if (!latest) return null;
          return (
            <Card key={id}>
              <CardHeader>
                <CardTitle>{latest.title}</CardTitle>
                {canWrite && editor === undefined && (
                  <button
                    className="button"
                    disabled={actions.locked}
                    onClick={() => setEditor(latest)}
                  >
                    Add version
                  </button>
                )}
              </CardHeader>
              <CardContent>
                <ul>
                  {items.map((item) => (
                    <li className="version" key={item.id}>
                      <div>
                        <span className="badge">
                          {item.state === "quarantine"
                            ? "Pending review"
                            : item.state === "ready" && item.currentReady
                              ? "Current ready version"
                              : item.state}
                        </span>{" "}
                        v{item.number} · {item.filename}
                        <p>
                          {item.size.toLocaleString()} bytes · {timestamp(item.createdAt, office)}
                        </p>
                      </div>
                      <div className="line">
                        {item.state === "ready" && (
                          <Download
                            employee={employee}
                            path={path}
                            item={item}
                            deny={actions.deny}
                          />
                        )}
                        {canRetire && editor === undefined && (
                          <button
                            className="link"
                            disabled={actions.locked}
                            onClick={() => {
                              if (
                                confirm(
                                  "Retire version " +
                                    item.number +
                                    " of " +
                                    item.title +
                                    "? It will no longer be available for download.",
                                )
                              )
                                actions.submit(
                                  history.version,
                                  (headers) =>
                                    retireDocument(...path, id, item.id, headers, request),
                                  closeEditor,
                                );
                            }}
                          >
                            Retire v{item.number}
                          </button>
                        )}
                      </div>
                    </li>
                  ))}
                </ul>
              </CardContent>
            </Card>
          );
        })
      )}
      {(!canWrite || editor === undefined) && (page.cursor || history.nextCursor) && (
        <fieldset disabled={actions.locked}>{page.controls(history.nextCursor)}</fieldset>
      )}
    </>
  );
}

function VersionList({ path, ...props }: Props & { path: Path }) {
  const page = usePage();
  return (
    <Records<DocumentHistory>
      key={page.cursor ?? ""}
      employee={props.employee}
      queryKey={["documents", props.scope, ...path]}
      cursor={page.cursor}
      related={["work", props.scope, props.office.id]}
      load={(init) => listDocuments(...path, { cursor: page.cursor }, init)}
      poll={(data) => data.versions.some((item) => item.state === "quarantine")}
      resetPage={page.cursor ? page.reset : undefined}
    >
      {(history, actions) => (
        <History {...props} path={path} page={page} history={history} actions={actions} />
      )}
    </Records>
  );
}

export function Documents({
  projectId,
  versionCount,
  billingOnly = false,
  ...props
}: Props & { projectId: string; versionCount?: number; billingOnly?: boolean }) {
  const { office } = props;
  const [category, choose] = useState<Category | undefined>(billingOnly ? "billing" : undefined);
  const permitted: Category[] = [];
  if (!billingOnly && (office.coordinator || office.employee)) permitted.push("operational");
  if (!billingOnly && office.coordinator) permitted.push("proposal");
  if (office.permissions.includes("billing.read")) permitted.push("billing");
  if (!permitted.length) return null;
  const path: Path | undefined =
    category && permitted.includes(category) ? [office.id, projectId, category] : undefined;
  return (
    <section className="document-fields">
      {!billingOnly && (
        <>
          <h2>
            Private documents
            {versionCount !== undefined &&
              " · " + versionCount + (versionCount === 1 ? " version" : " versions")}
          </h2>
          <div className="line">
            {permitted.map((label) => (
              <button
                key={label}
                className="button"
                aria-pressed={category === label}
                onClick={() => choose(label)}
              >
                {labels[label]}
              </button>
            ))}
          </div>
        </>
      )}
      {path && <VersionList key={path.join("/")} path={path} {...props} />}
    </section>
  );
}

export function BillingDocuments(props: Props) {
  const [projectId, setProject] = useState("");
  return (
    <section className="workspace panel private-tools">
      <h2>Billing documents</h2>
      <form
        className="line"
        onSubmit={(event) => {
          event.preventDefault();
          setProject(field(new FormData(event.currentTarget), "project").toLowerCase());
        }}
      >
        <label className="field">
          Project UUID
          <input
            required
            name="project"
            pattern="[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
          />
        </label>
        <button className="button">Open billing files</button>
      </form>
      {projectId && (
        <>
          <p>Project {projectId}</p>
          <Documents {...props} projectId={projectId} billingOnly />
        </>
      )}
    </section>
  );
}
