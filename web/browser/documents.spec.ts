import { expect, test, type Page } from "@playwright/test";

const officeId = "00000000-0000-4000-8000-000000000001";
const id = "00000000-0000-4000-8000-000000000002";
const employee = {
  userId: id,
  displayName: "Synthetic user",
  csrfToken: "fixture",
  offices: [{ id: officeId, name: "North", permissions: ["dashboard.read"], employee: true }],
};
const date = "2026-12-15T14:00:00Z";
const job = {
  id,
  version: 3,
  name: "East",
  jobNumber: "260001",
  clientName: "Fixture",
  siteAddress: "Test Lane",
  service: "Boundary",
  stage: "research",
  createdAt: date,
  stageEnteredAt: date,
  held: false,
  openTasks: 0,
};
const item = {
  id: "v1",
  documentId: "document",
  title: "Plat",
  filename: "plat.pdf",
  state: "ready",
  currentReady: true,
  category: "operational",
  createdAt: date,
  size: 4,
  number: 1,
  retired: false,
};
const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
async function fit(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
}

test("employee can retry an uncertain replacement and still download the prior ready version", async ({
  page,
}) => {
  const path = "/api/v1/offices/" + officeId + "/projects/" + id + "/documents/operational";
  const keys: string[] = [];
  let uploaded = false;
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url()).pathname;
    const json = (data: unknown, status = 200) => route.fulfill({ json: data, status });
    if (url === "/api/v1/me") return json(employee);
    if (url === "/api/v1/dashboard") return json({ officeId, rows: [job], total: 1, asOf: date });
    if (url.endsWith("/project.view")) return json({ id, version: 3 });
    if (url === "/api/v1/projects/" + id)
      return json({
        job: { ...job, version: uploaded ? 4 : 3 },
        tasks: [],
        assignments: [],
        history: [],
        documentVersionCount: uploaded ? 2 : 1,
      });
    if (url === path + "/document/v1")
      return route.fulfill({
        body: "fake",
        headers: {
          "Content-Disposition": 'attachment; filename="plat.pdf"',
          "Content-Type": "application/octet-stream",
        },
      });
    expect(url).toBe(path);
    if (request.method() === "GET")
      return json({
        version: uploaded ? 4 : 3,
        versions: uploaded
          ? [item, { ...item, id: "v2", number: 2, state: "quarantine", currentReady: false }]
          : [item],
      });
    const headers = request.headers();
    expect(headers["if-match"]).toBe('"3"');
    expect(headers["x-csrf-token"]).toBe("fixture");
    expect(headers["content-type"]).toContain("multipart/form-data");
    const parts = await new Response(new Uint8Array(request.postDataBuffer()!), {
      headers: { "Content-Type": headers["content-type"]! },
    }).formData();
    expect(parts.get("documentId")).toBe("document");
    expect(parts.get("title")).toBe("Plat");
    const file = parts.get("file") as File;
    expect(file.name).toBe("plat.pdf");
    expect(Buffer.from(await file.arrayBuffer())).toEqual(Buffer.from("fake"));
    keys.push(headers["idempotency-key"]!);
    if (keys.length === 1) return json({ code: "unknown" }, 503);
    uploaded = true;
    return json({ id: "v2", version: 4 }, 202);
  });
  await page.goto("/");
  await page.getByRole("button", { name: /260001/ }).click();
  await button(page, "Operational").press("Enter");
  await expect(button(page, "Proposal evidence")).toHaveCount(0);
  await expect(button(page, "Billing")).toHaveCount(0);
  await expect(button(page, "Retire v1")).toHaveCount(0);
  await button(page, "Add version").click();
  await page
    .getByLabel("File (PDF")
    .setInputFiles({ name: "plat.pdf", mimeType: "application/pdf", buffer: Buffer.from("fake") });
  await fit(page);
  await button(page, "Upload for review").press("Enter");
  await expect(button(page, "Retry")).toBeVisible();
  await page.getByRole("button", { name: /Back to results/ }).click();
  await page.getByRole("button", { name: /260001/ }).click();
  await button(page, "Operational").click();
  await button(page, "Retry").press("Enter");
  await expect(page.getByText("Pending review")).toBeVisible();
  await expect(page.getByText("Current ready version")).toBeVisible();
  await expect(page.getByText("Private documents · 2 versions")).toBeVisible();
  expect(keys[0]).toMatch(/^[a-f0-9-]{36}$/);
  expect(keys).toEqual([keys[0], keys[0]]);
  await expect(button(page, "Download v2")).toHaveCount(0);
  await fit(page);
  const download = page.waitForEvent("download");
  await button(page, "Download v1").press("Enter");
  expect((await download).suggestedFilename()).toBe("plat.pdf");
});

