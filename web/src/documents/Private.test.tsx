import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { uploadDocument } from "../api.gen";
import { App } from "../App";
import { PrivateCommands, Records } from "./shared";
import { Documents } from "./Documents";

const office = { id: "north", name: "North", permissions: ["billing.read"] };
const employee = { userId: "fixture", displayName: "Anne", csrfToken: "csrf", offices: [office] };
const project = "00000000-0000-4000-8000-000000000001";
const source = {
  id: "source",
  name: "Archive",
  references: 10,
  pendingUploads: 0,
  health: "healthy",
  enabled: true,
  bucket: "survey-private",
  kind: "s3",
  region: "test",
  endpoint: "https://storage.example.test",
  pathStyle: false,
  primary: false,
};
const destination = { ...source, name: "Current", id: "destination", primary: true };
const storage = { version: 5, backends: [source, destination], jobs: [] };
const job = {
  id: "job",
  state: "running",
  source: source.id,
  destination: destination.id,
  total: 10,
  completed: 2,
  attempts: 0,
  failure: "",
};
const item = {
  id: "v1",
  documentId: "d1",
  title: "Survey",
  filename: "survey.pdf",
  number: 1,
  size: 100,
  category: "billing",
  state: "ready",
  retired: false,
  createdAt: "2026-12-15T14:00:00Z",
};
const denied = Response.json({ code: "denied" }, { status: 404 });

function start(responses: unknown[], component = <App />) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  const fetch = vi.fn(async (_url: string, _options?: RequestInit) => {
    const result = responses.shift();
    if (!result) throw Error("Unexpected request");
    return result instanceof Response ? result : Response.json(result);
  });
  vi.stubGlobal("fetch", fetch);
  const wrap = (child: typeof component) => (
    <QueryClientProvider client={client}>{child}</QueryClientProvider>
  );
  const { rerender } = render(wrap(component));
  return { fetch, client, show: (child: typeof component) => rerender(wrap(child)) };
}
const click = async (name: string) => {
  const el = await screen.findByRole("button", { name });
  await waitFor(() => expect(el.matches(":disabled")).toBe(false));
  fireEvent.click(el);
};
const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("keeps office administrators out of storage settings", async () => {
  const { fetch } = start([
    { ...employee, offices: [{ ...office, permissions: ["grants.manage"] }] },
  ]);
  await screen.findByText("No dashboard access");
  expect(screen.queryByText("Document storage")).toBeNull();
  expect(screen.queryByText("Billing documents")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("discards revoked billing data and refuses mismatched, retired and rejected versions", async () => {
  const { fetch } = start([
    employee,
    {
      version: 9,
      versions: [
        item,
        { ...item, id: "v2", number: 2, state: "rejected" },
        { ...item, id: "v3", number: 3, retired: true },
        { ...item, id: "v4", number: 4, category: "proposal" },
      ],
    },
    denied,
  ]);
  await screen.findByText("Billing documents");
  fill("Project UUID", project);
  await click("Open billing files");
  await screen.findByText("Survey");
  expect(screen.getAllByRole("button", { name: /Download/ })).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: /Retire/ })).toHaveLength(2);
  await click("Download v1");
  await screen.findByText(/records are unavailable/);
  expect(fetch.mock.calls[2]?.[0]).toBe(
    "/api/v1/offices/north/projects/" + project + "/documents/billing/d1/v1",
  );
  expect(screen.queryByText("Survey")).toBeNull();
});

