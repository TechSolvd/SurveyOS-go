import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "../App";

const office = { id: "north", name: "North", permissions: ["billing.read"] };
const employee = {
  userId: "ada",
  staffId: "staff",
  csrfToken: "token",
  displayName: "Ada",
  offices: [office],
};
const job = {
  id: "project",
  name: "Parcel",
  jobNumber: "260001",
  clientName: "Example",
  billingAddress: "Test Road",
  version: 3,
  archived: false,
};
const performance = {
  openQuoted: "200.00",
  contracted: "300.00",
  issued: "500.00",
  collected: "0.00",
  outstanding: "500.00",
  won: 1,
  decided: 2,
};
const invoice = {
  id: "invoice",
  projectId: job.id,
  invoiceNumber: "I-1",
  recipient: "Client",
  amount: "500.00",
  status: "sent",
  issuedOn: "2026-01-01",
  dueOn: "2026-01-15",
  version: 2,
  collected: "0.00",
  balance: "500.00",
  paymentStatus: "unpaid",
  overdue: true,
  payments: [],
};
const data = { jobs: [job], invoices: [invoice], performance };
const failure = (status: number) =>
  Response.json({ code: "failure", requestId: "fixture" }, { status });
function start(...responses: unknown[]) {
  const request = vi.fn(async (_url: string, _options?: RequestInit) => {
    const result = responses.shift();
    if (!result) throw Error("Unexpected request");
    return result instanceof Response ? result : Response.json(result);
  });
  vi.stubGlobal("fetch", request);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  return request;
}
const click = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("withholds billing controls and metrics from a coordinator without the billing grant", async () => {
  const request = start(
    { ...employee, offices: [{ ...office, permissions: ["dashboard.read"], coordinator: true }] },
    { officeId: office.id, asOf: "2026-01-01T12:00:00Z", rows: [], total: 0 },
  );
  await screen.findByText("No assigned work");
  expect(screen.queryByText("Decision win rate")).toBeNull();
  expect(screen.queryByRole("button", { name: "Open billing" })).toBeNull();
  expect(request.mock.calls).toHaveLength(2);
});

it("distinguishes failure, unavailable win rate and legitimate balances and clears data on denial", async () => {
  const request = start(
    employee,
    failure(503),
    { ...data, performance: { ...performance, won: 0, decided: 0 }, nextCursor: "second" },
    { ...data, jobs: [{ ...job, archived: true }] },
    failure(403),
  );
  await click("Open billing");
  await screen.findByText("Unable to load your workspace");
  expect(screen.queryByText("Collected")).toBeNull();
  await click("Retry");
  await screen.findByText("Unavailable");
  expect(screen.getByText("$0.00")).toBeDefined();
  await click("Next");
  await screen.findByText("50% · 1 of 2");
  expect(request.mock.calls[3]?.[0]).toContain("cursor=second");
  await click("Invoices · 1");
  expect(screen.queryByRole("button", { name: "View billable effort" })).toBeNull();
  expect(
    screen.queryByRole("button", { name: /New invoice|Record receipt|Void invoice/ }),
  ).toBeNull();
  fill("Job, client or invoice number", "I-1");
  await click("Search billing");
  await screen.findByText("Billing access is unavailable.");
  expect(screen.queryByText("Decision win rate")).toBeNull();
  expect(screen.queryByText(/Test Road/)).toBeNull();
  expect(request.mock.calls[4]?.[0]).toContain("q=I-1");
  expect(request.mock.calls[4]?.[0]).not.toContain("cursor=");
});

