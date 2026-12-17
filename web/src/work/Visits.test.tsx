import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "../App";

const office = {
  id: "north",
  name: "North",
  employee: true,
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
const coordinator = { ...employee, offices: [{ ...office, coordinator: true }] };
const asOf = "2026-01-05T14:30:00Z";
const visit = {
  id: "visit",
  title: "Control points",
  activity: "field",
  location: "East",
  notes: "Private fixture",
  projectId: "project",
  jobNumber: "260001",
  status: "planned",
  startsAt: "2026-01-05T14:00:00Z",
  endsAt: "2026-01-05T15:00:00Z",
  allDay: false,
  held: false,
  staffIds: ["staff"],
};
const upcoming = {
  ...visit,
  id: "next",
  title: "Take photos",
  startsAt: visit.endsAt,
  endsAt: "2026-01-05T16:00:00Z",
};
const dashboard = {
  officeId: office.id,
  rows: [],
  total: 0,
  asOf,
  ongoingVisits: [visit],
  nextVisit: upcoming,
};
const detail = {
  job: {
    id: visit.projectId,
    name: "Test parcel",
    jobNumber: visit.jobNumber,
    stage: "field",
    openTasks: 0,
    version: 3,
    held: false,
  },
  assignments: [{ staffId: "staff", displayName: "Ada", duty: "crew" }],
  tasks: [],
  history: [],
  visits: [visit],
};
function start(...responses: unknown[]) {
  const request = vi.fn(async (_url: string, _options?: RequestInit) => {
    const item = responses.shift();
    if (!item) throw Error("Unexpected request");
    return item instanceof Response ? item : Response.json(item);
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
const click = async (name: RegExp) => fireEvent.click(await screen.findByRole("button", { name }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("shows assigned highlights, pages the employee agenda and resets the cursor on date changes", async () => {
  const request = start(
    employee,
    dashboard,
    { rows: [visit], total: 2, nextCursor: "second" },
    { rows: [upcoming], total: 2 },
    { rows: [], total: 0 },
  );
  await screen.findByText("Ongoing visits");
  await screen.findByText("Next visit");
  expect(screen.queryByText(/Private fixture/)).toBeNull();
  await click(/^Schedule$/);
  await screen.findByText(/260001 · Control points/);
  expect(screen.queryByRole("option", { name: "Whole office" })).toBeNull();
  await click(/^Next$/);
  await screen.findByText(/260001 · Take photos/);
  expect(request.mock.calls[3]?.[0]).toContain("cursor=second");
  for (const label of ["First day", "Last day"])
    fireEvent.change(screen.getByLabelText(label), { target: { value: "2026-03-08" } });
  await click(/^Filter visits$/);
  await screen.findByText(/No visits for this selection/);
  const params = new URL(request.mock.calls[4]![0], location.origin).searchParams;
  expect(params.get("queue")).toBe("mine");
  expect(params.has("cursor")).toBe(false);
  expect(params.get("from")).toBe("2026-03-08T05:00:00.000Z");
  expect(params.get("until")).toBe("2026-03-09T04:00:00.000Z");
});

it("keeps an edit after a private crew conflict and uses explicit offsets in repeated hours", async () => {
  const request = start(
    coordinator,
    dashboard,
    { id: visit.projectId, version: 3 },
    detail,
    Response.json({ code: "conflict", message: "Unrelated project" }, { status: 409 }),
    detail,
  );
  await click(/260001 · Control points/);
  await click(/^Edit visit$/);
  const startInput = screen.getByLabelText(/Visit start/);
  const endInput = screen.getByLabelText(/Visit end/);
  fireEvent.change(startInput, { target: { value: "2026-03-08T02:30" } });
  await click(/^Save visit$/);
  await screen.findByText(/skipped or repeated hours/);
  for (const input of [startInput, endInput])
    fireEvent.change(input, { target: { value: "2026-11-01T01:30" } });
  await click(/^Save visit$/);
  expect(request.mock.calls).toHaveLength(4);
  fireEvent.change(screen.getByLabelText(/Which occurrence for visit start/), {
    target: { value: "2026-11-01T05:30:00.000Z" },
  });
  fireEvent.change(screen.getByLabelText(/Which occurrence for visit end/), {
    target: { value: "2026-11-01T06:30:00.000Z" },
  });
  await click(/^Save visit$/);
  await screen.findByText(/Conflict. Compare/);
  expect(screen.queryByText(/Unrelated project/)).toBeNull();
  expect(screen.getByDisplayValue(visit.title)).toBeDefined();
  const [path, options] = request.mock.calls[4]!;
  expect(path).toContain("visit.edit");
  expect(new Headers(options?.headers).get("If-Match")).toBe('"3"');
  expect(JSON.parse(options?.body as string)).toEqual({
    id: visit.projectId,
    childId: visit.id,
    input: {
      startsAt: "2026-11-01T01:30:00.000-04:00",
      endsAt: "2026-11-01T01:30:00.000-05:00",
      title: visit.title,
      activity: visit.activity,
      location: visit.location,
      notes: visit.notes,
      staffIds: visit.staffIds,
      allDay: false,
    },
  });
});

it("only allows cancellation on held visits and preserves closed history", async () => {
  start(
    coordinator,
    dashboard,
    { id: visit.projectId, version: 3 },
    {
      ...detail,
      job: { ...detail.job, held: true },
      visits: [
        { ...visit, held: true },
        { ...upcoming, status: "completed" },
      ],
    },
  );
  await click(/260001 · Control points/);
  await screen.findByText(/Project on hold/);
  expect(screen.getByText("completed")).toBeDefined();
  expect(screen.getAllByRole("button", { name: "Cancel visit" })).toHaveLength(1);
  expect(
    screen.queryByRole("button", { name: /Plan visit|Complete visit|Confirm visit|Edit visit/ }),
  ).toBeNull();
});