it("allows a coordinator to retire proposal evidence only after confirmation and updates history", async () => {
  const props = {
    employee,
    office: { ...office, permissions: ["dashboard.read"], coordinator: true },
    scope: "scope",
    projectId: project,
  };
  const { fetch, client } = start(
    [
      { version: 3, versions: [{ ...item, category: "proposal" }] },
      { id: "v1", version: 4 },
      { version: 4, versions: [] },
    ],
    <PrivateCommands>
      <Documents {...props} />
    </PrivateCommands>,
  );
  client.setQueryDefaults(["session"], { gcTime: Infinity });
  client.setQueryData(["session"], employee);
  vi.stubGlobal("confirm", vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true));
  await click("Proposal evidence");
  await click("Retire v1");
  expect(fetch).toHaveBeenCalledTimes(1);
  await click("Retire v1");
  await screen.findByText("No documents in this category.");
  const [path, options] = fetch.mock.calls[1]!;
  expect(path).toBe(
    "/api/v1/offices/north/projects/" + project + "/documents/proposal/d1/v1/retire",
  );
  expect(new Headers(options?.headers).get("If-Match")).toBe('"3"');
});

it("preserves credential drafts across conflicts without placing them in Query data or mutation variables", async () => {
  const { client, fetch } = start([
    { ...employee, storageAdmin: true },
    { ...storage, backends: [source] },
    Response.json({ code: "conflict" }, { status: 412 }),
    { ...storage, version: 6, backends: [source] },
    { version: 7, id: source.id },
    { ...storage, version: 7, backends: [source] },
  ]);
  await click("Manage storage");
  await click("Rotate credentials");
  fill("Access key ID", "new-id");
  fill("Secret access key", "fixture-secret");
  await click("Replace credentials");
  await screen.findByText(/Conflict/);
  expect((screen.getByLabelText("Secret access key") as HTMLInputElement).value).toBe(
    "fixture-secret",
  );
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.state),
    ),
  ).not.toContain("fixture-secret");
  expect(
    JSON.stringify(
      client
        .getMutationCache()
        .getAll()
        .map((mutation) => mutation.state),
    ),
  ).not.toContain("fixture-secret");
  await click("Apply my draft to version 6");
  await click("Replace credentials");
  await screen.findByText("Saved.");
  expect(screen.queryByLabelText("Secret access key")).toBeNull();
  const second = fetch.mock.calls[4]?.[1];
  expect(new Headers(second?.headers).get("If-Match")).toBe('"6"');
  expect(JSON.parse(second?.body as string)).toEqual({
    action: "rotate",
    id: source.id,
    accessKey: "new-id",
    secretKey: "fixture-secret",
  });
});

it("starts a migration and offers controls that match the latest durable state", async () => {
  const responses: unknown[] = [{ ...employee, storageAdmin: true }, storage];
  for (const [index, state] of ["running", "paused", "failed", "complete"].entries()) {
    responses.push(
      { id: "job", version: index + 6 },
      {
        ...storage,
        version: index + 6,
        jobs: [{ ...job, state, failure: state === "failed" ? "Verification failed" : "" }],
      },
    );
  }
  const { fetch } = start(responses);
  await click("Manage storage");
  await click("Migrate documents");
  fill("Destination", destination.id);
  await click("Start migration");
  await screen.findByText(/2 of 10 versions/);
  await click("Pause migration");
  await click("Resume migration");
  await screen.findByText("Verification failed");
  await click("Retry migration");
  await screen.findByText("complete");
  expect(
    fetch.mock.calls.flatMap(([, options]) =>
      options?.body ? [JSON.parse(options.body as string)] : [],
    ),
  ).toEqual([
    { action: "migrate", id: source.id, destination: destination.id },
    { action: "pause", id: "job" },
    { action: "resume", id: "job" },
    { action: "retry", id: "job" },
  ]);
});

it("keeps a failed storage load recoverable and clears settings on access loss", async () => {
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    Response.json({ code: "unavailable" }, { status: 503 }),
    storage,
    Response.json({ code: "denied" }, { status: 403 }),
  ]);
  await click("Manage storage");
  await screen.findByText(/Unable to load records/);
  await click("Refresh");
  await screen.findByText("Archive");
  await click("Refresh");
  await screen.findByText(/records are unavailable/);
  expect(screen.queryByText("Archive")).toBeNull();
  expect(screen.queryByText("Add backend")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(4);
});

