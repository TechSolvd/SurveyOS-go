import { expect, test } from "@playwright/test";

test("a coordinator updates primary control and reconciles included surface totals", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const id = "00000000-0000-4000-8000-000000000003";
  const controlId = "00000000-0000-4000-8000-000000000004";
  const surfaceId = "00000000-0000-4000-8000-000000000005";
  const asOf = "2026-01-05T13:00:00Z";
  const job = {
    id,
    name: "East parcel",
    clientName: "Test Co",
    siteAddress: "Test Road",
    service: "Boundary",
    jobNumber: "260001",
    stage: "field",
    held: false,
    openTasks: 0,
    version: 1,
    createdAt: asOf,
    stageEnteredAt: asOf,
  };
  const control = {
    recordType: "control",
    pointNumber: "0002",
    northing: "230.05",
    easting: "0098",
    elevation: "0",
    units: "ft",
    systemName: "Local",
    horizontalDatum: "Site grid",
    verticalDatum: "Local zero",
    source: "Field book",
  };
  const expected = [
    control,
    { recordType: "primary", controlId },
    { recordType: "include", surfaceId, included: true },
  ];
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const fit = async () =>
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  let actions = 0;
  await page.route("**/api/v1/**", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const json = (data: unknown) => route.fulfill({ json: data });
    if (path === "/api/v1/me")
      return json({
        userId: staffId,
        staffId,
        displayName: "Cal Test",
        csrfToken: "fixture",
        offices: [
          { id: officeId, name: "North", coordinator: true, permissions: ["dashboard.read"] },
        ],
      });
    if (path === "/api/v1/dashboard") return json({ officeId, asOf, rows: [job], total: 1 });
    if (path.endsWith("/project.view")) return json({ id, version: 1 });
    if (path === "/api/v1/projects/" + id) {
      const included = actions === 3;
      return json({
        job: { ...job, version: actions + 1 },
        assignments: [],
        tasks: [],
        history: [],
        production: {
          records: [
            { ...control, id: "first", pointNumber: "0001", isPrimary: actions < 2 },
            ...(actions ? [{ ...control, id: controlId, isPrimary: actions >= 2 }] : []),
            {
              recordType: "limits",
              lotSqft: "10000",
              allowedPercent: "20",
              source: "Filed limits",
            },
            {
              recordType: "surface",
              id: "roof",
              category: "Building",
              description: "Roof",
              areaSqft: "1500",
              included: true,
            },
            {
              recordType: "surface",
              id: surfaceId,
              category: "Drive",
              description: "Driveway",
              areaSqft: "600",
              included,
            },
            {
              recordType: "surface",
              id: "path",
              category: "Path",
              description: "Path",
              areaSqft: "100",
              included: false,
            },
          ],
          area: {
            lotSqft: "10000",
            allowance: "2000",
            usedSqft: included ? "2100" : "1500",
            remainingSqft: included ? "-100" : "500",
            usagePercent: included ? "105" : "75",
            lotPercent: included ? "21" : "15",
          },
        },
      });
    }
    expect(path).toBe("/api/v1/offices/" + officeId + "/commands/project.production");
    expect(request.headers()["if-match"]).toBe('"' + (actions + 1) + '"');
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.headers()["idempotency-key"]).toMatch(/^[a-f0-9-]{36}$/);
    expect(request.postDataJSON()).toEqual({ id, input: { record: expected[actions] } });
    actions++;
    return json({ id, version: actions + 1 });
  });
  await page.goto("/");
  await page.getByRole("button", { name: /260001/ }).press("Enter");
  await button("Open plat summary").click();
  await expect(page.getByText(/Primary control · 0001/)).toBeVisible();
  await button("Control point").click();
  for (const [key, value] of Object.entries(control)) {
    if (key !== "recordType" && key !== "verticalDatum")
      await page.locator('input[name="' + key + '"]').fill(value);
  }
  await button("Save record").click();
  await expect(page.getByText("Enter a vertical datum for the elevation.")).toBeVisible();
  await page.getByLabel("Vertical datum").fill(control.verticalDatum);
  await fit();
  await button("Save record").press("Enter");
  await button("Use 0002 as primary").click();
  await expect(page.getByText(/Primary control · 0002/)).toBeVisible();
  await expect(page.getByText(/Primary control · 0001/)).toHaveCount(0);
  await button("Include Driveway").click();
  for (const value of ["2100", "-100", "105%", "21%"])
    await expect(page.getByText(value, { exact: true })).toBeVisible();
  await fit();
  expect(actions).toBe(3);
});
