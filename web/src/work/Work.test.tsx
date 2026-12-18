import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
  stage: "research",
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
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  return Object.assign(read, {
    refreshLeads: () =>
      act(async () =>
        client.invalidateQueries({ predicate: (query) => query.queryKey.includes("leads") }),
      ),
  });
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

const inquiry = {
  prospectName: "Sam Example",
  service: "Boundary",
  email: "sam@example.test",
  siteAddress: "Test Lane",
};
const lead = {
  ...inquiry,
  id: "lead",
  priority: "high",
  status: "qualified",
  version: 5,
  createdAt: home.asOf,
  originalInquiry: { ...inquiry, prospectName: "Original inquiry" },
  followups: [],
  nextFollowupAt: home.asOf,
};
const reminderHome = { ...home, dueLeadCount: 1, leadReminders: [lead] };
const queue = { rows: [lead], asOf: home.asOf, total: 1 };
it("hides lead reminders and navigation from staff without coordinator access", async () => {
  start(employee, reminderHome);
  await screen.findByText("260001");
  expect(screen.queryByText(lead.prospectName)).toBeNull();
  expect(screen.queryByRole("button", { name: /leads/i })).toBeNull();
});
it("opens the due queue and records a dated attempt with no new reminder", async () => {
  const read = start(coordinator, reminderHome, queue, failure(401));
  await click(/^view due leads$/i);
  await click(/^record attempt$/i);
  expect(read.mock.calls[2]?.[0]).toContain("queue=due");
  fireEvent.change(screen.getByLabelText("Channel"), { target: { value: "Phone" } });
  fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "Reached" } });
  fireEvent.change(screen.getByLabelText(/attempt time/i), {
    target: { value: "2026-01-05T10:00" },
  });
  await click(/^save attempt$/i);
  await screen.findByText("Welcome back");
  expect(read.mock.calls[3]?.[0]).toContain("lead.followup");
  expect(JSON.parse(read.mock.calls[3]?.[1]?.body as string)).toEqual({
    id: lead.id,
    input: { channel: "Phone", outcome: "Reached", happenedAt: "2026-01-05T15:00:00.000Z" },
  });
});
it("bounds the initial client search without splitting a Unicode code point", async () => {
  const company = "𐍈".repeat(201);
  start(coordinator, home, { ...queue, rows: [{ ...lead, company }] }, { rows: [] });
  await click(/^leads$/i);
  await click(/^convert lead$/i);
  expect(screen.getByDisplayValue("𐍈".repeat(200))).toBeTruthy();
});

it("rejects oversized manual client searches and accepts 200 Unicode code points", async () => {
  const read = start(coordinator, home, queue, { rows: [] }, { rows: [record] });
  await click(/^leads$/i);
  await click(/^convert lead$/i);
  const input = await screen.findByLabelText("Search clients");
  const query = "界".repeat(198) + "ab";
  fireEvent.change(input, { target: { value: query + "c" } });
  await click(/^search$/i);
  await screen.findByText(/200 search characters/);
  expect(read.mock.calls.filter(([path]) => path.includes("/clients?"))).toHaveLength(1);
  fireEvent.change(input, { target: { value: query } });
  await click(/^search$/i);
  await screen.findByLabelText(/Marker/);
  expect(screen.queryByText(/200 search characters/)).toBeNull();
  expect(new URL(read.mock.calls.at(-1)![0], "https://example.invalid").searchParams.get("q")).toBe(
    query,
  );
});