it("never releases a partial attachment and ends the session after expiry", async () => {
  const partial = new Response("abc", {
    headers: { "Content-Disposition": "attachment; filename=survey.pdf" },
  });
  const { fetch } = start([
    employee,
    { version: 9, versions: [item] },
    partial,
    Response.json({ code: "expired" }, { status: 401 }),
  ]);
  await screen.findByText("Billing documents");
  fill("Project UUID", project);
  await click("Open billing files");
  await click("Download v1");
  await screen.findByText(/Download failed/);
  await click("Download v1");
  await screen.findByText("Welcome back");
  expect(screen.queryByText("Survey")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(4);
});

it("binds history navigation to the selected project and category", async () => {
  const props = {
    employee,
    office: { ...office, permissions: ["dashboard.read"], coordinator: true },
    scope: "scope",
    projectId: project,
  };
  const first = {
    version: 5,
    versions: [{ ...item, category: "operational", number: 3 }],
    nextCursor: "page+2",
  };
  const second = { version: 5, versions: [{ ...item, category: "operational", number: 2 }] };
  const { fetch } = start(
    [first, second, first, second, { version: 5, versions: [] }],
    <PrivateCommands>
      <Documents {...props} />
    </PrivateCommands>,
  );
  await click("Operational");
  await click("Next");
  await screen.findByText("Download v2");
  expect(fetch.mock.calls[1]?.[0]).toContain("/operational?cursor=page%2B2");
  await click("Previous");
  await screen.findByText("Download v3");
  expect(fetch.mock.calls[2]?.[0]).toBe(fetch.mock.calls[0]?.[0]);
  await click("Next");
  await screen.findByText("Download v2");
  await click("Proposal evidence");
  await screen.findByText("No documents in this category.");
  expect(fetch.mock.calls[4]?.[0]).toBe(
    "/api/v1/offices/north/projects/" + project + "/documents/proposal",
  );
  expect(screen.queryByRole("button", { name: "Previous" })).toBeNull();
});

it("withholds retirement for incomplete inventory, pending uploads and interrupted migrations", async () => {
  const idle = { ...source, enabled: false, references: 0 };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    { ...storage, backends: [{ ...idle, pendingUploads: undefined }] },
    { ...storage, backends: [{ ...idle, pendingUploads: 1 }] },
    { ...storage, backends: [idle, destination], jobs: [{ ...job, state: "paused" }] },
    { ...storage, backends: [idle, destination], jobs: [{ ...job, state: "failed" }] },
    { ...storage, backends: [idle, destination], jobs: [{ ...job, state: "complete" }] },
  ]);
  await click("Manage storage");
  await screen.findByText(/Refresh to verify the inventory/);
  expect(screen.queryByText("Retire backend")).toBeNull();
  await click("Refresh");
  await screen.findByText(/Wait for pending uploads/);
  expect(screen.queryByText("Retire backend")).toBeNull();
  for (const label of ["Resume migration", "Retry migration"]) {
    await click("Refresh");
    await screen.findByText(label);
    expect(screen.queryByText("Retire backend")).toBeNull();
  }
  await click("Refresh");
  await screen.findByText("Eligible for retirement.");
  expect(screen.getByRole("button", { name: "Retire backend" })).toBeTruthy();
  expect(fetch.mock.calls.every(([, options]) => options?.method === "GET")).toBe(true);
});

it("replays the original rotation after leaving settings and discards it on a definitive result", async () => {
  const initial = { ...storage, backends: [source] };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    initial,
    Response.json({ code: "unknown" }, { status: 503 }),
    { ...initial, version: 6 },
    { id: source.id, version: 6 },
    { ...initial, version: 6 },
    initial,
  ]);
  await click("Manage storage");
  await click("Rotate credentials");
  fill("Access key ID", "id-one");
  fill("Secret access key", "synthetic-secret");
  await click("Replace credentials");
  await screen.findByText(/Outcome unknown/);
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText("Archive");
  expect(screen.queryByLabelText("Secret access key")).toBeNull();
  await click("Retry");
  await screen.findByText("Saved.");
  const original = fetch.mock.calls[2]!;
  expect(new Headers(original[1]?.headers).get("If-Match")).toBe('"5"');
  expect(fetch.mock.calls[4]).toEqual(original);
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText("Archive");
  expect(screen.queryByText("Retry")).toBeNull();
});

