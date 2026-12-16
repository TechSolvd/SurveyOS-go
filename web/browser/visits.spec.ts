import { expect, test } from "@playwright/test";

test("schedule an all-day crew visit across daylight saving, confirm and cancel it", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const id = "00000000-0000-4000-8000-000000000003";
  const childId = "00000000-0000-4000-8000-000000000004";
  const asOf = "2026-02-12T12:00:00Z";
  const job = {
    id,
    jobNumber: "260001",
    name: "South Creek",
    stage: "field",
    clientName: "Marker",
    siteAddress: "Survey Lane",
    service: "Boundary",
    held: false,
    openTasks: 0,
    createdAt: asOf,
    stageEnteredAt: asOf,
    version: 1,
  };
  const input = {
    title: "Creek survey",
    activity: "field",
    allDay: true,
    startsAt: "2026-03-08T00:00:00.000-05:00",
    endsAt: "2026-03-09T00:00:00.000-04:00",
    staffIds: [staffId],
    notes: "Bring tripod",
  };
  const actions: string[] = [];
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const fit = async () =>
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  await page.route("**/api/v1/**", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const json = (data: unknown) => route.fulfill({ json: data });
    if (path === "/api/v1/me")
      return json({
        staffId,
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
    if (path === "/api/v1/dashboard") return json({ officeId, rows: [job], total: 1, asOf });
    const status = ["planned", "confirmed", "cancelled"][actions.length - 1];
    const visits = status
      ? [
          {
            ...input,
            id: childId,
            projectId: id,
            jobNumber: job.jobNumber,
            held: false,
            status,
            startsAt: "2026-03-08T05:00:00Z",
            endsAt: "2026-03-09T04:00:00Z",
          },
        ]
      : [];
    if (path === "/api/v1/projects/" + id)
      return json({
        job: { ...job, version: actions.length + 1 },
        history: [],
        tasks: [],
        visits,
        assignments: [{ staffId, displayName: "Cal Test", duty: "crew" }],
      });
    if (path === "/api/v1/visits") {
      expect(new URL(request.url()).searchParams.get("queue")).toBe("office");
      return json({ rows: visits, total: visits.length });
    }
    expect(request.method()).toBe("POST");
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.headers()["idempotency-key"]).toMatch(/^[a-f0-9-]{36}$/);
    if (path.endsWith("/project.view")) return json({ id, version: 1 });
    expect(request.headers()["if-match"]).toBe('"' + (actions.length + 1) + '"');
    const action = path.split("/").at(-1)!;
    expect(request.postDataJSON()).toEqual(
      [
        { id, input },
        { id, childId, input: { status: "confirmed" } },
        { id, childId, input: { status: "cancelled" } },
      ][actions.length],
    );
    actions.push(action);
    return json({ id, version: actions.length + 1 });
  });
  await page.goto("/");
  await page.getByRole("button", { name: /260001/ }).press("Enter");
  await button("Plan visit").click();
  await page.getByLabel("Visit title").fill(input.title);
  await page.getByLabel("Visit activity").selectOption(input.activity);
  await page.getByLabel("All day").check();
  await page.getByLabel("Visit date").fill("2026-03-08");
  await page.getByLabel("Private notes").fill(input.notes);
  await page.getByLabel("Cal Test", { exact: true }).check();
  await fit();
  await button("Create visit").press("Enter");
  await expect(page.getByText("All day · 2026-03-08")).toBeVisible();
  await button("Confirm visit").click();
  await expect(page.getByText("confirmed", { exact: true })).toBeVisible();
  page.once("dialog", (dialog) => dialog.accept());
  await button("Cancel visit").click();
  await expect(page.getByText("cancelled", { exact: true })).toBeVisible();
  await expect(button("Edit visit")).toHaveCount(0);
  await page.getByRole("button", { name: /Back to results/ }).click();
  await button("Schedule").click();
  await expect(button("260001 · Creek survey")).toBeVisible();
  await expect(page.getByText("cancelled", { exact: true })).toBeVisible();
  await fit();
  expect(actions).toEqual(["visit.create", "visit.status", "visit.status"]);
});
