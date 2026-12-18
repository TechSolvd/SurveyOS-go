import { expect, test } from "@playwright/test";

test("hold and resume preserve the stage, archive and restore preserve the terminal job", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const id = "00000000-0000-4000-8000-000000000003";
  const asOf = "2026-01-05T15:00:00Z";
  const task = { id: "00000000-0000-4000-8000-000000000004", title: "Review", status: "open" };
  const job = {
    id,
    version: 1,
    name: "Station North",
    jobNumber: "260001",
    stage: "research",
    clientName: "Synthetic North",
    service: "Boundary",
    siteAddress: "22 Test Lane",
    held: false,
    openTasks: 1,
    openVisits: 0,
    createdAt: asOf,
    stageEnteredAt: asOf,
    holdReason: undefined as string | undefined,
    archivedAt: undefined as string | undefined,
  };
  const expected = [
    ["project.hold", { reason: "Awaiting access" }],
    ["task.status", { status: "cancelled" }],
    ["project.resume", {}],
    ["project.stage", { stage: "cancelled", reason: "Duplicate request" }],
    ["project.archive", {}],
    ["project.restore", { reason: "Reference survey" }],
  ] as const;
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.route("**/api/v1/**", (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const json = (value: unknown) => route.fulfill({ json: value });
    if (url.pathname === "/api/v1/me")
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
    if (url.pathname === "/api/v1/dashboard") {
      const archive = url.searchParams.get("queue") === "archive";
      const rows = archive === Boolean(job.archivedAt) ? [job] : [];
      return json({
        officeId,
        asOf,
        rows,
        total: rows.length,
        openVisits: 0,
        heldCount: job.held ? 1 : 0,
      });
    }
    if (url.pathname === "/api/v1/projects/" + id) {
      expect(job.archivedAt).toBeUndefined();
      return json({ job, history: [], assignments: [], tasks: [task] });
    }
    const action = url.pathname.split("/").at(-1)!;
    if (action === "project.view") return json({ id, version: job.version });
    expect(request.method()).toBe("POST");
    expect(request.headers()["if-match"]).toBe('"' + job.version + '"');
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.headers()["idempotency-key"]).toBeTruthy();
    const [operation, input] = expected[job.version - 1]!;
    expect(action).toBe(operation);
    expect(request.postDataJSON()).toEqual(
      action === "task.status" ? { id, childId: task.id, input } : { id, input },
    );
    switch (action) {
      case "project.hold":
        job.held = true;
        job.holdReason = "Awaiting access";
        break;
      case "task.status":
        expect(job.held).toBe(true);
        task.status = "cancelled";
        job.openTasks = 0;
        break;
      case "project.resume":
        job.held = false;
        job.holdReason = undefined;
        break;
      case "project.stage":
        job.stage = "cancelled";
        break;
      case "project.archive":
        job.archivedAt = asOf;
        break;
      case "project.restore":
        job.archivedAt = undefined;
        break;
    }
    job.version++;
    return json({ id, version: job.version });
  });

  await page.goto("/");
  await page.getByRole("button", { name: /260001/ }).click();
  await button("Hold project").click();
  await page.getByLabel("Hold reason").fill("Awaiting access");
  await button("Confirm hold").click();
  await expect(page.getByText("Hold reason · Awaiting access")).toBeVisible();
  await expect(button("Change stage")).toHaveCount(0);
  await button("Cancel project").click();
  await expect(page.getByLabel("Cancellation reason")).toBeVisible();
  await expect(page.getByLabel("Next stage")).toHaveCount(0);
  await expect(button("Save stage")).toBeDisabled();
  await expect(button("Start")).toHaveCount(0);
  page.once("dialog", (dialog) => dialog.accept());
  await button("Cancel task").click();
  await expect(button("Cancel task")).toHaveCount(0);
  await expect(button("Apply my draft to version 3")).toBeVisible();
  await button("Apply my draft to version 3").click();
  await expect(button("Save stage")).toBeEnabled();
  await button("Cancel").click();
  await button("Resume project").click();
  await button("Confirm resume").click();
  await expect(page.getByText("260001 · research", { exact: true })).toBeVisible();
  await button("Change stage").click();
  await page.getByLabel("Next stage").selectOption("cancelled");
  await page.getByLabel("Cancellation reason").fill("Duplicate request");
  await button("Save stage").click();
  await button("Archive project").click();
  await button("Confirm archive").click();
  await expect(page.getByText("No assigned work")).toBeVisible();
  await button("Job archive").click();
  await expect(page.getByText("1 archived job")).toBeVisible();
  await button("Restore project").click();
  await page.getByLabel("Restore reason").fill("Reference survey");
  await button("Confirm restore").click();
  await expect(page.getByText("No archived jobs")).toBeVisible();
  await button("Jobs").click();
  await page.getByRole("button", { name: /260001/ }).click();
  await expect(page.getByText("260001 · cancelled", { exact: true })).toBeVisible();
  await expect(button("Change stage")).toHaveCount(0);
  await expect(button("Add task")).toHaveCount(0);
  expect(job.version).toBe(7);
});