it("isolates unresolved retirement and version history across billing projects", async () => {
  const a = { version: 1, versions: [item] };
  const b = { version: 2, versions: [{ ...item, title: "Second" }] };
  const { fetch } = start([
    employee,
    a,
    Response.json({ code: "unknown" }, { status: 503 }),
    b,
    a,
    { id: "v1", version: 2 },
    { version: 2, versions: [] },
  ]);
  vi.stubGlobal("confirm", () => true);
  await screen.findByText("Billing documents");
  fill("Project UUID", project);
  await click("Open billing files");
  await click("Retire v1");
  await screen.findByText(/Outcome unknown/);
  fill("Project UUID", "00000000-0000-4000-8000-000000000002");
  await click("Open billing files");
  await screen.findByText("Second");
  expect(screen.queryByText("Survey")).toBeNull();
  expect(screen.queryByText("Retry")).toBeNull();
  fill("Project UUID", project);
  await click("Open billing files");
  await screen.findByText("Survey");
  await click("Retry");
  await screen.findByText("No documents in this category.");
  expect(fetch.mock.calls[5]).toEqual(fetch.mock.calls[2]);
});

it("drops unresolved storage commands on principal change", async () => {
  const me = { ...employee, storageAdmin: true };
  const initial = { ...storage, backends: [source] };
  const { client, fetch } = start([
    me,
    initial,
    Response.json({ code: "unknown" }, { status: 503 }),
    initial,
  ]);
  await click("Manage storage");
  await click("Check connection");
  await screen.findByText(/Outcome unknown/);
  client.setQueryData(["session"], {
    ...me,
    displayName: "Betty",
    userId: "other",
    csrfToken: "new",
  });
  await screen.findByText("Betty");
  await click("Manage storage");
  await screen.findByText("Archive");
  expect(screen.queryByText("Retry")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(4);
});

it("ignores an old in-flight result after logout and reauthentication of the same principal", async () => {
  const me = { ...employee, storageAdmin: true };
  const initial = { ...storage, backends: [source] };
  const { fetch, client } = start([me, initial, new Response(null, { status: 204 }), initial]);
  await click("Manage storage");
  await screen.findByText("Archive");
  let finish!: (response: Response) => void;
  const delayed = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  fetch.mockImplementationOnce(() => delayed);
  await click("Check connection");
  await screen.findByText("Saving…");
  await click("Sign out");
  await screen.findByText("Welcome back");
  client.setQueryData(["session"], { ...me, csrfToken: "next-session" });
  await click("Manage storage");
  await screen.findByText("Archive");
  await click("Rotate credentials");
  fill("Access key ID", "draft");
  finish(Response.json({ code: "expired" }, { status: 401 }));
  await delayed;
  await screen.findByDisplayValue("draft");
  expect(screen.queryByText("Welcome back")).toBeNull();
  expect(screen.queryByText("Retry")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(5);
});

it.each([403, 404])("clears both open billing views after a %i denial", async (status) => {
  const props = { employee, office, scope: "scope", projectId: project, billingOnly: true };
  const { client } = start(
    [{ version: 1, versions: [item] }, Response.json({ code: "denied" }, { status })],
    <PrivateCommands>
      <Documents {...props} />
      <Documents {...props} />
    </PrivateCommands>,
  );
  client.setQueryDefaults(["session"], { gcTime: Infinity });
  client.setQueryData(["session"], employee);
  expect(await screen.findAllByText("Survey")).toHaveLength(2);
  fireEvent.click(
    screen.getAllByRole("button", { name: status === 403 ? "Refresh" : "Download v1" })[0]!,
  );
  await waitFor(() => expect(screen.queryAllByText(/records are unavailable/)).toHaveLength(2));
  expect(screen.queryByText("Survey")).toBeNull();
  expect(screen.queryByRole("button", { name: "Download v1" })).toBeNull();
});

it("finishes the original editor when another billing panel retries its command", async () => {
  const done = vi.fn();
  const send = vi
    .fn()
    .mockRejectedValueOnce(new Error("unavailable"))
    .mockResolvedValueOnce({ status: 202, headers: new Headers() });
  const panel = (name: string) => (
    <Records
      queryKey={["documents", "scope", office.id, project, "billing"]}
      employee={employee}
      load={async () => ({ status: 200 as const, data: { version: 1 } })}
      poll={() => false}
    >
      {(_, actions) => (
        <button disabled={actions.locked} onClick={() => actions.submit(1, send, done)}>
          {name}
        </button>
      )}
    </Records>
  );
  const { client } = start(
    [],
    <PrivateCommands>
      {panel("First")}
      {panel("Second")}
    </PrivateCommands>,
  );
  client.setQueryDefaults(["session"], { gcTime: Infinity });
  client.setQueryData(["session"], employee);
  await click("First");
  const retry = await screen.findAllByRole("button", { name: "Retry" });
  fireEvent.click(retry[1]!);
  await screen.findByText("Saved.");
  expect(send.mock.calls[1]).toEqual(send.mock.calls[0]);
  expect(done).toHaveBeenCalledTimes(1);
});

it("honors Retry-After across storage panel remounts", async () => {
  const initial = { ...storage, backends: [source] };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    initial,
    Response.json({ code: "limited" }, { status: 429, headers: { "Retry-After": "60" } }),
    initial,
    initial,
    { id: source.id, version: 6 },
    { ...initial, version: 6 },
  ]);
  const now = Date.now();
  const clock = vi.spyOn(Date, "now").mockReturnValue(now);
  try {
    await click("Manage storage");
    await click("Check connection");
    await screen.findByText(/Please wait/);
    await click("Close settings");
    clock.mockReturnValue(now + 30000);
    await click("Manage storage");
    const retry = await screen.findByRole("button", { name: "Retry" });
    expect(retry.matches(":disabled")).toBe(true);
    fireEvent.click(retry);
    expect(fetch).toHaveBeenCalledTimes(4);
    await click("Close settings");
    clock.mockReturnValue(now + 60000);
    await click("Manage storage");
    await click("Retry");
    await screen.findByText("Saved.");
    expect(fetch.mock.calls[5]).toEqual(fetch.mock.calls[2]);
  } finally {
    clock.mockRestore();
  }
});