it("converts a qualified lead once and opens the returned direct project after a retry", async () => {
  const read = start(
    coordinator,
    home,
    queue,
    { rows: [record, { ...record, id: "archived", name: "Old Co", archived: true }] },
    failure(503),
    Response.json({ id: job.id, version: 1 }, { status: 201 }),
    detail,
  );
  await click(/^leads$/i);
  await click(/^convert lead$/i);
  fireEvent.click(await screen.findByLabelText(/Marker/));
  expect(screen.queryByText(/Old Co/)).toBeNull();
  fireEvent.change(screen.getByLabelText("Job name"), { target: { value: job.name } });
  fireEvent.change(screen.getByLabelText("Number format"), { target: { value: "direct" } });
  await click(/^create project$/i);
  await click(/^retry$/i);
  await screen.findByText("Check plats");
  expect(read.mock.calls[4]?.[0]).toContain("lead.convert");
  expect(new Headers(read.mock.calls[4]?.[1]?.headers).get("If-Match")).toBe('"5"');
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({
    id: lead.id,
    input: { name: job.name, proposal: false, clientId: record.id },
  });
  expect(read.mock.calls[5]).toEqual(read.mock.calls[4]);
});
it("refreshes the active queue when a conversion finishes after navigation", async () => {
  const read = start(coordinator, home, queue, { rows: [record] }, home, queue, {
    ...queue,
    total: 0,
    rows: [],
  });
  await click(/^leads$/i);
  await click(/^convert lead$/i);
  fireEvent.click(await screen.findByLabelText(/Marker/));
  fireEvent.change(screen.getByLabelText("Job name"), { target: { value: job.name } });
  fireEvent.change(screen.getByLabelText("Number format"), { target: { value: "direct" } });
  let finish!: (value: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  read.mockImplementationOnce(() => pending);
  await click(/^create project$/i);
  await screen.findByText("Saving…");
  await click(/^jobs$/i);
  await screen.findByText(job.name);
  await click(/^leads$/i);
  await screen.findByRole("button", { name: /^convert lead$/i });
  finish(Response.json({ id: job.id, version: 1 }, { status: 201 }));
  await screen.findByText("No leads on this page.");
});

it("presents lost leads as read-only except archive and retains attempt history", async () => {
  const lost = {
    ...lead,
    status: "lost",
    nextFollowupAt: undefined,
    followups: [
      {
        id: "call",
        channel: "Phone",
        outcome: "Left message",
        staffId: "staff",
        displayName: "Ada Test",
        happenedAt: home.asOf,
      },
    ],
  };
  const read = start(coordinator, home, queue, { ...queue, rows: [lost] }, failure(401));
  await click(/^leads$/i);
  await click(/^terminal$/i);
  await screen.findByText(/Left message/);
  expect(
    screen.queryByRole("button", { name: /edit lead|convert lead|record attempt/i }),
  ).toBeNull();
  await click(/^archive lead$/i);
  await click(/^confirm archive$/i);
  await screen.findByText("Welcome back");
  expect(read.mock.calls[4]?.[0]).toContain("lead.archive");
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({ id: lead.id, input: {} });
});

it("blocks conversion after a stale record loses qualification and allows a fresh edit", async () => {
  const read = start(
    coordinator,
    home,
    queue,
    { rows: [record] },
    failure(412),
    { ...queue, rows: [{ ...lead, status: "needs_details", version: 6 }] },
    { rows: [record] },
    [],
  );
  await click(/^leads$/i);
  await click(/^convert lead$/i);
  fireEvent.click(await screen.findByLabelText(/Marker/));
  fireEvent.change(screen.getByLabelText("Job name"), { target: { value: "Project draft" } });
  fireEvent.change(screen.getByLabelText("Number format"), { target: { value: "proposal" } });
  await click(/^create project$/i);
  await screen.findByText(/no longer qualified/i);
  expect(screen.getByDisplayValue("Project draft")).toBeDefined();
  const submit = screen.getByRole("button", { name: "Create project" });
  expect(submit.matches(":disabled")).toBe(true);
  fireEvent.submit(submit.closest("form")!);
  await click(/^cancel$/i);
  await click(/^edit lead$/i);
  await screen.findByLabelText("Prospect name");
  expect(read.mock.calls.filter(([path]) => path.includes("lead.convert"))).toHaveLength(1);
});
it("resets lead pagination across queues and never archives an open lead", async () => {
  const read = start(
    coordinator,
    home,
    { ...queue, nextCursor: "second" },
    { ...queue, rows: [{ ...lead, prospectName: "Second Page" }] },
    { ...queue, rows: [], total: 0 },
  );
  await click(/^leads$/i);
  await click(/^next$/i);
  await screen.findByText("Second Page");
  expect(screen.queryByRole("button", { name: /archive lead/i })).toBeNull();
  expect(read.mock.calls[3]?.[0]).toContain("cursor=second");
  await click(/^archived$/i);
  await screen.findByText(/no leads on this page/i);
  expect(read.mock.calls[4]?.[0]).toContain("queue=archived");
  expect(read.mock.calls[4]?.[0]).not.toContain("cursor=");
});

it("opens the standard queue from the dashboard due shortcut", async () => {
  const read = start(coordinator, reminderHome, queue, { ...queue, total: 0, rows: [] });
  await click(/^view due leads$/i);
  await screen.findByText(/1 due/);
  await click(/^leads$/i);
  await screen.findByText(/0 open/);
  expect(read.mock.calls[3]?.[0]).toContain("queue=open");
});

it("records a chosen occurrence of a repeated office hour", async () => {
  const read = start(coordinator, home, queue, failure(401));
  await click(/^leads$/i);
  await click(/^record attempt$/i);
  fireEvent.change(screen.getByLabelText("Channel"), { target: { value: "Phone" } });
  fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "Called" } });
  for (const year of ["0002", "0020", "0202"]) {
    fireEvent.change(screen.getByLabelText(/attempt time/i), {
      target: { value: year + "-11-01T01:30" },
    });
    expect(screen.getByDisplayValue("Called")).toBeTruthy();
  }
  fireEvent.change(screen.getByLabelText(/attempt time/i), {
    target: { value: "2026-11-01T01:30" },
  });
  fireEvent.change(screen.getByLabelText(/which occurrence/i), {
    target: { value: "2026-11-01T06:30:00.000Z" },
  });
  fireEvent.change(screen.getByLabelText(/^Next contact/i), {
    target: { value: "2026-11-01T01:55" },
  });
  fireEvent.change(screen.getByLabelText(/which occurrence for next contact/i), {
    target: { value: "2026-11-01T06:55:00.000Z" },
  });
  await click(/^save attempt$/i);
  await screen.findByText("Welcome back");
  expect(JSON.parse(read.mock.calls[3]?.[1]?.body as string).input.nextFollowupAt).toBe(
    "2026-11-01T06:55:00.000Z",
  );
  expect(JSON.parse(read.mock.calls[3]?.[1]?.body as string).input.happenedAt).toBe(
    "2026-11-01T06:30:00.000Z",
  );
});

