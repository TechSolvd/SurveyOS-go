import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "../App";

const employee = { userId: "user", staffId: "ada", displayName: "Ada", csrfToken: "token" };
const instant = "2026-01-01T14:00:00Z";
const job = {
  id: "job",
  jobNumber: "260001",
  name: "Private name",
  clientName: "Private client",
  stage: "research",
  openTasks: 0,
  createdAt: instant,
  stageEnteredAt: instant,
  version: 1,
};
const detail = {
  job,
  assignments: [{ staffId: "ada", displayName: "Ada", duty: "crew" }],
  tasks: [],
  history: [],
  production: { records: [], readiness: "50" },
};
const issue = {
  id: "issue",
  reportedBy: "ada",
  reporterName: "Ada",
  reportedAt: instant,
  module: "Research",
  kind: "data",
  priority: "normal",
  title: "Missing reference",
  description: "Check references",
  status: "open",
  version: 1,
  history: [{ status: "open", version: 1, changedAt: instant }],
};
function start(
  coordinator = false,
  module = issue.module,
  available = true,
  archivedStaffIds?: string[],
) {
  const read = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("/me"))
      return Response.json({
        ...employee,
        offices: [
          {
            id: "north",
            name: "North",
            timeZone: "UTC",
            permissions: ["dashboard.read"],
            employee: true,
            coordinator,
          },
        ],
      });
    if (url.includes("/dashboard"))
      return Response.json({ officeId: "north", asOf: instant, rows: [job], total: 1 });
    if (url.includes("/project.view")) return Response.json({ id: job.id, version: 1 });
    if (url.includes("/projects/"))
      return Response.json(available ? detail : { ...detail, production: { records: [] } });
    if (url.includes("/workers"))
      return Response.json([
        { staffId: "ada", displayName: "Ada" },
        { staffId: "other", displayName: "Other person" },
      ]);
    if (url.includes("/issues"))
      return Response.json({
        rows: [{ ...issue, module, archivedStaffIds, projectId: job.id, jobNumber: job.jobNumber }],
        total: 1,
        activeCount: 1,
      });
    if (url.includes("/issue.create") && init?.method === "POST")
      return Response.json({ id: "issue", version: 1 }, { status: 201 });
    throw Error("Unexpected request");
  });
  vi.stubGlobal("fetch", read);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  return read;
}
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const click = async (name: string | RegExp) =>
  fireEvent.click(await screen.findByRole("button", { name }));
it.each([true, false])(
  "sends only curated fields and an explicit job choice (%s)",
  async (link) => {
    const read = start();
    await click(/260001/);
    await click("Project support");
    await screen.findByText("Missing reference");
    expect(screen.queryByRole("button", { name: "Assign owner" })).toBeNull();
    fireEvent.click(screen.getByText("Workflow guidance"));
    expect(screen.getAllByText("Research readiness for this job · 50%").length).toBeGreaterThan(0);
    await click("Report an issue");
    const change = (name: string, value: string) =>
      fireEvent.change(screen.getByLabelText(name), { target: { value } });
    change("Report type", "question");
    change("Module", "Research");
    change("Report title", "  Missing link  ");
    change("Description", "How do I link a recording?");
    if (link) fireEvent.click(screen.getByLabelText(/Link this report/));
    await click("Submit report");
    await screen.findByText(/Report submitted/);
    const sent = read.mock.calls.find(([url]) => url.includes("/issue.create"));
    const body = sent?.[1]?.body;
    if (typeof body !== "string") throw new Error("Expected a JSON request body");
    expect(JSON.parse(body)).toEqual({
      input: {
        kind: "question",
        module: "Research",
        priority: "normal",
        title: "Missing link",
        description: "How do I link a recording?",
        ...(link ? { projectId: "job" } : {}),
      },
    });
    expect(new Headers(sent?.[1]?.headers).has("If-Match")).toBe(false);
  },
);
it("limits linked triage to assigned workers and requires an owner before work", async () => {
  const read = start(true);
  await click("Support");
  await click("Assign owner");
  await screen.findByRole("option", { name: "Ada" });
  expect(screen.queryByRole("option", { name: "Other person" })).toBeNull();
  await click("Cancel");
  expect(screen.queryByRole("button", { name: "Start work" })).toBeNull();
  await click("Resolved and closed");
  await waitFor(() =>
    expect(read.mock.calls.some(([url]) => url.includes("queue=closed"))).toBe(true),
  );
});

it.each([" research ", "Survey production", "PRODUCTION"])(
  "links %s to job readiness without inferring a score",
  async (module) => {
    start(false, module, false);
    await click(/260001/);
    await click("Project support");
    await screen.findByText("Missing reference");
    const guidance = screen.getByText("Research guidance").closest("details");
    expect(guidance?.textContent).toContain("Research readiness for this job · Unavailable");
  },
);

it("keeps archived job triage scoped without reopening the job", async () => {
  const read = start(true, "Research", true, ["ada"]);
  await click("Support");
  await screen.findByText("Archived job 260001");
  expect(screen.queryByRole("button", { name: /Open linked job/ })).toBeNull();
  await click("Assign owner");
  await screen.findByRole("option", { name: "Ada" });
  expect(screen.queryByRole("option", { name: "Other person" })).toBeNull();
  expect(read.mock.calls.some(([url]) => url.includes("/projects/"))).toBe(false);
});