it("refreshes reopened storage after a late success without issuing another command", async () => {
  const initial = { ...storage, backends: [source] };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    initial,
    initial,
    { ...initial, version: 6, backends: [{ ...source, name: "Updated" }] },
  ]);
  await click("Manage storage");
  await screen.findByText("Archive");
  let finish!: (response: Response) => void;
  fetch.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        finish = resolve;
      }),
  );
  await click("Check connection");
  await screen.findByText("Saving…");
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText("Saving…");
  finish(Response.json({ id: source.id, version: 6 }));
  await screen.findByText("Updated");
  expect(screen.queryByText("Saving…")).toBeNull();
  expect(screen.queryByText("Retry")).toBeNull();
  expect(fetch.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it("keeps the original retry available after a transient read failure on return", async () => {
  const initial = { ...storage, backends: [source] };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    initial,
    Response.json({ code: "unknown" }, { status: 503 }),
    Response.json({ code: "unavailable" }, { status: 503 }),
    { id: source.id, version: 6 },
    { ...initial, version: 6 },
  ]);
  await click("Manage storage");
  await click("Check connection");
  await screen.findByText(/Outcome unknown/);
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText(/Unable to load records/);
  await click("Retry");
  await screen.findByText("Saved.");
  await screen.findByText("Archive");
  expect(fetch.mock.calls[4]).toEqual(fetch.mock.calls[2]);
});

