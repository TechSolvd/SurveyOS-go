import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "../App";

const office = {
  id: "north",
  name: "North",
  permissions: ["dashboard.read"],
  timeZone: "America/New_York",
};
const employee = {
  userId: "ada",
  staffId: "staff",
  csrfToken: "token",
  displayName: "Ada",
  offices: [office],
};
const job = {
  id: "alpha",
  jobNumber: "260001",
  clientName: "Marker",
  name: "Bay",
  siteAddress: "Test Lane",
  stage: "quote",
  service: "Boundary",
  version: 3,
  held: false,
  openTasks: 2,
  createdAt: "2026-01-01T17:00:00Z",
  stageEnteredAt: "2026-01-04T18:00:00Z",
};
const home = {
  officeId: office.id,
  asOf: "2026-01-05T16:00:00Z",
  overdue: 1,
  dueNow: 0,
  upcoming: 1,
  recent: [],
  total: 2,
  rows: [job],
  nextCursor: "second",
};
const detail = {
  job,
  assignments: [],
  history: [],
  tasks: [
    { id: "task", title: "Check plats", status: "open", assigneeId: "staff" },
    { id: "other", title: "Review", status: "open", assigneeId: "other" },
  ],
};
function start(...responses: unknown[]) {
  const read = vi.fn(async (_url: string, _options?: RequestInit) => {
    const item = responses.shift();
    if (!item) throw Error("Unexpected request");
    return item instanceof Response ? item : Response.json(item);
  });
  vi.stubGlobal("fetch", read);
  render(
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })}
    >
      <App />
    </QueryClientProvider>,
  );
  return read;
}
const failure = (status: number) =>
  Response.json({ code: "failed", requestId: "case" }, { status });
