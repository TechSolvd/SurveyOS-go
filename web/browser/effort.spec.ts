import { expect, test, type Page } from "@playwright/test";

test("an assigned employee records elapsed minutes, corrects billability, voids a duplicate and updates field progress", async ({
  page,
}) => {
  await exerciseTime(page);
});

test("assigned employees can correct and void existing time on hold", async ({ page }) => {
  await exerciseTime(page, "held");
});

test("assigned employees can correct and void existing time after completion", async ({ page }) => {
  await exerciseTime(page, "complete");
});

async function exerciseTime(page: Page, state: "active" | "held" | "complete" = "active") {
  const id = "00000000-0000-4000-8000-000000000001";
  const officeId = "00000000-0000-4000-8000-000000000002";
  const staffId = "00000000-0000-4000-8000-000000000003";
  const first = "00000000-0000-4000-8000-000000000004";
  const second = "00000000-0000-4000-8000-000000000005";
  const asOf = "2025-01-05T19:00:00Z";
  const startedAt = "2025-01-05T15:00:00.000Z";
  const endedAt = "2025-01-05T15:45:00.000Z";
  const job = {
    id,
    name: "Test survey",
    jobNumber: "250001",
    stage: state === "complete" ? "complete" : "field",
    clientName: "Example",
    service: "Boundary",
    siteAddress: "Test lane",
    held: state === "held",
    openTasks: 0,
    createdAt: asOf,
    stageEnteredAt: asOf,
    estimatedPoints: 100,
  };
  const original = {
    id: first,
    activity: "field",
    startedAt,
    endedAt,
    minutes: 45,
    billable: true,
  };
  const actions = [
    ["time.create", { id, input: { activity: "field", startedAt, minutes: 45, billable: true } }],
    [
      "time.correct",
      {
        id,
        childId: first,
        input: { activity: "field", startedAt, endedAt, billable: false, reason: "Internal work" },
      },
    ],
    ["time.void", { id, childId: second, input: { reason: "Duplicate" } }],
    ["project.points", { id, input: { collectedPoints: 125 } }],
  ] as const;
  let step = state === "active" ? 0 : 1;
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const commandKeys = new Set<string>();
  await page.route("**/api/v1/**", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const json = (data: unknown) => route.fulfill({ json: data });
    const workedMinutes = step === 1 || step === 2 ? 45 : 0;
    const billableMinutes = step === 1 ? 45 : 0;
    const effort = {
      workedMinutes,
      billableMinutes,
      fieldMinutes: workedMinutes,
      billableFieldMinutes: billableMinutes,
      travelMinutes: 0,
      byActivity: { field: workedMinutes },
    };
    if (path === "/api/v1/me")
      return json({
        staffId,
        userId: staffId,
        displayName: "Ada",
        csrfToken: "fixture",
        offices: [
          {
            id: officeId,
            name: "North",
            permissions: ["dashboard.read"],
            employee: true,
            coordinator: state === "active",
            timeZone: "America/New_York",
          },
        ],
      });
    if (path === "/api/v1/dashboard")
      return json({
        officeId,
        rows: [{ ...job, version: step + 1 }],
        total: 1,
        asOf,
        personalEffort: effort,
      });
    if (path === "/api/v1/projects/" + id)
      return json({
        job: { ...job, version: step + 1, collectedPoints: step === 4 ? 125 : 0 },
        assignments: [{ staffId, displayName: "Ada", duty: "crew" }],
        tasks: [],
        history: [],
        effort,
        timeEntries:
          step === 0
            ? []
            : step === 1
              ? [original]
              : [
                  {
                    ...original,
                    id: second,
                    replacesId: first,
                    billable: false,
                    ...(step >= 3 && { voidedAt: asOf, voidReason: "Duplicate" }),
                  },
                  { ...original, voidedAt: asOf, voidReason: "Internal work" },
                ],
      });
    if (path.endsWith("/project.view")) return json({ id, version: step + 1 });
    expect(request.method()).toBe("POST");
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.headers()["if-match"]).toBe('"' + (step + 1) + '"');
    const key = request.headers()["idempotency-key"]!;
    expect(key).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);
    expect(commandKeys.has(key)).toBe(false);
    commandKeys.add(key);
    const [action, body] = actions[step]!;
    expect(path).toBe(`/api/v1/offices/${officeId}/commands/${action}`);
    expect(request.postDataJSON()).toEqual(body);
    step++;
    return json({ id, version: step + 1 });
  });
  await page.goto("/");
  await expect(page.getByText("My time across office assignments")).toBeVisible();
  await page.getByRole("button", { name: /250001/ }).click();
  if (state === "active") {
    await button("Record time").click();
    await page.getByRole("combobox", { name: "Activity", exact: true }).selectOption("field");
    await page.getByLabel(/Work start/).fill("2025-01-05T10:00");
    await page.getByLabel("Minutes worked").fill("45");
    await page.getByLabel("Billable", { exact: true }).check();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
    await button("Save time").click();
  } else {
    await expect(button("Correct time")).toBeVisible();
    await expect(button("Record time")).toHaveCount(0);
  }
  await button("Correct time").click();
  await page.getByLabel("Billable", { exact: true }).uncheck();
  await page.getByLabel("Reason for change").fill("Internal work");
  await button("Save correction").click();
  await expect(page.getByText("Replacement entry")).toBeVisible();
  await expect(page.getByText("Field · 45 min · Nonbillable")).toBeVisible();
  await button("Void entry").click();
  await page.getByLabel("Reason for change").fill("Duplicate");
  await button("Confirm void").click();
  await expect(page.getByText(/Voided.*Duplicate/)).toBeVisible();
  await expect(button("Correct time")).toHaveCount(0);
  if (state !== "active") {
    await expect(button("Void entry")).toHaveCount(0);
    await expect(button("Record time")).toHaveCount(0);
    expect(step).toBe(3);
    return;
  }
  await button("Update points").click();
  await page.getByLabel("Total collected points").fill("125");
  await button("Save point count").click();
  await expect(page.getByText("Collected points · 125 of 100 · 125%")).toBeVisible();
  await expect(page.getByText("250001 · field")).toBeVisible();
  expect(step).toBe(4);
}