test("system administrator adds a disabled S3 backend, checks it and enables it", async ({
  page,
}) => {
  const actions: string[] = [];
  await page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === "/api/v1/me")
      return route.fulfill({
        json: {
          ...employee,
          storageAdmin: true,
          offices: [{ id: officeId, name: "North", permissions: [] }],
        },
      });
    expect(url.pathname).toBe("/api/v1/storage");
    expect(url.search).toBe("");
    if (req.method() === "GET")
      return route.fulfill({
        json: {
          version: 1 + actions.length,
          backends: actions.length
            ? [
                {
                  id,
                  name: "Archive",
                  kind: "s3",
                  endpoint: "https://storage.example.test",
                  region: "test",
                  bucket: "survey-private",
                  pathStyle: true,
                  enabled: actions.includes("enable"),
                  primary: actions.includes("enable"),
                  health: actions.includes("probe") ? "healthy" : "unknown",
                },
              ]
            : [],
          jobs: [],
        },
      });
    expect(req.headers()["x-csrf-token"]).toBe("fixture");
    expect(req.headers()["if-match"]).toBe('"' + (1 + actions.length) + '"');
    const command = req.postDataJSON() as { action: string };
    actions.push(command.action);
    if (command.action === "create")
      expect(command).toEqual({
        name: "Archive",
        kind: "s3",
        action: "create",
        endpoint: "https://storage.example.test",
        region: "test",
        bucket: "survey-private",
        pathStyle: true,
        accessKey: "fixture-id",
        secretKey: "fixture-secret",
      });
    else expect(command).toEqual({ action: command.action, id });
    return route.fulfill({ json: { id, version: 1 + actions.length } });
  });
  await page.goto("/");
  await button(page, "Manage storage").click();
  await button(page, "Add backend").click();
  await page.getByLabel("Backend name").fill("Archive");
  await page.getByLabel("Bucket").fill("survey-private");
  await page.getByLabel("Region", { exact: true }).fill("test");
  await page.getByLabel("HTTPS endpoint").fill("https://storage.example.test");
  await page.getByLabel("Use path-style addressing").check();
  await page.getByLabel("Access key ID").fill("fixture-id");
  await page.getByLabel("Secret access key").fill("fixture-secret");
  await fit(page);
  await button(page, "Create backend").press("Enter");
  await expect(button(page, "Enable")).toBeDisabled();
  await expect(page.getByLabel("Secret access key")).toHaveCount(0);
  await expect(button(page, "Check connection")).toBeEnabled();
  await button(page, "Check connection").press("Enter");
  await expect(button(page, "Enable")).toBeEnabled();
  await button(page, "Enable").press("Enter");
  await expect(page.getByText("Primary", { exact: true })).toBeVisible();
  expect(actions).toEqual(["create", "probe", "enable"]);
  await fit(page);
});