const click = async (name: RegExp) => fireEvent.click(await screen.findByRole("button", { name }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
it("paginates and resets position when filtering without exposing private search in the route", async () => {
  const read = start(
    employee,
    home,
    { ...home, rows: [{ ...job, jobNumber: "260002" }], nextCursor: undefined },
    { ...home, total: 0, rows: [], nextCursor: undefined },
  );
  await click(/^next$/i);
  await screen.findByText("260002");
  expect(read.mock.calls[2]?.[0]).toContain("cursor=second");
  fireEvent.change(screen.getByLabelText("Search jobs"), { target: { value: "Private" } });
  await click(/^search$/i);
  await screen.findByText(/no matching jobs/i);
  expect(read.mock.calls[3]?.[0]).toContain("q=Private");
  expect(read.mock.calls[3]?.[0]).not.toContain("cursor=");
  expect(location.href).not.toContain("Private");
});
it("limits completion to own tasks and repeats the original command on an uncertain result", async () => {
  const read = start(
    employee,
    home,
    { id: job.id, version: 3 },
    detail,
    failure(503),
    failure(401),
  );
  await click(/260001/);
  await screen.findByText("Check plats");
  expect(screen.queryByRole("button", { name: /clients/i })).toBeNull();
  expect(screen.getAllByRole("button", { name: /complete/i })).toHaveLength(1);
  await click(/complete/i);
  await click(/retry/i);
  await screen.findByText("Welcome back");
  const first = read.mock.calls[4]!;
  const headers = new Headers(first[1]?.headers);
  expect(first[0]).toContain("task.status");
  expect(headers.get("If-Match")).toBe('"3"');
  expect(headers.get("X-CSRF-Token")).toBe("token");
  expect(headers.get("Idempotency-Key")).toMatch(/^[a-f0-9-]{36}$/);
  expect(JSON.parse(first[1]?.body as string)).toEqual({
    id: "alpha",
    childId: "task",
    input: { status: "done" },
  });
  expect(read.mock.calls[5]).toEqual(first);
});

const coordinator = { ...employee, offices: [{ ...office, coordinator: true }] };
const record = {
  id: "marker",
  kind: "organization",
  name: "Marker",
  version: 4,
  billingAddress: "Test Site",
  contacts: [],
  archived: false,
};
it("keeps the draft separate from refreshed client values and requires explicit conflict resolution", async () => {
  const read = start(
    coordinator,
    home,
    { rows: [record] },
    failure(412),
    { rows: [{ ...record, version: 5, billingAddress: "Latest site" }] },
    failure(401),
  );
  await click(/^clients$/i);
  await click(/^edit client$/i);
  fireEvent.change(screen.getByLabelText("Billing address"), { target: { value: "My draft" } });
  await click(/^save client$/i);
  await screen.findByText(/Latest site/);
  expect(screen.getByDisplayValue("My draft")).toBeDefined();
  expect(screen.getByRole("button", { name: "Save client" }).hasAttribute("disabled")).toBe(true);
  await click(/apply my draft to version 5/i);
  await click(/^save client$/i);
  await screen.findByText("Welcome back");
  const before = new Headers(read.mock.calls[3]?.[1]?.headers);
  const after = new Headers(read.mock.calls[5]?.[1]?.headers);
  expect(before.get("If-Match")).toBe('"4"');
  expect(after.get("If-Match")).toBe('"5"');
  expect(after.get("Idempotency-Key")).not.toBe(before.get("Idempotency-Key"));
});
it("clears client information on a denied write", async () => {
  start(coordinator, home, { rows: [record] }, failure(403));
  await click(/^clients$/i);
  await click(/^edit client$/i);
  await click(/^save client$/i);
  await screen.findByText("No dashboard access");
  expect(screen.queryByText("Marker")).toBeNull();
});

it("returns to the same job and search on the second page after viewing details", async () => {
  const next = { ...home, nextCursor: undefined, rows: [{ ...job, jobNumber: "260002" }] };
  const read = start(employee, home, home, next, { id: job.id, version: 3 }, detail, next);
  fireEvent.change(await screen.findByLabelText("Search jobs"), { target: { value: "Marker" } });
  await click(/^search$/i);
  await click(/^next$/i);
  await click(/260002/);
  await screen.findByText("Check plats");
  await click(/back to results/i);
  const jobButton = await screen.findByRole("button", { name: /260002/ });
  expect(document.activeElement).toBe(jobButton);
  expect(read.mock.calls[6]?.[0]).toContain("q=Marker");
  expect(read.mock.calls[6]?.[0]).toContain("cursor=second");
  expect(screen.getByDisplayValue("Marker")).toBeDefined();
});

it("searches before client creation and omits contact fields that are unavailable", async () => {
  const read = start(coordinator, home, { rows: [record] }, { rows: [record] }, failure(401));
  await click(/^clients$/i);
  expect(screen.queryByRole("button", { name: "New client" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Search clients"), { target: { value: "Marker" } });
  await click(/^search$/i);
  await screen.findByRole("button", { name: "New client" });
  await click(/^add contact$/i);
  fireEvent.change(screen.getByLabelText("Contact name"), { target: { value: "Ada Test" } });
  await click(/^create contact$/i);
  await screen.findByRole("alert");
  fireEvent.change(screen.getByLabelText("Email"), { target: { value: "ada@example.test" } });
  fireEvent.click(screen.getByLabelText("Primary contact"));
  await click(/^create contact$/i);
  await screen.findByText("Welcome back");
  expect(read.mock.calls[4]?.[0]).toContain("contact.create");
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({
    id: record.id,
    input: { name: "Ada Test", email: "ada@example.test", primary: true },
  });
});

it("refreshes the queue when a job disappears before recording a view", async () => {
  start(employee, home, failure(404), { ...home, rows: [], total: 0 });
  await click(/260001/);
  await screen.findByText(/record or selection is unavailable/i);
  expect(screen.queryByText("No dashboard access")).toBeNull();
});
it("keeps office navigation when detail becomes unavailable after recording a view", async () => {
  start(employee, home, { id: job.id, version: 3 }, failure(404), home);
  await click(/260001/);
  await screen.findByText(/record is unavailable/i);
  await click(/back to results/i);
  await screen.findByText("260001");
});
it("retains a client draft when a selection disappears", async () => {
  start(coordinator, home, { rows: [record] }, failure(404), { rows: [record] });
  await click(/^clients$/i);
  await click(/^edit client$/i);
  fireEvent.change(screen.getByLabelText("Billing address"), { target: { value: "My draft" } });
  await click(/^save client$/i);
  await screen.findByText(/record or selection is unavailable/i);
  expect(screen.getByDisplayValue("My draft")).toBeDefined();
});

it("reuses the same key after a lost response and a return to the directory", async () => {
  const read = start(
    coordinator,
    home,
    { rows: [record] },
    failure(503),
    home,
    { rows: [{ ...record, version: 5 }] },
    failure(401),
  );
  await click(/^clients$/i);
  await click(/^edit client$/i);
  await click(/^save client$/i);
  await screen.findByText(/Outcome unknown/);
  await click(/^jobs$/i);
  await screen.findByText("260001");
  await click(/^clients$/i);
  await click(/^edit client$/i);
  await click(/^save client$/i);
  await screen.findByText("Welcome back");
  expect(read.mock.calls[6]).toEqual(read.mock.calls[3]);
});

it("replays a lost child create with its original version after refreshing the parent", async () => {
  const read = start(
    coordinator,
    home,
    { rows: [record] },
    failure(503),
    home,
    { rows: [{ ...record, version: 5 }] },
    failure(401),
  );
  async function add() {
    await click(/^clients$/i);
    await click(/^add contact$/i);
    fireEvent.change(screen.getByLabelText("Contact name"), { target: { value: "Sam" } });
    fireEvent.change(screen.getByLabelText("Phone"), { target: { value: "555" } });
    await click(/^create contact$/i);
  }
  await add();
  await screen.findByText(/Outcome unknown/);
  await click(/^jobs$/i);
  await screen.findByText("260001");
  await add();
  await screen.findByText("Welcome back");
  expect(new Headers(read.mock.calls[6]?.[1]?.headers).get("If-Match")).toBe('"4"');
  expect(read.mock.calls[6]).toEqual(read.mock.calls[3]);
});

it("stops a suspended tab from retrying beyond the replay window", async () => {
  const read = start(coordinator, home, { rows: [record] }, failure(503));
  await click(/^clients$/i);
  await click(/^edit client$/i);
  await click(/^save client$/i);
  await screen.findByText(/Outcome unknown/);
  const now = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 86400000);
  try {
    await click(/^retry$/i);
    await screen.findByText(/Retry window closed/);
    expect(read).toHaveBeenCalledTimes(4);
  } finally {
    now.mockRestore();
  }
});