it("withholds retry if storage access was revoked while settings were closed", async () => {
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    { ...storage, backends: [source] },
    Response.json({ code: "unknown" }, { status: 503 }),
    Response.json({ code: "denied" }, { status: 403 }),
  ]);
  await click("Manage storage");
  await click("Check connection");
  await screen.findByText(/Outcome unknown/);
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText(/records are unavailable/);
  expect(screen.queryByText("Retry")).toBeNull();
  expect(fetch.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it("discards a stale first read still in flight when the original command succeeds", async () => {
  const initial = { ...storage, backends: [source] };
  const { fetch } = start([
    { ...employee, storageAdmin: true },
    initial,
    { ...initial, version: 6, backends: [{ ...source, name: "Updated" }] },
  ]);
  await click("Manage storage");
  await screen.findByText("Archive");
  let commit!: (response: Response) => void;
  let stale!: (response: Response) => void;
  fetch.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        commit = resolve;
      }),
  );
  fetch.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        stale = resolve;
      }),
  );
  await click("Check connection");
  await screen.findByText("Saving…");
  await click("Close settings");
  await click("Manage storage");
  await screen.findByText("Loading…");
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  commit(Response.json({ id: source.id, version: 6 }));
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(5));
  stale(Response.json(initial));
  await screen.findByText("Updated");
  expect(screen.queryByText("Archive")).toBeNull();
});

function holdResponse(fetch: ReturnType<typeof start>["fetch"]) {
  let finish!: (response: Response) => void;
  const delayed = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  fetch.mockImplementationOnce(() => delayed);
  return (response: Response) =>
    act(async () => {
      finish(response);
      await delayed;
    });
}

it.each(["application/json", "text/html"])(
  "handles a delayed %s upload 413 without exposing the response or replaying automatically",
  async (contentType) => {
    const file = new File(["fixture"], "private-file.pdf", { type: "application/pdf" });
    const panel = (
      <PrivateCommands>
        <Records
          employee={employee}
          queryKey={["documents", "scope", office.id, project, "billing"]}
          load={async () => ({ status: 200 as const, data: { version: 1 } })}
          poll={() => false}
        >
          {(_, actions) => (
            <button
              disabled={actions.locked}
              onClick={() =>
                actions.submit(1, (headers) =>
                  uploadDocument(
                    office.id,
                    project,
                    "billing",
                    { title: "private-title", file },
                    headers,
                  ),
                )
              }
            >
              Send file
            </button>
          )}
        </Records>
      </PrivateCommands>
    );
    const { client, fetch, show } = start([], panel);
    client.setQueryDefaults(["session"], { gcTime: Infinity });
    client.setQueryData(["session"], employee);
    const finish = holdResponse(fetch);
    await click("Send file");
    await screen.findByText("Saving…");
    show(<PrivateCommands>{null}</PrivateCommands>);
    const html = contentType === "text/html";
    await finish(
      new Response(
        html ? "<html>private-detail</html>" : JSON.stringify({ code: "private-detail" }),
        {
          status: 413,
          headers: { "Content-Type": contentType },
        },
      ),
    );
    show(panel);
    await screen.findByText(html ? /Outcome unknown/ : /exceeds the upload limit/);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(document.body.textContent).not.toContain("private-");
    expect(
      JSON.stringify(
        client
          .getQueryCache()
          .getAll()
          .map((q) => [q.queryKey, q.state]),
      ),
    ).not.toContain("private-");
    if (html) {
      expect(screen.queryByText("Dismiss")).toBeNull();
      fetch.mockResolvedValueOnce(Response.json({ code: "large" }, { status: 413 }));
      await click("Retry");
      await screen.findByText(/exceeds the upload limit/);
      const keys = fetch.mock.calls.map(([, init]) =>
        new Headers(init?.headers).get("Idempotency-Key"),
      );
      expect(keys[0]).toBeTruthy();
      expect(keys[1]).toBe(keys[0]);
    }
    expect(screen.queryByText("Retry")).toBeNull();
    await click("Dismiss");
    show(<PrivateCommands>{null}</PrivateCommands>);
    show(panel);
    await screen.findByText("Send file");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(html ? 2 : 1);
  },
);

