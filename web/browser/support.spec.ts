import { expect, test } from "@playwright/test";

test("coordinator assigns a report, explains resolution and closes it with history", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const assigneeId = "00000000-0000-4000-8000-000000000003";
  const id = "00000000-0000-4000-8000-000000000004";
  const instant = "2026-01-01T10:00:00Z";
  const actions = [
    ["issue.assign", { assigneeId }],
    ["issue.status", { status: "in_progress" }],
    ["issue.status", { status: "resolved", resolution: "Corrected the check." }],
    ["issue.status", { status: "closed" }],
  ] as const;
  const states = ["open", "open", "in_progress", "resolved", "closed"];
  let step = 0;
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const json = (data: unknown) => route.fulfill({ json: data });
    if (path === "/api/v1/me")
      return json({
        staffId,
        userId: staffId,
        displayName: "Cal",
        csrfToken: "fixture",
        offices: [
          {
            id: officeId,
            name: "North",
            coordinator: true,
            permissions: ["dashboard.read"],
            timeZone: "UTC",
          },
        ],
      });
    if (path === "/api/v1/dashboard") return json({ officeId, total: 0, rows: [], asOf: instant });
    if (path === "/api/v1/workers") return json([{ staffId: assigneeId, displayName: "Ada" }]);
    if (path === "/api/v1/issues")
      return json({
        rows: [
          {
            id,
            kind: "bug",
            module: "Time",
            priority: "urgent",
            title: "Unexpected total",
            description: "Unexpected result after correction",
            reportedBy: assigneeId,
            reporterName: "Ada",
            reportedAt: instant,
            status: states[step],
            version: step + 1,
            ...(step > 0 && { assigneeId, assigneeName: "Ada" }),
            ...(step >= 3 && { resolution: "Corrected the check." }),
            history: states.slice(0, step + 1).map((status, index) => ({
              version: index + 1,
              status,
              changedAt: instant,
              ...(index > 0 && { assigneeId }),
              ...(index === 3 && { resolution: "Corrected the check." }),
            })),
          },
        ],
        total: 1,
        activeCount: step < 3 ? 1 : 0,
      });
    expect(req.method()).toBe("POST");
    expect(req.headers()["if-match"]).toBe('"' + (step + 1) + '"');
    expect(req.headers()["x-csrf-token"]).toBe("fixture");
    expect(req.headers()["idempotency-key"]).toMatch(/^[a-f0-9-]{36}$/);
    const [action, input] = actions[step]!;
    expect(path).toBe("/api/v1/offices/" + officeId + "/commands/" + action);
    expect(req.postDataJSON()).toEqual({ id, input });
    step++;
    return json({ id, version: step + 1 });
  });
  await page.goto("/");
  await button("Support").click();
  await expect(page.getByText("1 active · 1 matching reports")).toBeVisible();
  await button("Assign owner").click();
  await page.getByLabel("Report owner").selectOption(assigneeId);
  await button("Save owner").click();
  await button("Start work").click();
  await button("Resolve report").click();
  await button("Save resolution").click();
  expect(step).toBe(2);
  await page.getByLabel("Resolution explanation").fill("Corrected the check.");
  await button("Save resolution").click();
  await expect(page.getByText("0 active · 1 matching reports")).toBeVisible();
  await button("Close report").click();
  await page.getByText("Report history (5)").click();
  await expect(page.getByText("Corrected the check.", { exact: true })).toBeVisible();
  await expect(button("Change owner")).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(step).toBe(4);
});