it("keeps the attempt draft and conflict when another coordinator clears a due reminder", async () => {
  const read = start(coordinator, reminderHome, queue, failure(412), {
    ...queue,
    total: 0,
    rows: [],
  });
  await click(/^view due leads$/i);
  await click(/^record attempt$/i);
  fireEvent.change(screen.getByLabelText("Channel"), { target: { value: "Phone" } });
  fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "Draft outcome" } });
  await click(/^save attempt$/i);
  await screen.findByText("No leads on this page.");
  expect(screen.getByDisplayValue("Draft outcome")).toBeDefined();
  await screen.findByText(/Conflict\./);
  expect(screen.getByText(/left this queue/i)).toBeDefined();
  const save = screen.getByRole("button", { name: "Save attempt" });
  expect(save.matches(":disabled")).toBe(true);
  fireEvent.submit(save.closest("form")!);
  expect(read.mock.calls.filter(([url]) => url.endsWith("lead.followup"))).toHaveLength(1);
  await click(/^cancel$/i);
  expect(screen.queryByText(/left this queue/i)).toBeNull();
});

it("retains the draft across background page removal, blocks a terminal lead and clears it on revocation", async () => {
  const read = start(
    coordinator,
    home,
    queue,
    [],
    { ...queue, rows: [{ ...lead, id: "other", prospectName: "Another lead" }] },
    { ...queue, rows: [{ ...lead, prospectName: "Updated prospect", version: 6 }] },
    { ...queue, rows: [{ ...lead, status: "lost", version: 7 }] },
    failure(403),
  );
  await click(/^leads$/i);
  await click(/^edit lead$/i);
  fireEvent.change(await screen.findByLabelText("Notes"), { target: { value: "Unsent notes" } });
  await read.refreshLeads();
  await screen.findByText("Another lead");
  expect(screen.getByDisplayValue("Unsent notes")).toBeDefined();
  expect(screen.getByRole("button", { name: "Save lead" }).matches(":disabled")).toBe(true);
  await read.refreshLeads();
  await screen.findByText("Updated prospect");
  expect(screen.getByRole("button", { name: "Save lead" }).matches(":disabled")).toBe(true);
  await click(/apply my draft to version 6/i);
  expect(screen.getByRole("button", { name: "Save lead" }).matches(":disabled")).toBe(false);
  await read.refreshLeads();
  await screen.findByText("lost");
  expect(screen.getByDisplayValue("Unsent notes")).toBeDefined();
  expect(screen.getByRole("button", { name: "Save lead" }).matches(":disabled")).toBe(true);
  expect(screen.queryByText(/apply my draft/i)).toBeNull();
  await read.refreshLeads();
  await screen.findByText("No dashboard access");
  expect(screen.queryByDisplayValue("Unsent notes")).toBeNull();
  expect(screen.queryByText(lead.prospectName)).toBeNull();
});

