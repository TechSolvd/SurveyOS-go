import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "../App";

const office = { id: "north", name: "North", permissions: ["dashboard.read"], coordinator: true };
const employee = {
  userId: "ada",
  staffId: "staff",
  displayName: "Ada",
  csrfToken: "token",
  offices: [office],
};
const asOf = "2026-01-05T14:00:00Z";
const job = {
  id: "job",
  jobNumber: "260001",
  name: "Parcel",
  siteAddress: "East Lot",
  clientName: "Fixture",
  service: "Boundary",
  version: 1,
  stage: "research",
  held: false,
  openTasks: 0,
  createdAt: asOf,
  stageEnteredAt: asOf,
};
const detail = {
  job,
  history: [],
  tasks: [],
  assignments: [{ staffId: "staff", displayName: "Ada", duty: "checker" }],
  production: { records: [] },
};
const click = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
const fill = (name: string, value: string) =>
  fireEvent.change(screen.getByLabelText(name), { target: { value } });
async function open(user: unknown, project: unknown, ...extras: unknown[]) {
  const responses = [
    user,
    { officeId: office.id, rows: [job], total: 1, asOf },
    { id: job.id, version: 1 },
    project,
    ...extras,
  ];
  const request = vi.fn(async (_url: string, _options?: RequestInit) => {
    const next = responses.shift();
    if (!next) throw Error("Unexpected request");
    return next instanceof Response ? next : Response.json(next);
  });
  vi.stubGlobal("fetch", request);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: /260001/ }));
  await click("Open plat summary");
  return request;
}
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const expired = () => Response.json({ code: "ended" }, { status: 401 });

it("requires both source and assigned checker for a completed research item", async () => {
  const request = await open(employee, detail, expired());
  await screen.findByText(/Readiness · Unavailable/);
  await click("Research item");
  fill("Topic", "Flood");
  fill("Research status", "complete");
  await click("Save record");
  await screen.findByText(/Enter the source and choose a checker/);
  fill("Source (optional)", "Map sheet 01");
  await click("Save record");
  expect(request.mock.calls).toHaveLength(4);
  fill("Checker", "staff");
  await click("Save record");
  await screen.findByText("Welcome back");
  expect(JSON.parse(request.mock.calls[4]?.[1]?.body as string)).toEqual({
    id: job.id,
    input: {
      record: {
        recordType: "research",
        topic: "Flood",
        status: "complete",
        source: "Map sheet 01",
        checkedById: "staff",
      },
    },
  });
});

it("displays reviewed readiness, linked plats and ordered notes read-only for assigned staff", async () => {
  const records = [
    {
      recordType: "research",
      id: "r1",
      topic: "Control",
      status: "complete",
      source: "Plans",
      checkedById: "staff",
    },
    { recordType: "research", id: "r2", topic: "Flood", status: "needs_review" },
    { recordType: "research", id: "r3", topic: "QA", status: "not_applicable" },
    {
      recordType: "adjoiner",
      id: "a",
      ownerName: "Neighbor",
      source: "Map",
      parcelReference: "0012",
    },
    {
      recordType: "recording",
      id: "r",
      kind: "Plat",
      jurisdiction: "South",
      book: "0001",
      page: "0005",
    },
    { recordType: "link", adjoinerId: "a", recordingId: "r" },
    { recordType: "note", id: "n2", position: 2, body: "Second note" },
    { recordType: "note", id: "n1", position: 1, body: "First note" },
  ];
  await open(
    { ...employee, offices: [{ ...office, coordinator: false, employee: true }] },
    { ...detail, production: { records, readiness: "50" } },
  );
  expect(screen.getByText(/Readiness · 50%/)).toBeDefined();
  expect(screen.getByText("0012")).toBeDefined();
  expect(screen.getByText("South · Plat · Book 0001 page 0005")).toBeDefined();
  expect(screen.getByText("Review missing deed references.")).toBeDefined();
  expect(screen.getAllByText(/^(First|Second) note$/).map((item) => item.textContent)).toEqual([
    "First note",
    "Second note",
  ]);
  expect(
    screen.queryByRole("button", { name: /Research item|Link recording|Update Control/ }),
  ).toBeNull();
});

it("preserves leading zeros and allows only ready operational file versions", async () => {
  const version = {
    documentId: "doc",
    id: "version",
    state: "ready",
    title: "Site map",
    category: "operational",
    number: 1,
    filename: "map.pdf",
    retired: false,
  };
  const request = await open(
    employee,
    detail,
    {
      version: 2,
      versions: [
        version,
        { ...version, id: "private", category: "billing" },
        { ...version, id: "retired", retired: true },
        { ...version, id: "pending", state: "quarantine" },
        { ...version, id: "damaged", state: "unavailable" },
      ],
    },
    expired(),
  );
  await click("Recording reference");
  await screen.findByRole("option", { name: /Site map/ });
  expect(
    screen.getByLabelText("Operational file (optional)").querySelectorAll("option"),
  ).toHaveLength(2);
  fill("Recording kind", "Deed");
  fill("Jurisdiction", "County");
  fill("Book (optional)", "003");
  fill("Source", "Registry");
  await click("Save record");
  await screen.findByText(/Enter a book and page together/);
  fill("Page (optional)", "007");
  fill("Operational file (optional)", "doc/version");
  await click("Save record");
  await screen.findByText("Welcome back");
  expect(request.mock.calls[4]?.[0]).toContain("/documents/operational");
  expect(JSON.parse(request.mock.calls[5]?.[1]?.body as string)).toEqual({
    id: job.id,
    input: {
      record: {
        recordType: "recording",
        kind: "Deed",
        jurisdiction: "County",
        book: "003",
        page: "007",
        source: "Registry",
        documentId: "doc",
        documentVersionId: "version",
      },
    },
  });
});

it("rejects competing limits without treating zero allowance as missing", async () => {
  const request = await open(employee, {
    ...detail,
    production: {
      records: [
        { recordType: "limits", source: "Filed plan", lotSqft: "10000", allowedPercent: "0" },
      ],
      area: {
        lotSqft: "10000",
        allowance: "0",
        usedSqft: "100",
        remainingSqft: "-100",
        lotPercent: "1",
      },
    },
  });
  expect(screen.getByText("-100")).toBeDefined();
  expect(screen.getByText("Unavailable")).toBeDefined();
  await click("Area limits");
  fill("Allowed area (sq ft) (optional)", "100");
  await click("Save record");
  await screen.findByText("Use only one area limit.");
  expect(request.mock.calls).toHaveLength(4);
});

it.each([
  ["Unplatted tract", true],
  ["Easement template", true],
  ["Subdivision Plat", false],
  ["Recorded plats", false],
] as const)("checks the linked recording type %s for a plat reference", async (kind, missing) => {
  const records = [
    {
      recordType: "adjoiner",
      id: "a",
      ownerName: "Neighbor",
      source: "Map",
      parcelReference: "0012",
    },
    { recordType: "recording", id: "r", kind, jurisdiction: "South", instrument: "01" },
    {
      recordType: "recording",
      id: "d",
      kind: "Warranty Deed",
      jurisdiction: "South",
      instrument: "02",
    },
    { recordType: "link", adjoinerId: "a", recordingId: "r" },
    { recordType: "link", adjoinerId: "a", recordingId: "d" },
  ];
  await open(employee, { ...detail, production: { records } });
  expect(screen.getByText("0012")).toBeDefined();
  expect(Boolean(screen.queryByText("Review missing plat references."))).toBe(missing);
  expect(screen.queryByText(/Review missing deed/)).toBeNull();
});