it("rechecks the balance before posting a stale payment and keeps its reference", async () => {
  const request = start(employee, data, failure(412), {
    ...data,
    invoices: [
      { ...invoice, version: 3, balance: "300.00", collected: "200.00", paymentStatus: "partial" },
    ],
  });
  await click("Open billing");
  await click("Invoices · 1");
  await click("Record receipt");
  fill("Receipt amount (USD)", "500");
  fill("Payment date", "2026-01-04");
  fill("Payment reference", "Transfer A");
  await click("Save receipt");
  await screen.findByText(/Conflict. Compare/);
  expect(screen.getByDisplayValue("Transfer A")).toBeDefined();
  expect(screen.queryByRole("button", { name: "Void invoice" })).toBeNull();
  await click("Apply my draft to version 3");
  await click("Save receipt");
  await screen.findByText("The receipt cannot exceed the balance.");
  expect(request.mock.calls).toHaveLength(4);
});

it("rejects zero and excess precision and retries a lost receipt with the same key", async () => {
  const request = start(employee, data, failure(503), failure(401));
  await click("Open billing");
  await click("Invoices · 1");
  await click("Record receipt");
  fill("Payment date", "2026-01-05");
  fill("Payment reference", "Transfer B");
  fill("Receipt amount (USD)", "0.00");
  await click("Save receipt");
  await screen.findByText("Enter a positive amount.");
  fill("Receipt amount (USD)", "0.001");
  await click("Save receipt");
  await screen.findByText(/two decimal places/);
  fill("Receipt amount (USD)", "0.01");
  await click("Save receipt");
  await click("Retry");
  await screen.findByText("Welcome back");
  expect(request.mock.calls[2]).toEqual(request.mock.calls[3]);
  const headers = new Headers(request.mock.calls[2]?.[1]?.headers);
  expect(headers.get("Idempotency-Key")).toMatch(
    /^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i,
  );
  expect(headers.get("If-Match")).toBe('"2"');
});

it("sends a reasoned void for a draft and never offers payment on it", async () => {
  const request = start(
    employee,
    {
      ...data,
      invoices: [{ ...invoice, status: "draft", paymentStatus: "none", balance: "0.00" }],
    },
    failure(401),
  );
  await click("Open billing");
  await click("Invoices · 1");
  expect(screen.queryByRole("button", { name: "Record receipt" })).toBeNull();
  await click("Void invoice");
  await click("Confirm void");
  expect(request.mock.calls).toHaveLength(2);
  fill("Void reason", "Duplicate draft");
  await click("Confirm void");
  await screen.findByText("Welcome back");
  expect(request.mock.calls[2]?.[0]).toContain("invoice.void");
  expect(JSON.parse(request.mock.calls[2]?.[1]?.body as string)).toEqual({
    id: invoice.id,
    input: { reason: "Duplicate draft" },
  });
});

it("opens the selected job's billing files without requiring dashboard access or a UUID entry", async () => {
  const request = start(
    employee,
    { ...data, jobs: [job, { ...job, id: "prior", jobNumber: "260002", archived: true }] },
    { version: job.version, versions: [] },
  );
  await click("Open billing");
  await click("Billing files for 260001");
  await screen.findByText("No documents in this category.");
  expect(request.mock.calls[2]?.[0]).toBe(
    "/api/v1/offices/north/projects/project/documents/billing",
  );
  expect(screen.getByRole("button", { name: "New document" })).toBeDefined();
  expect(screen.queryByRole("button", { name: "Billing files for 260002" })).toBeNull();
  expect(screen.queryByRole("button", { name: /Operational|Proposal evidence/ })).toBeNull();
});

it("validates billing search by Unicode code points and preserves results until a valid search", async () => {
  const request = start(employee, data, { ...data, jobs: [], invoices: [] });
  await click("Open billing");
  await screen.findByText(/260001 · Parcel/);
  const query = "é𐍈".repeat(100);
  fill("Job, client or invoice number", query + "x");
  await click("Search billing");
  await screen.findByText(/200 search characters/);
  expect(screen.getByText(/260001 · Parcel/)).toBeDefined();
  expect(request).toHaveBeenCalledTimes(2);
  fill("Job, client or invoice number", query);
  await click("Search billing");
  await screen.findByText("No matching billing records.");
  expect(screen.queryByText(/200 search characters/)).toBeNull();
  expect(new URL(request.mock.calls[2]![0], "https://example.invalid").searchParams.get("q")).toBe(
    query,
  );
});

