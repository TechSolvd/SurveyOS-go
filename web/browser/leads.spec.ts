import { expect, test } from "@playwright/test";

test("a coordinator records an inquiry, qualifies it and converts with a new client", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const id = "00000000-0000-4000-8000-000000000003";
  const projectId = "00000000-0000-4000-8000-000000000004";
  const asOf = "2026-01-05T15:00:00Z";
  const inquiry = {
    prospectName: "Sam Example",
    company: "Fictional Co",
    phone: "555",
    service: "Boundary",
    siteAddress: "Test Site",
    priority: "high",
    estimatedFee: "900.50",
    ownerId: staffId,
    nextFollowupAt: "2026-01-05T15:00:00.000Z",
  };
  const actions: string[] = [];
  const fit = async () =>
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const json = (data: unknown, status = 200) => route.fulfill({ json: data, status });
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
    if (req.method() === "GET") expect(url.searchParams.get("officeId")).toBe(officeId);
    if (path === "/api/v1/dashboard")
      return json({ officeId, asOf, total: 0, rows: [], dueLeadCount: 0, leadReminders: [] });
    if (path === "/api/v1/workers") return json([{ staffId, displayName: "Ada Test" }]);
    if (path === "/api/v1/clients") {
      expect(url.searchParams.get("q")).toBe("Fictional Co");
      return json({ rows: [] });
    }
    if (path === "/api/v1/leads") {
      const terminal = url.searchParams.get("queue") === "terminal";
      const version = actions.length;
      const rows =
        version > 0 && terminal === (version === 3)
          ? [
              {
                id,
                ...inquiry,
                ownerName: "Ada Test",
                createdAt: asOf,
                version,
                status: version === 1 ? "new" : version === 2 ? "qualified" : "converted",
                originalInquiry: inquiry,
                followups: [],
                projectId: terminal ? projectId : undefined,
              },
            ]
          : [];
      return json({ rows, asOf, total: rows.length });
    }
    if (path === "/api/v1/projects/" + projectId)
      return json({
        documentVersionCount: 0,
        job: {
          leadId: id,
          id: projectId,
          jobNumber: "P-260001",
          name: "Survey Lot A",
          siteAddress: "Test Site",
          service: "Boundary",
          clientName: "Fictional Co",
          version: 1,
          createdAt: asOf,
          stageEnteredAt: asOf,
          stage: "quote",
          held: false,
          openTasks: 0,
        },
        history: [],
        tasks: [],
        assignments: [],
      });
    expect(req.method()).toBe("POST");
    expect(req.headers()["x-csrf-token"]).toBe("fixture");
    expect(req.headers()["idempotency-key"]).toMatch(/^[a-f0-9-]{36}$/);
    const action = path.split("/").at(-1)!;
    expect(path).toBe(`/api/v1/offices/${officeId}/commands/${action}`);
    actions.push(action);
    if (action === "lead.create") {
      expect(req.headers()["if-match"]).toBeUndefined();
      expect(req.postDataJSON()).toEqual({ input: inquiry });
      return json({ id, version: 1 }, 201);
    }
    if (action === "lead.status") {
      expect(req.headers()["if-match"]).toBe('"1"');
      expect(req.postDataJSON()).toEqual({ id, input: { status: "qualified" } });
      return json({ id, version: 2 });
    }
    expect(action).toBe("lead.convert");
    expect(req.headers()["if-match"]).toBe('"2"');
    expect(req.postDataJSON()).toEqual({
      id,
      input: {
        name: "Survey Lot A",
        proposal: true,
        kind: "organization",
        clientName: "Fictional Co",
        billingAddress: "Test Billing Address",
      },
    });
    return json({ id: projectId, version: 1 }, 201);
  });
  await page.goto("/");
  await button("Leads").press("Enter");
  await button("New lead").click();
  await page.getByLabel("Prospect name").fill(inquiry.prospectName);
  await page.getByLabel("Company").fill(inquiry.company);
  await page.getByLabel("Phone").fill(inquiry.phone);
  await page.getByLabel("Service").fill(inquiry.service);
  await page.getByLabel("Site address").fill(inquiry.siteAddress);
  await page.getByLabel("Priority").selectOption("high");
  await page.getByLabel("Owner").selectOption(staffId);
  await page.getByLabel("Estimated fee").fill(inquiry.estimatedFee);
  await page.getByLabel("Next contact").fill("2026-01-05T10:00");
  await fit();
  await button("Create lead").click();
  await button("Qualify").click();
  await button("Convert lead").click();
  await page.getByLabel("Create a new client").check();
  await page.getByLabel("Billing address").fill("Test Billing Address");
  await page.getByLabel("Job name").fill("Survey Lot A");
  await page.getByLabel("Number format").selectOption("proposal");
  await fit();
  await button("Create project").press("Enter");
  await expect(page.getByRole("heading", { name: "Survey Lot A" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Private documents · 0 versions" })).toBeVisible();
  await page.getByRole("button", { name: /Back to results/ }).click();
  await expect(page.getByText("No leads on this page.")).toBeVisible();
  await button("Terminal").click();
  await expect(button("Open linked project")).toBeVisible();
  await expect(button("Convert lead")).toHaveCount(0);
  expect(actions).toEqual(["lead.create", "lead.status", "lead.convert"]);
});
