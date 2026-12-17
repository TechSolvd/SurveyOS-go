import { expect, test } from "@playwright/test";

test("a coordinator creates a project, assigns a task and returns to the directory", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const clientId = "00000000-0000-4000-8000-000000000003";
  const id = "00000000-0000-4000-8000-000000000004";
  const now = "2026-01-05T15:00:00Z";
  const worker = { staffId, displayName: "Ada Test" };
  const actions: string[] = [];
  const fit = async () =>
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const json = (data: unknown, status = 200) => route.fulfill({ json: data, status });
    if (path === "/api/v1/me")
      return json({
        userId: staffId,
        displayName: "Cal Test",
        csrfToken: "fixture",
        offices: [
          {
            id: officeId,
            name: "North",
            permissions: ["dashboard.read"],
            coordinator: true,
            timeZone: "America/New_York",
          },
        ],
      });
    if (path === "/api/v1/dashboard")
      return json({ officeId, asOf: now, total: 0, rows: [], recent: [] });
    if (path === "/api/v1/clients")
      return json({
        rows: [
          {
            id: clientId,
            name: "Fixture Company",
            billingAddress: "Test Site",
            kind: "organization",
            contacts: [],
            version: 3,
            archived: false,
          },
        ],
      });
    if (path === "/api/v1/workers") return json([worker]);
    if (path === "/api/v1/projects/" + id) {
      const tasks = actions.includes("task.create")
        ? [{ id: "task", title: "Check survey", assigneeId: staffId, dueAt: now, status: "open" }]
        : [];
      return json({
        job: {
          id,
          name: "Marker East",
          jobNumber: "260001",
          siteAddress: "Test Lane",
          clientName: "Fixture Company",
          service: "Boundary",
          stage: "research",
          createdAt: now,
          stageEnteredAt: now,
          version: 1 + tasks.length,
          held: false,
          openTasks: tasks.length,
        },
        tasks,
        history: [{ stage: "research", occurredAt: now }],
        assignments: [{ ...worker, duty: "crew" }],
      });
    }
    expect(req.method()).toBe("POST");
    expect(req.headers()["x-csrf-token"]).toBe("fixture");
    const action = path.split("/").at(-1)!;
    actions.push(action);
    if (action === "project.create") {
      expect(req.headers()["if-match"]).toBeUndefined();
      expect(req.postDataJSON()).toEqual({
        input: {
          clientId,
          name: "Marker East",
          service: "Boundary",
          siteAddress: "Test Lane",
          proposal: false,
          estimatedPoints: 0,
          assignments: [{ staffId, duty: "crew" }],
        },
      });
      return json({ id, version: 1 }, 201);
    }
    expect(action).toBe("task.create");
    expect(req.headers()["if-match"]).toBe('"1"');
    expect(req.postDataJSON()).toEqual({
      id,
      input: { title: "Check survey", assigneeId: staffId, dueAt: "2026-01-05T15:00:00.000Z" },
    });
    return json({ id, version: 2 });
  });
  await page.goto("/");
  await button("Clients").click();
  await button("New project").click();
  await page.getByLabel("Number format").selectOption("direct");
  await page.getByLabel("Job name").fill("Marker East");
  await page.getByLabel("Service").fill("Boundary");
  await page.getByLabel("Site address").fill("Test Lane");
  await page.getByLabel("Estimated points").fill("0");
  await page.getByLabel("crew").check();
  await fit();
  await button("Create project").press("Enter");
  await expect(page.getByText("260001 · research")).toBeVisible();
  await expect(button("Draft proposal")).toHaveCount(0);
  await button("Add task").click();
  await page.getByLabel("Task title").fill("Check survey");
  await page.getByLabel("Assigned employee").selectOption(staffId);
  await page.getByLabel("Due (optional").fill("2026-01-05T10:00");
  await button("Create task").click();
  await expect(page.getByText("Check survey")).toBeVisible();
  await fit();
  await page.getByRole("button", { name: /Back to results/ }).click();
  await expect(button("New project")).toBeVisible();
  expect(actions).toEqual(["project.create", "task.create"]);
});