it("limits rejection feedback to the affected project and category and shares dismissal", async () => {
  const history = { version: 1, versions: [item] };
  const view = (projectId: string, duplicate = false) => {
    const props = { employee, office: { ...office, coordinator: true }, scope: "scope", projectId };
    return (
      <PrivateCommands>
        <Documents {...props} />
        {duplicate && <Documents {...props} billingOnly />}
      </PrivateCommands>
    );
  };
  const { client, fetch, show } = start(
    [history, { version: 1, versions: [] }, { version: 1, versions: [] }, history, history],
    view(project),
  );
  client.setQueryDefaults(["session"], { gcTime: Infinity });
  client.setQueryData(["session"], employee);
  vi.stubGlobal("confirm", () => true);
  await click("Billing");
  await screen.findByText("Survey");
  const finish = holdResponse(fetch);
  await click("Retire v1");
  await screen.findByText("Saving…");
  await click("Proposal evidence");
  await screen.findByText("No documents in this category.");
  await finish(Response.json({ code: "invalid" }, { status: 422 }));
  expect(screen.queryByRole("alert")).toBeNull();
  show(view("00000000-0000-4000-8000-000000000002"));
  await click("Billing");
  await screen.findByText("Survey");
  expect(screen.queryByRole("alert")).toBeNull();
  show(view(project, true));
  await waitFor(() => expect(screen.getAllByText(/Unable to save/)).toHaveLength(2));
  fireEvent.click(screen.getAllByRole("button", { name: "Dismiss" })[1]!);
  expect(screen.queryAllByRole("alert")).toHaveLength(0);
  expect(fetch.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it.each(["access loss", "grant refresh", "sign out", "replacement"])(
  "forgets a delayed storage rejection after %s",
  async (reason) => {
    const me = { ...employee, storageAdmin: true };
    const initial = { ...storage, backends: [source] };
    const { client, fetch } = start([me, initial, initial]);
    await click("Manage storage");
    await screen.findByText("Archive");
    const finish = holdResponse(fetch);
    await click("Check connection");
    await screen.findByText("Saving…");
    await click("Close settings");
    await finish(Response.json({ code: "invalid" }, { status: 422 }));
    await click("Manage storage");
    await screen.findByText(/Unable to save/);
    expect(fetch.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
    if (reason === "grant refresh") {
      await click("Close settings");
      client.setQueryData(["session"], { ...me, storageAdmin: false });
      await waitFor(() => expect(screen.queryByText("Manage storage")).toBeNull());
      client.setQueryData(["session"], me);
    } else if (reason === "sign out") {
      fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
      await click("Sign out");
      await screen.findByText("Welcome back");
      client.setQueryData(["session"], { ...me, csrfToken: "replacement" });
    } else {
      if (reason === "access loss") {
        fetch.mockResolvedValueOnce(Response.json({ code: "denied" }, { status: 403 }));
        await click("Refresh");
        await screen.findByText(/records are unavailable/);
      } else {
        fetch.mockResolvedValueOnce(Response.json({ id: source.id, version: 6 }));
        fetch.mockResolvedValueOnce(Response.json({ ...initial, version: 6 }));
        await click("Check connection");
        await screen.findByText("Saved.");
      }
      await click("Close settings");
    }
    fetch.mockResolvedValueOnce(Response.json(initial));
    await click("Manage storage");
    await screen.findByText("Archive");
    expect(screen.queryByRole("alert")).toBeNull();
  },
);