it("refreshes the open billing panel after archiving from a coordinator's project view", async () => {
  const terminal = {
    ...job,
    stage: "complete",
    held: false,
    openTasks: 0,
    openVisits: 0,
    createdAt: "2026-01-01T12:00:00Z",
    stageEnteredAt: "2026-01-01T12:00:00Z",
  };
  const dashboard = { officeId: office.id, asOf: terminal.createdAt, rows: [terminal], total: 1 };
  const request = start(
    {
      ...employee,
      offices: [{ ...office, permissions: ["billing.read", "dashboard.read"], coordinator: true }],
    },
    dashboard,
    { id: job.id, version: job.version },
    { job: terminal, assignments: [], tasks: [], history: [] },
    { ...data, invoices: [] },
    { id: job.id, version: 4 },
    { ...data, jobs: [{ ...job, archived: true, version: 4 }], invoices: [] },
    { ...dashboard, rows: [], total: 0 },
  );
  fireEvent.click(await screen.findByText("260001"));
  await click("Archive project");
  await click("Open billing");
  await click("Invoices · 0");
  expect(screen.getByRole("button", { name: "New invoice" })).toBeDefined();
  await click("Confirm archive");
  await screen.findByText(/260001 · Parcel · Archived/);
  await screen.findByText("No assigned work");
  expect(request.mock.calls.filter(([url]) => url.startsWith("/api/v1/billing?"))).toHaveLength(2);
  expect(screen.queryByRole("button", { name: /New invoice|Billing files for/ })).toBeNull();
});

it.each(["archive", "restore"])("replaces a pending initial billing read on %s", async (action) => {
  const archive = action === "archive";
  const now = "2026-01-01T12:00:00Z";
  const terminal = {
    ...job,
    stage: "complete",
    held: false,
    openTasks: 0,
    openVisits: 0,
    createdAt: now,
    stageEnteredAt: now,
    archivedAt: archive ? undefined : now,
  };
  const empty = { officeId: office.id, asOf: now, rows: [], total: 0 };
  const dashboard = { ...empty, rows: [terminal], total: 1 };
  const request = start(
    {
      ...employee,
      offices: [{ ...office, permissions: ["billing.read", "dashboard.read"], coordinator: true }],
    },
    ...(archive
      ? [
          dashboard,
          { id: job.id, version: 3 },
          { job: terminal, assignments: [], tasks: [], history: [] },
        ]
      : [empty, dashboard]),
  );
  if (archive) {
    fireEvent.click(await screen.findByText("260001"));
    await click("Archive project");
  } else {
    await click("Job archive");
    await click("Restore project");
    fill("Restore reason", "Review records");
  }

  let finish!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  request.mockImplementationOnce(() => pending);
  await click("Open billing");
  await screen.findByText("Loading…");
  const first = request.mock.calls.at(-1);
  expect(first?.[0]).toMatch(/^\/api\/v1\/billing\?/);
  request.mockResolvedValueOnce(Response.json({ id: job.id, version: 4 }));
  request.mockImplementation(async (url) =>
    Response.json(
      url.startsWith("/api/v1/billing?")
        ? { ...data, jobs: [{ ...job, archived: archive, version: 4 }], invoices: [] }
        : empty,
    ),
  );
  await click("Confirm " + action);
  await screen.findByText(archive ? "No assigned work" : "No archived jobs");
  expect(first?.[1]?.signal?.aborted).toBe(true);
  finish(Response.json({ ...data, jobs: [{ ...job, archived: !archive }], invoices: [] }));
  await click("Invoices · 0");
  expect(!!screen.queryByRole("button", { name: "New invoice" })).toBe(!archive);
  expect(!!screen.queryByRole("button", { name: /Billing files for/ })).toBe(!archive);
});