const proposalJob = { ...job, jobNumber: "P-260001", stage: "quote" };
const terms = {
  recipient: "Ada Example",
  scope: "Southeast boundary",
  timeline: "Two weeks",
  deliverables: "Plat",
  validUntil: "2026-06-30",
  fee: "975.25",
  deposit: "100",
};
const draft = {
  id: "revision1",
  number: proposalJob.jobNumber,
  revision: 1,
  status: "draft",
  terms,
  createdAt: home.asOf,
};
const quote = { ...detail, job: proposalJob, proposals: [draft] };

it("submits optional initial terms atomically and preserves money precision", async () => {
  const read = start(
    coordinator,
    home,
    { rows: [record] },
    [],
    Response.json({ id: job.id, version: 1 }, { status: 201 }),
    { rows: [record] },
    [],
    quote,
  );
  await click(/^clients$/i);
  await click(/^new project$/i);
  const number = await screen.findByLabelText("Number format");
  fireEvent.change(number, { target: { value: "direct" } });
  expect(screen.queryByLabelText("Include initial proposal draft")).toBeNull();
  fireEvent.change(number, { target: { value: "proposal" } });
  fireEvent.click(screen.getByLabelText("Include initial proposal draft"));
  const form = number.closest("form")!;
  const fill = (name: string, value: string) =>
    fireEvent.change(form.querySelector("[name=" + name + "]")!, { target: { value } });
  fill("name", job.name);
  fill("service", job.service);
  fill("siteAddress", job.siteAddress);
  for (const [name, value] of Object.entries(terms)) fill(name, value);
  fill("deposit", "975.26");
  await click(/^create project$/i);
  await screen.findByText(/deposit cannot exceed/i);
  fill("deposit", "100.001");
  await click(/^create project$/i);
  await screen.findByText(/two decimal places/i);
  expect(read.mock.calls).toHaveLength(4);
  fill("deposit", terms.deposit);
  await click(/^create project$/i);
  await screen.findByText(/Revision 1 · draft/);
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({
    input: {
      clientId: record.id,
      proposal: true,
      name: job.name,
      service: job.service,
      siteAddress: job.siteAddress,
      assignments: [],
      terms,
    },
  });
});

