import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vite-plus/test";
import type { ProjectDetail } from "../api.gen";
import { Context } from "./shared";
import { ProjectEffort } from "./Effort";

const instant = "2025-01-05T13:00:00Z";
const job = {
  id: "project",
  name: "Survey",
  jobNumber: "250001",
  siteAddress: "Site",
  service: "Survey",
  clientName: "Taylor",
  stage: "field",
  createdAt: instant,
  stageEnteredAt: instant,
  version: 3,
  openTasks: 0,
  held: false,
  collectedPoints: 125,
  estimatedFieldMinutes: 120,
};
const detail: ProjectDetail = {
  job,
  assignments: [{ staffId: "staff", displayName: "Ada", duty: "crew" }],
  tasks: [],
  history: [],
  effort: {
    workedMinutes: 110,
    billableMinutes: 80,
    fieldMinutes: 90,
    billableFieldMinutes: 60,
    travelMinutes: 20,
    byActivity: { field: 90, travel: 20 },
  },
  timeEntries: [
    {
      id: "entry",
      startedAt: instant,
      endedAt: "2025-01-05T13:15:00Z",
      minutes: 15,
      activity: "field",
      billable: false,
      voidedAt: "2025-01-06T13:00:00Z",
      voidReason: "Duplicate",
    },
  ],
};

const withLiveEntry: ProjectDetail = {
  ...detail,
  timeEntries: [
    {
      id: "live",
      startedAt: instant,
      endedAt: "2025-01-05T13:15:00Z",
      minutes: 15,
      activity: "field",
      billable: true,
    },
    ...(detail.timeEntries ?? []),
  ],
};

function show(project = detail, coordinator = false, editable = true, employeeRole = true) {
  const office = {
    id: "office",
    name: "North",
    timeZone: "America/New_York",
    permissions: ["dashboard.read"],
    coordinator,
    employee: employeeRole,
  };
  const employee = {
    userId: "user",
    staffId: "staff",
    displayName: "Ada",
    csrfToken: "csrf",
    offices: [office],
  };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Context.Provider
        value={{
          employee,
          office,
          scope: "scope",
          pendingRequests: new Map(),
          deny: () => {},
          open: () => {},
        }}
      >
        <ProjectEffort project={project} editable={editable} />
      </Context.Provider>
    </QueryClientProvider>,
  );
}
afterEach(cleanup);

it("shows scoped totals and keeps voided history out of edit controls", () => {
  show({ ...detail, job: { ...job, estimatedPoints: 100 } });
  expect(screen.getByText("Collected points · 125 of 100 · 125%")).toBeTruthy();
  expect(screen.getByText("My field minutes · 90 of 120 · 75%")).toBeTruthy();
  for (const minutes of [110, 80, 90, 60, 20])
    expect(screen.getByText(minutes + " min")).toBeTruthy();
  expect(screen.getByText("Travel · 0.33 h (20 min)")).toBeTruthy();
  expect(screen.getByText(/Voided.*Duplicate/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Correct time" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Update points" })).toBeNull();
});

it.each([0, undefined])(
  "avoids fabricating a ratio for estimate %s or exposing employee history to unassigned staff",
  (estimatedPoints) => {
    show({ ...detail, assignments: [], job: { ...job, estimatedPoints } }, true);
    expect(screen.getByText(/Collected points · 125 of .*Ratio unavailable/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Update points" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Record time" })).toBeNull();
    expect(screen.queryByText(/Duplicate/)).toBeNull();
  },
);

it("hides edit controls when the only entry is already voided", () => {
  show(detail, true, false);
  expect(screen.queryByRole("button")).toBeNull();
});

it.each([
  { stage: "field", held: true },
  { stage: "complete", held: false },
  { stage: "cancelled", held: false },
])("allows reasoned changes to live time only on $stage jobs (held: $held)", (state) => {
  show({ ...withLiveEntry, job: { ...job, ...state } }, true, false);
  expect(screen.queryByRole("button", { name: "Record time" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Update points" })).toBeNull();
  expect(screen.getByText(/Voided.*Duplicate/)).toBeTruthy();
  for (const [open, submit] of [
    ["Correct time", "Save correction"],
    ["Void entry", "Confirm void"],
  ] as const) {
    fireEvent.click(screen.getByRole("button", { name: open }));
    fireEvent.change(screen.getByLabelText("Reason for change"), { target: { value: "   " } });
    fireEvent.click(screen.getByRole("button", { name: submit }));
    expect(screen.getByRole("alert").textContent).toContain("Enter a reason");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  }
});

it("keeps archived entries read-only", () => {
  show({ ...withLiveEntry, job: { ...job, stage: "complete", archivedAt: instant } }, true, false);
  expect(screen.queryByRole("button")).toBeNull();
});

it.each(["assignment", "employee role"])("hides personal entries after loss of %s", (loss) => {
  show(
    {
      ...withLiveEntry,
      job: { ...job, held: true },
      assignments: loss === "assignment" ? [] : detail.assignments,
    },
    true,
    false,
    loss !== "employee role",
  );
  expect(screen.queryByText("My time entries")).toBeNull();
  expect(screen.queryByRole("button")).toBeNull();
});

it("validates skipped local times and reversed intervals before submission", () => {
  show();
  fireEvent.click(screen.getByRole("button", { name: "Record time" }));
  const change = (label: RegExp, value: string) =>
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  change(/^Activity$/, "travel");
  change(/Work start/, "2024-03-10T02:30");
  change(/Minutes worked/, "30");
  const save = screen.getByRole("button", { name: "Save time" });
  fireEvent.click(save);
  expect(screen.getByRole("alert").textContent).toContain("skipped");
  change(/Work start/, "2024-03-10T03:30");
  change(/Duration method/, "end");
  change(/Work finish/, "2024-03-10T03:00");
  fireEvent.click(save);
  expect(screen.getByRole("alert").textContent).toContain("finish after");
  change(/Work start/, "2024-11-03T01:30");
  expect(screen.getByLabelText("Which occurrence for work start?")).toBeTruthy();
});
