import { useState } from "react";
import {
  getStorage,
  manageStorage,
  type Employee,
  type StorageBackend,
  type StorageCommand,
  type StorageStatus,
} from "../api.gen";
import { Card, CardContent, CardHeader, CardTitle } from "../components/ui/card";
import { request } from "../session";
import { field } from "../work/shared";
import { Records, type Actions } from "./shared";

type Submit = (command: StorageCommand, done?: () => void) => void;
function BackendEditor({
  version,
  backend,
  submit,
  close,
}: {
  version: number;
  backend?: StorageBackend;
  submit: Submit;
  close: () => void;
}) {
  const [kind, setKind] = useState("s3");
  const [expected, setExpected] = useState(version);
  return (
    <form
      className="editor"
      autoComplete="off"
      method="post"
      onSubmit={(event) => {
        event.preventDefault();
        if (version !== expected) return;
        const data = new FormData(event.currentTarget);
        const credentials = {
          accessKey: field(data, "accessKey"),
          secretKey: field(data, "secretKey"),
        };
        if (backend) submit({ action: "rotate", id: backend.id, ...credentials });
        else
          submit({
            action: "create",
            kind,
            name: field(data, "name"),
            bucket: field(data, "bucket"),
            ...(kind === "s3"
              ? {
                  endpoint: field(data, "endpoint"),
                  region: field(data, "region"),
                  pathStyle: data.has("pathStyle"),
                  ...credentials,
                }
              : {}),
          });
      }}
    >
      <h3>{backend ? "Rotate credentials for " + backend.name : "Add a storage backend"}</h3>
      {!backend && (
        <>
          <div className="fields">
            <label className="field">
              Backend name
              <input required name="name" />
            </label>
            <label className="field">
              Storage type
              <select value={kind} onChange={(e) => setKind(e.target.value)}>
                <option value="s3">S3 compatible</option>
                <option value="local">Local filesystem (development)</option>
              </select>
            </label>
            <label className="field">
              Bucket
              <input required name="bucket" minLength={3} maxLength={63} />
            </label>
            {kind === "s3" && (
              <>
                <label className="field">
                  Region
                  <input required name="region" />
                </label>
                <label className="field">
                  HTTPS endpoint
                  <input name="endpoint" required type="url" pattern="https://.+" />
                </label>
                <label className="check">
                  <input name="pathStyle" type="checkbox" />
                  Use path-style addressing
                </label>
              </>
            )}
          </div>
          {kind === "s3" && (
            <p>Use a private bucket. Leave path style unchecked for virtual-hosted addressing.</p>
          )}
        </>
      )}
      {kind === "s3" && (
        <div className="fields">
          <label className="field">
            Access key ID
            <input name="accessKey" type="password" required autoComplete="new-password" />
          </label>
          <label className="field">
            Secret access key
            <input name="secretKey" type="password" required autoComplete="new-password" />
          </label>
        </div>
      )}
      {version !== expected && (
        <button className="button" type="button" onClick={() => setExpected(version)}>
          Apply my draft to version {version}
        </button>
      )}
      <div className="line">
        <button className="button primary" disabled={version !== expected}>
          {backend ? "Replace credentials" : "Create backend"}
        </button>
        <button className="button" type="button" onClick={close}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function Migrate({
  source,
  version,
  destinations,
  submit,
  close,
}: {
  source: StorageBackend;
  version: number;
  destinations: StorageBackend[];
  submit: Submit;
  close: () => void;
}) {
  const [expected, setExpected] = useState(version);
  return (
    <form
      className="editor"
      onSubmit={(event) => {
        event.preventDefault();
        if (version !== expected) return;
        const destination = field(new FormData(event.currentTarget), "destination");
        if (destination) submit({ action: "migrate", id: source.id, destination });
      }}
    >
      <h3>Migrate from {source.name}</h3>
      <p>Copies are verified before switching each version. Source objects are retained.</p>
      <label className="field">
        Destination
        <select name="destination" required defaultValue="">
          <option value="" disabled>
            Choose a backend
          </option>
          {destinations.map((b) => (
            <option key={b.id} value={b.id}>
              {b.name}
            </option>
          ))}
        </select>
      </label>
      <div className="line">
        {version !== expected && (
          <button type="button" className="button" onClick={() => setExpected(version)}>
            Apply my draft to version {version}
          </button>
        )}
        <button className="button primary" disabled={version !== expected}>
          Start migration
        </button>
        <button type="button" className="button" onClick={close}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function Backend({
  backend: b,
  status,
  submit,
}: {
  backend: StorageBackend;
  status: StorageStatus;
  submit: Submit;
}) {
  const [editor, edit] = useState("");
  const close = () => edit("");
  const save: Submit = (command) => submit(command, close);
  const active = status.jobs.filter((job) => job.state !== "complete");
  const busy = (id: string) => active.some((job) => job.source === id || job.destination === id);
  const isSource = active.some((job) => job.source === b.id);
  const isDestination = active.some((job) => job.destination === b.id);
  const canDisable =
    !isDestination &&
    (!b.primary || !status.backends.some((other) => other.enabled && other.id !== b.id));
  const destinations = status.backends.filter(
    (destination) =>
      destination.id !== b.id &&
      destination.enabled &&
      destination.health === "healthy" &&
      !busy(destination.id),
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle>{b.name}</CardTitle>
        <span className="badge">{b.primary ? "Primary" : b.enabled ? "Enabled" : "Disabled"}</span>
        <span>Health · {b.health}</span>
      </CardHeader>
      <CardContent>
        <p>
          {b.kind === "s3"
            ? b.endpoint +
              " · " +
              b.region +
              " · " +
              (b.pathStyle ? "Path style" : "Virtual hosted")
            : "Local filesystem"}{" "}
          · {b.bucket}
        </p>
      </CardContent>
      {editor === "rotate" ? (
        <BackendEditor version={status.version} backend={b} submit={save} close={close} />
      ) : editor === "migrate" ? (
        <Migrate
          version={status.version}
          source={b}
          destinations={destinations}
          submit={save}
          close={close}
        />
      ) : (
        <div className="line">
          <button className="button" onClick={() => submit({ action: "probe", id: b.id })}>
            Check connection
          </button>
          {b.kind === "s3" && (
            <button className="button" onClick={() => edit("rotate")}>
              Rotate credentials
            </button>
          )}
          {!b.primary && b.enabled && (
            <button
              className="button"
              disabled={b.health !== "healthy" || isSource}
              onClick={() => submit({ action: "primary", id: b.id })}
            >
              Make primary
            </button>
          )}
          {b.enabled ? (
            canDisable && (
              <button
                className="button"
                onClick={() => {
                  if (
                    !b.primary ||
                    confirm(
                      "Disable the only enabled backend? Uploads will stop until another backend is enabled.",
                    )
                  )
                    submit({ action: "disable", id: b.id });
                }}
              >
                Disable
              </button>
            )
          ) : (
            <button
              className="button"
              disabled={b.health !== "healthy" || isSource}
              onClick={() => submit({ action: "enable", id: b.id })}
            >
              Enable
            </button>
          )}
          {!b.primary && !busy(b.id) && destinations.length > 0 && (
            <button className="button" onClick={() => edit("migrate")}>
              Migrate documents
            </button>
          )}
          {!b.enabled && !busy(b.id) && (
            <button
              className="link"
              onClick={() => {
                if (confirm("Retire " + b.name + "? Only unused backends can be retired."))
                  submit({ action: "retire", id: b.id });
              }}
            >
              Retire backend
            </button>
          )}
        </div>
      )}
    </Card>
  );
}

function Settings({ status, actions }: { status: StorageStatus; actions: Actions }) {
  const [adding, setAdding] = useState(false);
  const submit: Submit = (body, done) =>
    actions.submit(status.version, (headers) => manageStorage(body, headers, request), done);
  const names = new Map(status.backends.map((b) => [b.id, b.name]));
  return (
    <fieldset className="document-fields" disabled={actions.locked}>
      <p>
        Check the connection before enabling a backend. The first enabled backend becomes primary.
        Switch the primary before migrating its files.
      </p>
      {adding ? (
        <BackendEditor
          version={status.version}
          submit={(command) => submit(command, () => setAdding(false))}
          close={() => setAdding(false)}
        />
      ) : (
        <button className="button primary" onClick={() => setAdding(true)}>
          Add backend
        </button>
      )}
      {!status.backends.length && <p>No storage configured.</p>}
      {status.backends.map((b) => (
        <Backend key={b.id} backend={b} status={status} submit={submit} />
      ))}
      <h3>Migration history</h3>
      {!status.jobs.length && <p>No migrations yet.</p>}
      {status.jobs.map((job) => (
        <Card key={job.id}>
          <CardHeader>
            <CardTitle>
              {names.get(job.source) ?? job.source} →{" "}
              {names.get(job.destination) ?? job.destination}
            </CardTitle>
            <span className="badge">{job.state}</span>
          </CardHeader>
          <CardContent>
            <p>
              {job.completed} of {job.total} versions migrated · {job.attempts} attempts
            </p>
            {job.failure && <p className="notice">{job.failure.replaceAll("_", " ")}</p>}
          </CardContent>
          {job.state === "running" && (
            <button className="button" onClick={() => submit({ action: "pause", id: job.id })}>
              Pause migration
            </button>
          )}
          {job.state === "paused" && (
            <button className="button" onClick={() => submit({ action: "resume", id: job.id })}>
              Resume migration
            </button>
          )}
          {job.state === "failed" && (
            <button className="button" onClick={() => submit({ action: "retry", id: job.id })}>
              Retry migration
            </button>
          )}
        </Card>
      ))}
    </fieldset>
  );
}

export function Storage({ employee, scope }: { employee: Employee; scope: string }) {
  const [open, setOpen] = useState(false);
  return (
    <section className="workspace panel private-tools">
      <h2>Document storage</h2>
      <button className="button" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? "Close settings" : "Manage storage"}
      </button>
      {open && (
        <Records<StorageStatus>
          employee={employee}
          queryKey={["storage", scope]}
          load={getStorage}
          poll={(data) => data.jobs.some((job) => job.state === "running")}
        >
          {(status, actions) => <Settings status={status} actions={actions} />}
        </Records>
      )}
    </section>
  );
}