it("keeps proposal terms and stage controls out of the employee workspace", async () => {
  start(employee, home, { id: job.id, version: 3 }, quote);
  await click(/260001/);
  await screen.findByText("Check plats");
  expect(screen.queryByText(terms.recipient)).toBeNull();
  expect(
    screen.queryByRole("button", { name: /change stage|mark as sent|new revision/i }),
  ).toBeNull();
});

it("pins a sent confirmation to its original revision after a concurrent replacement", async () => {
  const read = start(coordinator, home, { id: job.id, version: 3 }, quote, failure(412), {
    ...quote,
    job: { ...proposalJob, version: 4 },
    proposals: [
      { ...draft, id: "revision2", revision: 2 },
      { ...draft, status: "superseded" },
    ],
  });
  await click(/260001/);
  await click(/^mark as sent$/i);
  await click(/^confirm sent$/i);
  await screen.findByText(/Revision 2 · draft/);
  await screen.findByText(/action is no longer available/i);
  const submit = screen.getByRole("button", { name: "Confirm sent" });
  expect(submit.matches(":disabled")).toBe(true);
  fireEvent.submit(submit.closest("form")!);
  expect(read.mock.calls.filter(([path]) => path.includes("proposal.send"))).toHaveLength(1);
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({
    id: job.id,
    childId: draft.id,
    input: {},
  });
});

it("requires a reason for rework and records the review outcome with the stage", async () => {
  const read = start(
    coordinator,
    home,
    { id: job.id, version: 3 },
    { ...detail, job: { ...job, stage: "review" } },
    { id: job.id, version: 4 },
    { ...detail, job: { ...job, stage: "drafting", version: 4 } },
  );
  await click(/260001/);
  await click(/^change stage$/i);
  fireEvent.change(screen.getByLabelText("Next stage"), { target: { value: "drafting" } });
  await click(/^save stage$/i);
  expect(read.mock.calls).toHaveLength(4);
  fireEvent.change(screen.getByLabelText("Rework reason"), { target: { value: "Revise legend" } });
  await click(/^save stage$/i);
  await screen.findByText(/260001 · drafting/);
  expect(JSON.parse(read.mock.calls[4]?.[1]?.body as string)).toEqual({
    id: job.id,
    input: { stage: "drafting", reason: "Revise legend", outcome: "rework" },
  });
});

it("shows scoped hold and visit counts while keeping lifecycle controls coordinator-only", async () => {
  const held = { ...job, held: true, openVisits: 1 };
  start(
    employee,
    { ...home, rows: [held], total: 1, heldCount: 1, openVisits: 1 },
    { id: job.id, version: 3 },
    { ...detail, job: held },
  );
  await screen.findByText("1 open visit");
  expect(screen.getByText("Open visits").nextElementSibling?.textContent).toBe("1");
  expect(screen.getByText("On hold").nextElementSibling?.textContent).toBe("1");
  expect(screen.queryByRole("button", { name: "Job archive" })).toBeNull();
  await click(/260001/);
  await screen.findByText("Check plats");
  expect(
    screen.queryByRole("button", {
      name: /resume project|complete|cancel task|add task|change stage/i,
    }),
  ).toBeNull();
});