const backend = {
  id,
  name: "Archive",
  kind: "s3",
  endpoint: "https://storage.example.test",
  region: "test",
  bucket: "survey-private",
  pathStyle: true,
  enabled: true,
  primary: true,
  health: "healthy",
  references: 8,
  pendingUploads: 0,
  orphans: 2,
  unavailable: 1,
  corrupt: 1,
  verified: 6,
};
async function openSettings(page: Page) {
  await page.route("**/api/v1/me", (route) =>
    route.fulfill({
      json: {
        ...employee,
        storageAdmin: true,
        offices: [{ id: officeId, name: "North", permissions: [] }],
      },
    }),
  );
  await page.goto("/");
  await button(page, "Manage storage").click();
  await expect(page.getByRole("heading", { name: "Archive", exact: true })).toBeVisible();
  await expect(page.getByText("Private documents")).toHaveCount(0);
}

test("an uncertain check retries the same command, stale credentials require review and revocation clears settings", async ({
  page,
}) => {
  let version = 2;
  const probeKeys: string[] = [];
  await page.route("**/api/v1/storage", (route) => {
    const req = route.request();
    if (req.method() === "GET")
      return route.fulfill({ json: { version, backends: [backend], jobs: [] } });
    expect(req.headers()["if-match"]).toBe('"' + version + '"');
    expect(req.headers()["x-csrf-token"]).toBe("fixture");
    const command = req.postDataJSON() as { action: string };
    if (command.action === "probe") {
      probeKeys.push(req.headers()["idempotency-key"]!);
      if (probeKeys.length === 1)
        return route.fulfill({ status: 503, json: { code: "unavailable" } });
      version++;
      return route.fulfill({ json: { id, version } });
    }
    if ("secretKey" in command && command.secretKey === "invalid-key") {
      return route.fulfill({ status: 422, json: { code: "invalid" } });
    }
    expect(command).toEqual({
      action: "rotate",
      id,
      accessKey: "synthetic-id",
      secretKey: "synthetic-key",
    });
    if (version === 3) {
      version++;
      return route.fulfill({ status: 412, json: { code: "stale" } });
    }
    return route.fulfill({ status: 403, json: { code: "forbidden" } });
  });
  await openSettings(page);
  await button(page, "Check connection").click();
  await expect(button(page, "Retry")).toBeVisible();
  await button(page, "Close settings").click();
  await button(page, "Manage storage").click();
  await button(page, "Retry").click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  expect(probeKeys[0]).toMatch(/^[a-f0-9-]{36}$/);
  expect(probeKeys).toEqual([probeKeys[0], probeKeys[0]]);
  await button(page, "Rotate credentials").click();
  await expect(page.getByLabel("Secret access key")).toHaveValue("");
  await page.getByLabel("Access key ID").fill("synthetic-id");
  await page.getByLabel("Secret access key").fill("invalid-key");
  await button(page, "Replace credentials").click();
  await expect(page.getByText(/Unable to save/)).toBeVisible();
  await expect(page.getByText("Primary", { exact: true })).toBeVisible();
  await expect(page.getByText("Health · healthy", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Access key ID")).toHaveValue("synthetic-id");
  await page.getByLabel("Secret access key").fill("synthetic-key");
  await button(page, "Replace credentials").click();
  await expect(page.getByText(/Conflict\./)).toBeVisible();
  await expect(button(page, "Replace credentials")).toBeDisabled();
  await expect(page.getByLabel("Secret access key")).toHaveValue("synthetic-key");
  await button(page, "Apply my draft to version 4").click();
  await button(page, "Replace credentials").click();
  await expect(page.getByText(/records are unavailable/)).toBeVisible();
  await expect(page.getByText("Archive", { exact: true })).toHaveCount(0);
  await expect(page.getByLabel("Secret access key")).toHaveCount(0);
  await expect(button(page, "Add backend")).toHaveCount(0);
});

test("a conflicting switch shows the winning primary and retirement requires a drained backend", async ({
  page,
}) => {
  let version = 7;
  let remaining = 2;
  let retired = false;
  const other = {
    ...backend,
    id: officeId,
    name: "Current",
    bucket: "other-private",
    references: 0,
    verified: 0,
    unavailable: 0,
    corrupt: 0,
    orphans: 0,
  };
  const commands: string[] = [];
  await page.route("**/api/v1/storage", (route) => {
    const req = route.request();
    if (req.method() === "GET") {
      const archive = {
        ...backend,
        primary: version === 7,
        enabled: version < 9,
        references: remaining,
        verified: 0,
        unavailable: remaining ? 1 : 0,
        corrupt: remaining ? 1 : 0,
      };
      return route.fulfill({
        json: {
          version,
          backends: [...(retired ? [] : [archive]), { ...other, primary: version !== 7 }],
          jobs: [],
        },
      });
    }
    const command = req.postDataJSON() as { action: string };
    commands.push(command.action);
    expect(req.headers()["if-match"]).toBe('"' + version + '"');
    version++;
    if (command.action === "primary") {
      expect(command).toEqual({ action: "primary", id: other.id });
      return route.fulfill({ status: 412, json: { code: "stale" } });
    }
    expect(command).toEqual({ action: command.action, id });
    if (command.action === "retire") {
      expect(remaining).toBe(0);
      retired = true;
    }
    return route.fulfill({ json: { id, version } });
  });
  await openSettings(page);
  const archive = page.getByRole("group", { name: "Archive", exact: true });
  await expect(archive.getByText(/1 unavailable/)).toBeVisible();
  await expect(archive.getByText(/1 corrupt/)).toBeVisible();
  await expect(archive.getByText(/2 orphan/)).toBeVisible();
  await button(page, "Make primary").click();
  await expect(page.getByText(/Conflict\./)).toBeVisible();
  await expect(
    page.getByRole("group", { name: "Current", exact: true }).getByText("Primary", { exact: true }),
  ).toBeVisible();
  await archive.getByRole("button", { name: "Disable", exact: true }).click();
  await expect(archive.getByText("Disabled", { exact: true })).toBeVisible();
  await expect(archive.getByText(/Migrate all referenced versions/)).toBeVisible();
  await expect(button(page, "Retire backend")).toHaveCount(0);
  remaining = 0;
  await button(page, "Refresh").click();
  await expect(archive.getByText("Eligible for retirement.")).toBeVisible();
  await fit(page);
  page.once("dialog", (dialog) => dialog.dismiss());
  await button(page, "Retire backend").click();
  expect(commands).toEqual(["primary", "disable"]);
  page.once("dialog", (dialog) => dialog.accept());
  await button(page, "Retire backend").click();
  await expect(archive).toHaveCount(0);
  expect(commands).toEqual(["primary", "disable", "retire"]);
});

test("a disappearing migration destination requires a new explicit choice", async ({ page }) => {
  let version = 1;
  const commands: unknown[] = [];
  const first = { ...backend, id: officeId, name: "East", references: 0 };
  const second = {
    ...first,
    id: "00000000-0000-4000-8000-000000000003",
    name: "West",
    primary: false,
  };
  await page.route("**/api/v1/storage", (route) => {
    const req = route.request();
    if (req.method() === "GET")
      return route.fulfill({
        json: {
          version,
          backends: [
            { ...backend, primary: false },
            { ...first, health: version === 1 ? "healthy" : "failed" },
            second,
          ],
          jobs: [],
        },
      });
    commands.push(req.postDataJSON());
    return route.fulfill({ json: { id, version: ++version } });
  });
  await openSettings(page);
  await button(page, "Migrate documents").click();
  const choice = page.getByRole("combobox", { name: "Destination" });
  await choice.selectOption(first.id);
  await button(page, "Refresh").click();
  await expect(choice).toHaveValue(first.id);
  version++;
  await button(page, "Refresh").click();
  await button(page, "Apply my draft to version 2").click();
  await expect(choice).toHaveValue("");
  await expect(button(page, "Start migration")).toBeDisabled();
  expect(commands).toEqual([]);
  await choice.selectOption(second.id);
  await button(page, "Start migration").click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  expect(commands).toEqual([{ action: "migrate", id, destination: second.id }]);
});
