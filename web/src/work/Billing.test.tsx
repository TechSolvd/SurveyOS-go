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
  expect(new Headers(request.mock.calls[2]?.[1]?.headers).get("If-Match")).toBe('"2"');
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