it("lets coordinators cancel unfinished tasks during a hold while keeping other edits blocked", async () => {
  const held = { ...job, held: true, openVisits: 1 };
  const tasks = [
    detail.tasks[0],
    { ...detail.tasks[1], status: "in_progress" },
    { id: "closed", title: "Submitted", status: "done" },
    { id: "cancelled", title: "Duplicate", status: "cancelled" },
  ];
  start(coordinator, home, { id: job.id, version: 3 }, { ...detail, job: held, tasks });
  await click(/260001/);
  await click(/^cancel project$/i);
  await screen.findByText("Cancel all open tasks first.");
  expect(screen.getByRole("button", { name: "Save stage" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByRole("button", { name: "Cancel task" })).toHaveLength(2);
  expect(
    screen.queryByRole("button", { name: /^(add task|edit task|start|complete)$/i }),
  ).toBeNull();
});

it("directs coordinators to cancel open visits on a held job", async () => {
  const held = { ...job, held: true, openTasks: 0, openVisits: 1 };
  start(coordinator, home, { id: job.id, version: 3 }, { ...detail, job: held, tasks: [] });
  await click(/260001/);
  await click(/^cancel project$/i);
  await screen.findByText("Cancel all open visits first.");
  expect(screen.getByRole("button", { name: "Save stage" }).hasAttribute("disabled")).toBe(true);
});

it("prevents closing a project with an open visit", async () => {
  const delivered = { ...job, stage: "delivered", openTasks: 0, openVisits: 1 };
  start(coordinator, home, { id: job.id, version: 3 }, { ...detail, job: delivered, tasks: [] });
  await click(/260001/);
  await click(/^change stage$/i);
  fireEvent.change(screen.getByLabelText("Next stage"), { target: { value: "complete" } });
  await screen.findByText("Complete or cancel all open visits first.");
  expect(screen.getByRole("button", { name: "Save stage" }).hasAttribute("disabled")).toBe(true);
});

it("keeps a blocked archive visible without disclosing financial details", async () => {
  const closed = { ...detail, job: { ...job, stage: "cancelled", openTasks: 0 }, tasks: [] };
  const read = start(coordinator, home, { id: job.id, version: 3 }, closed, failure(409), closed);
  await click(/260001/);
  await click(/^archive project$/i);
  await click(/^confirm archive$/i);
  await screen.findByText(/conflict/i);
  expect(read.mock.calls[4]?.[0]).toContain("project.archive");
  expect(screen.getByRole("heading", { name: "Bay" })).toBeDefined();
  expect(screen.queryByRole("button", { name: "Restore project" })).toBeNull();
});

it("resets archive paging on search and keeps a restore reason through a stale version", async () => {
  const archived = { ...job, stage: "complete", openTasks: 0, archivedAt: home.asOf };
  const first = { ...home, rows: [archived] };
  const page = { ...first, nextCursor: undefined, rows: [{ ...archived, jobNumber: "260002" }] };
  const read = start(coordinator, home, first, page, first, failure(412), {
    ...first,
    rows: [{ ...archived, version: 4 }],
  });
  await click(/^job archive$/i);
  await screen.findByText("260001 · Bay");
  await click(/^next$/i);
  await screen.findByText("260002 · Bay");
  fireEvent.change(screen.getByLabelText("Search archived jobs"), { target: { value: "Private" } });
  await click(/^search archive$/i);
  await screen.findByText("260001 · Bay");
  expect(read.mock.calls[3]?.[0]).toContain("cursor=second");
  expect(read.mock.calls[4]?.[0]).toContain("queue=archive");
  expect(read.mock.calls[4]?.[0]).toContain("q=Private");
  expect(read.mock.calls[4]?.[0]).not.toContain("cursor=");
  expect(location.href).not.toContain("Private");
  await click(/^restore project$/i);
  fireEvent.change(screen.getByLabelText("Restore reason"), {
    target: { value: "Find historical survey" },
  });
  await click(/^confirm restore$/i);
  await screen.findByText(/apply my draft to version 4/i);
  expect(screen.getByDisplayValue("Find historical survey")).toBeDefined();
  expect(screen.getByRole("button", { name: "Confirm restore" }).hasAttribute("disabled")).toBe(
    true,
  );
});

it("refreshes document preconditions on hold and resume, keeping downloads accessible", async () => {
  const version = {
    id: "v1",
    documentId: "d1",
    title: "Survey",
    filename: "survey.pdf",
    number: 1,
    size: 100,
    category: "operational",
    state: "ready",
    retired: false,
    createdAt: job.createdAt,
  };
  const read = start(
    coordinator,
    home,
    { id: job.id, version: 3 },
    detail,
    { version: 3, versions: [version] },
    { id: job.id, version: 4 },
    { version: 4, versions: [version] },
    { ...detail, job: { ...job, version: 4, held: true } },
    { id: job.id, version: 5 },
    { version: 5, versions: [version] },
    { ...detail, job: { ...job, version: 5 } },
    failure(401),
  );
  vi.stubGlobal("confirm", () => true);
  await click(/260001/);
  await click(/^Operational$/);
  await screen.findByRole("button", { name: "Retire v1" });
  await click(/^Hold project$/);
  fireEvent.change(screen.getByLabelText("Hold reason"), { target: { value: "Weather" } });
  await click(/^Confirm hold$/);
  await screen.findByText(/documents are read-only/);
  expect(screen.getByRole("button", { name: "Download v1" })).toBeDefined();
  expect(screen.queryByRole("button", { name: /New document|Add version|Retire v1/ })).toBeNull();
  await click(/^Resume project$/);
  await click(/^Confirm resume$/);
  await click(/^Retire v1$/);
  await screen.findByText("Welcome back");
  expect(read.mock.calls.filter(([url]) => url.endsWith("/documents/operational"))).toHaveLength(3);
  const [path, options] = read.mock.calls.at(-1)!;
  expect(path).toContain("/documents/operational/d1/v1/retire");
  expect(new Headers(options?.headers).get("If-Match")).toBe('"5"');
});

it.each(["complete", "cancelled"])(
  "keeps proposal evidence read-only and billing files editable for %s projects",
  async (stage) => {
    start(
      {
        ...employee,
        offices: [
          { ...office, coordinator: true, permissions: ["dashboard.read", "billing.read"] },
        ],
      },
      home,
      { id: job.id, version: 3 },
      { ...detail, job: { ...job, stage, openTasks: 0 }, tasks: [] },
      { version: 3, versions: [] },
      { version: 3, versions: [] },
    );
    await click(/260001/);
    await click(/^Proposal evidence$/);
    await screen.findByText(/documents are read-only/);
    expect(screen.queryByRole("button", { name: "New document" })).toBeNull();
    await click(/^Billing$/);
    await screen.findByRole("button", { name: "New document" });
    expect(screen.queryByText(/documents are read-only/)).toBeNull();
  },
);

it.each([
  { tab: "Jobs", label: "Search jobs", submit: /^search$/i },
  { tab: "Clients", label: "Search clients", submit: /^search$/i },
  { tab: "Job archive", label: "Search archived jobs", submit: /^search archive$/i },
])("counts Unicode characters before submitting a $tab search", async ({ tab, label, submit }) => {
  const empty = { ...home, rows: [], total: 0, nextCursor: undefined };
  const read = start(coordinator, home, empty, empty);
  await screen.findByText("260001");
  if (tab !== "Jobs") fireEvent.click(screen.getByRole("button", { name: tab }));
  const input = await screen.findByLabelText(label);
  const before = tab === "Jobs" ? 2 : 3;
  await waitFor(() => expect(read).toHaveBeenCalledTimes(before));
  const query = "𐍈".repeat(200);
  fireEvent.change(input, { target: { value: query + "a" } });
  await click(submit);
  await screen.findByText(/200 search characters/);
  expect(read).toHaveBeenCalledTimes(before);
  fireEvent.change(input, { target: { value: query } });
  await click(submit);
  await waitFor(() => expect(read).toHaveBeenCalledTimes(before + 1));
  expect(screen.queryByText(/200 search characters/)).toBeNull();
  expect(new URL(read.mock.calls.at(-1)![0], "https://example.invalid").searchParams.get("q")).toBe(
    query,
  );
});
