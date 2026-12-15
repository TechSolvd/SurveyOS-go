import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "./App";

const north = {
  id: "00000000-0000-4000-8000-000000000001",
  name: "North",
  permissions: ["dashboard.read"],
};
const south = { ...north, id: "00000000-0000-4000-8000-000000000002", name: "South" };
const employee = {
  userId: "00000000-0000-4000-8000-000000000003",
  displayName: "Ada Test",
  csrfToken: "session-bound",
  offices: [north],
};
const home = { officeId: north.id, asOf: "2026-01-15T15:00:00Z", total: 0, rows: [] };
const failure = (status: number) =>
  Response.json({ code: "denied", requestId: "case-7" }, { status });

function start(...responses: Response[]) {
  const request = vi.fn(async (_url: string, _options?: RequestInit) => {
    const reply = responses.shift();
    if (!reply) throw new Error("Unexpected request");
    return reply;
  });
  vi.stubGlobal("fetch", request);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  return { request, client };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("starts sign-in on the server without selecting an office", async () => {
  const { request } = start(failure(401));
  expect((await screen.findByRole("link", { name: /sign in/i })).getAttribute("href")).toBe(
    "/auth/login",
  );
  expect(request).toHaveBeenCalledTimes(1);
});

it("shows real emptiness and clears private data after a CSRF-protected sign-out", async () => {
  const { request, client } = start(
    Response.json(employee),
    Response.json(home),
    new Response(null, { status: 204 }),
  );
  await screen.findByText(/no assigned work/i);
  expect(request.mock.calls[1]?.[0]).toBe("/api/v1/dashboard?officeId=" + north.id);
  fireEvent.click(screen.getByRole("button", { name: /sign out/i }));
  await screen.findByRole("link", { name: /sign in/i });
  const [path, options] = request.mock.calls[2]!;
  expect(path).toBe("/api/v1/logout");
  expect(options?.method).toBe("POST");
  expect(new Headers(options?.headers).get("X-CSRF-Token")).toBe(employee.csrfToken);
  expect(screen.queryByText(employee.displayName)).toBeNull();
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain(employee.csrfToken);
  expect(request).toHaveBeenCalledTimes(3);
});

it("requires an explicit office choice and hides work when switching to administrative access", async () => {
  const { request } = start(
    Response.json({ ...employee, offices: [north, { ...south, permissions: ["grants.manage"] }] }),
    Response.json(home),
  );
  const offices = await screen.findByRole("combobox", { name: /office/i });
  expect(request).toHaveBeenCalledTimes(1);
  fireEvent.change(offices, { target: { value: north.id } });
  await screen.findByText(/no assigned work/i);
  fireEvent.change(offices, { target: { value: south.id } });
  await screen.findByText(/no dashboard access/i);
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("removes employee data when dashboard authorization expires", async () => {
  const { client } = start(Response.json(employee), failure(401));
  await screen.findByRole("link", { name: /sign in/i });
  expect(screen.queryByText(employee.displayName)).toBeNull();
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain(employee.csrfToken);
});

it("keeps a failed request distinct from an empty office and supports retry", async () => {
  const { request } = start(Response.json(employee), failure(503), Response.json(home));
  fireEvent.click(await screen.findByRole("button", { name: /retry/i }));
  await screen.findByText(/no assigned work/i);
  expect(request).toHaveBeenCalledTimes(3);
});

it("does not treat a denied office as empty", async () => {
  const { request } = start(Response.json(employee), failure(403));
  await screen.findByText(/no dashboard access/i);
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("does not render the previous principal's data on a session change", async () => {
  const { client } = start(
    Response.json(employee),
    Response.json(home),
    Response.json({
      ...employee,
      userId: "00000000-0000-4000-8000-000000000004",
      displayName: "Dee Test",
      csrfToken: "other",
      offices: [],
    }),
  );
  await screen.findByText(/no assigned work/i);
  await client.invalidateQueries({ queryKey: ["session"] });
  await screen.findByText("Dee Test");
  await waitFor(() => expect(JSON.stringify(client.getQueriesData({}))).not.toContain(north.id));
  expect(screen.queryByText(employee.displayName)).toBeNull();
});

it("requires a confirmed sign-out before discarding a current session", async () => {
  const { request } = start(
    Response.json(employee),
    Response.json(home),
    failure(503),
    new Response(null, { status: 204 }),
  );
  await screen.findByText(/no assigned work/i);
  const signOut = screen.getByRole("button", { name: "Sign out" });
  fireEvent.click(signOut);
  await screen.findByText(/sign out failed/i);
  expect(screen.getByText(employee.displayName)).toBeDefined();
  expect(request).toHaveBeenCalledTimes(3);
  fireEvent.click(signOut);
  await screen.findByRole("link", { name: "Sign in" });
  expect(request).toHaveBeenCalledTimes(4);
});

it("rejects a mismatched office response and never renders it as empty work", async () => {
  start(Response.json(employee), Response.json({ ...home, officeId: south.id }));
  await screen.findByRole("alert");
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
});

const admin = { ...employee, offices: [{ ...north, permissions: ["grants.manage"] }] };
const member = {
  staffId: "00000000-0000-4000-8000-000000000007",
  displayName: "Cal Test",
  version: 7,
  ended: false,
  roles: ["employee"],
};
const members = () => Response.json([member]);
const click = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
async function editRoles() {
  await click("Manage roles");
  await click("Edit Cal Test");
}

it("keeps administrative permissions in their own office and restricts the audit projection", async () => {
  const { request } = start(
    Response.json({
      ...employee,
      offices: [admin.offices[0], { ...south, permissions: ["audit.read"] }],
    }),
    members(),
    Response.json([
      {
        id: "event",
        occurredAt: "2026-01-15T15:00:00Z",
        action: "session.revoked",
        outcome: "success",
        extra: "hidden field",
      },
    ]),
  );
  const offices = await screen.findByRole("combobox", { name: /office/i });
  fireEvent.change(offices, { target: { value: north.id } });
  await click("Manage roles");
  await screen.findByText("Cal Test");
  expect(screen.queryByText("Audit history")).toBeNull();
  fireEvent.change(offices, { target: { value: south.id } });
  await click("Audit history");
  await screen.findByText("session.revoked");
  expect(screen.queryByText(/hidden field|Cal Test|Manage roles/)).toBeNull();
  expect(request.mock.calls.map(([path]) => path)).toEqual([
    "/api/v1/me",
    "/api/v1/members?officeId=" + north.id,
    "/api/v1/audit?officeId=" + south.id,
  ]);
});

it("confirms membership termination and revalidates the session after a write", async () => {
  const { request } = start(
    Response.json(admin),
    members(),
    Response.json({ version: 8 }),
    failure(401),
  );
  await editRoles();
  fireEvent.click(screen.getByLabelText("Employee"));
  await click("End membership");
  expect(request).toHaveBeenCalledTimes(2);
  await click("Confirm end membership");
  await screen.findByRole("link", { name: "Sign in" });
  expect(request.mock.calls[2]?.[1]?.body).toBe('{"roles":[]}');
  expect(screen.queryByText("Cal Test")).toBeNull();
});

it("preserves the exact role command and key on retry after an uncertain result", async () => {
  const { request } = start(
    Response.json(admin),
    members(),
    failure(503),
    Response.json({ version: 8 }),
    Response.json(admin),
    Response.json([{ ...member, version: 8, roles: ["employee", "billing"] }]),
  );
  await editRoles();
  fireEvent.click(screen.getByLabelText("Billing"));
  await click("Save roles");
  await click("Retry update");
  await screen.findByText("Roles updated");
  const [url, init] = request.mock.calls[2]!;
  expect(url).toBe(`/api/v1/offices/${north.id}/members/${member.staffId}/roles`);
  expect(init?.method).toBe("PUT");
  const headers = new Headers(init?.headers);
  expect(headers.get("x-csrf-token")).toBe(admin.csrfToken);
  expect(headers.get("if-match")).toBe('"7"');
  expect(headers.get("idempotency-key")).toMatch(/^[0-9a-f-]{36}$/);
  expect(init?.body).toBe(JSON.stringify({ roles: ["employee", "billing"] }));
  expect(request.mock.calls[3]).toEqual(request.mock.calls[2]);
});

it.each([409, 412])(
  "keeps the draft intact after a %s conflict and requires explicit review",
  async (status) => {
    const { request } = start(
      Response.json(admin),
      members(),
      failure(status),
      Response.json([{ ...member, roles: ["coordinator"], version: 8 }]),
    );
    await editRoles();
    fireEvent.click(screen.getByLabelText("Billing"));
    await click("Save roles");
    await screen.findByRole("alert");
    expect((screen.getByLabelText("Billing") as HTMLInputElement).checked).toBe(true);
    expect(request).toHaveBeenCalledTimes(3);
    await click("Review latest roles");
    await screen.findByText(/Current roles: Coordinator/);
    expect((screen.getByLabelText("Billing") as HTMLInputElement).checked).toBe(true);
    expect(request.mock.calls[3]?.[0]).toBe("/api/v1/members?officeId=" + north.id);
  },
);

it("shows a forbidden change without implying it succeeded", async () => {
  const { request } = start(Response.json(admin), members(), failure(403));
  await editRoles();
  fireEvent.click(screen.getByLabelText("Administrator"));
  await click("Save roles");
  await screen.findByRole("alert");
  expect(screen.queryByText("Roles updated")).toBeNull();
  expect(screen.queryByText(member.displayName)).toBeNull();
  expect(request).toHaveBeenCalledTimes(3);
});

it("discards membership data after session expiry while editing", async () => {
  const { client } = start(Response.json(admin), members(), failure(401));
  await editRoles();
  fireEvent.click(screen.getByLabelText("Auditor"));
  await click("Save roles");
  await screen.findByRole("link", { name: "Sign in" });
  await waitFor(() =>
    expect(JSON.stringify(client.getQueriesData({}))).not.toContain(member.staffId),
  );
});

it.each(["members", "session"])("keeps the retry key across a failed %s refresh", async (key) => {
  const { client, request } = start(
    Response.json(admin),
    members(),
    failure(503),
    failure(503),
    Response.json({ version: 8 }),
    Response.json(admin),
    members(),
  );
  await editRoles();
  fireEvent.click(screen.getByLabelText("Billing"));
  await click("Save roles");
  await screen.findByRole("button", { name: "Retry update" });
  await client.refetchQueries({ queryKey: [key] });
  await screen.findByText(/Refresh failed/);
  await click("Retry update");
  await screen.findByText("Roles updated");
  expect(request.mock.calls[4]).toEqual(request.mock.calls[2]);
});

it("can end a provisioned membership before its first grant", async () => {
  const { request } = start(
    Response.json(admin),
    Response.json([{ ...member, ended: false, roles: [] }]),
    Response.json({ version: 8 }),
    Response.json(admin),
    Response.json([{ ...member, ended: true, version: 8, roles: [] }]),
  );
  await editRoles();
  await click("End membership");
  await click("Confirm end membership");
  await screen.findByText("Membership ended");
  expect(request.mock.calls[2]?.[1]?.body).toBe('{"roles":[]}');
  await click("Edit Cal Test");
  const end = await screen.findByRole("button", { name: "End membership" });
  expect((end as HTMLButtonElement).disabled).toBe(true);
});

it("keeps the original key when a retry is throttled", async () => {
  const { request } = start(
    Response.json(admin),
    members(),
    failure(503),
    Response.json({}, { status: 429, headers: { "Retry-After": "1" } }),
    Response.json({ version: 8 }),
    Response.json(admin),
    members(),
  );
  await editRoles();
  fireEvent.click(screen.getByLabelText("Billing"));
  await click("Save roles");
  await click("Retry update");
  await screen.findByText(/Please wait/);
  const retry = await screen.findByRole("button", { name: "Retry update" });
  expect((retry as HTMLButtonElement).disabled).toBe(true);
  await waitFor(() => expect((retry as HTMLButtonElement).disabled).toBe(false), { timeout: 2500 });
  fireEvent.click(retry);
  await screen.findByText("Roles updated");
  expect(request.mock.calls[4]).toEqual(request.mock.calls[2]);
});

it.each([
  ["logout", "another"],
  ["roles", "another"],
  ["logout", admin.userId],
  ["roles", admin.userId],
])("ignores a stale %s completion after a session change to %s", async (kind, userId) => {
  const { client, request } = start(Response.json(admin), members());
  await screen.findByText(admin.displayName);
  if (kind === "roles") {
    await editRoles();
    fireEvent.click(screen.getByLabelText("Billing"));
  }
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  request.mockImplementationOnce(() => pending);
  await click(kind === "roles" ? "Save roles" : "Sign out");
  await waitFor(() => expect(client.isMutating()).toBe(1));
  const next = { ...admin, userId, displayName: "Next Test", csrfToken: "next" };
  client.setQueryData(["session"], next);
  await screen.findByText(next.displayName);
  finish(kind === "roles" ? failure(401) : new Response(null, { status: 204 }));
  await waitFor(() => expect(client.isMutating()).toBe(0));
  expect(client.getQueryData(["session"])).toEqual(next);
});

it("reloads members after abandoning an uncertain save", async () => {
  const { request } = start(
    Response.json(admin),
    members(),
    failure(503),
    Response.json([{ ...member, roles: ["billing"], version: 8 }]),
  );
  await editRoles();
  fireEvent.click(screen.getByLabelText("Billing"));
  await click("Save roles");
  await screen.findByRole("button", { name: "Retry update" });
  await click("Cancel");
  await screen.findByText("Billing");
  expect(request.mock.calls.at(-1)?.[0]).toBe("/api/v1/members?officeId=" + north.id);
});

it("does not reuse a cached dashboard denial after same-user sign-in", async () => {
  const { client } = start(Response.json(admin), Response.json(home));
  await screen.findByText(admin.displayName);
  client.setQueryData(["dashboard", admin.userId, north.id], 401);
  client.setQueryData(["session"], { ...employee, csrfToken: "renewed" });
  await screen.findByText(/no assigned work/i);
  expect(client.getQueryData(["session"])).not.toBeNull();
});
