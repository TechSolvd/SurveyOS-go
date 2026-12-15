import { expect, test } from "@playwright/test";

const north = "00000000-0000-4000-8000-000000000001";
const south = "00000000-0000-4000-8000-000000000002";

test("signed out employees can reach the backend login by keyboard", async ({ page }) => {
  await page.route("**/api/v1/me", (route) =>
    route.fulfill({ status: 401, json: { code: "unauthorized", requestId: "case-1" } }),
  );
  await page.goto("/");
  const login = page.getByRole("link", { name: "Sign in" });
  await expect(login).toHaveAttribute("href", "/auth/login");
  await page.keyboard.press("Tab");
  await expect(login).toBeFocused();
  await expect(login).toHaveCSS("outline-style", "solid");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test("keyboard office change clears the prior view and sign-out removes session data", async ({
  page,
}) => {
  await page.route("**/api/v1/me", (route) =>
    route.fulfill({
      json: {
        userId: "00000000-0000-4000-8000-000000000003",
        displayName: "Ada Test",
        csrfToken: "synthetic",
        offices: [
          { id: north, name: "North", permissions: ["dashboard.read"] },
          { id: south, name: "South", permissions: ["grants.manage"] },
        ],
      },
    }),
  );
  let dashboardReads = 0;
  await page.route("**/api/v1/dashboard?*", (route) => {
    dashboardReads++;
    expect(new URL(route.request().url()).searchParams.get("officeId")).toBe(north);
    return route.fulfill({
      json: { asOf: "2026-01-15T15:00:00Z", officeId: north, total: 0, rows: [] },
    });
  });
  await page.route("**/api/v1/logout", (route) => {
    expect(route.request().method()).toBe("POST");
    expect(route.request().headers()["x-csrf-token"]).toBe("synthetic");
    return route.fulfill({ status: 204 });
  });
  await page.goto("/");
  const office = page.getByRole("combobox", { name: "Office" });
  await expect(office).toBeVisible();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Tab");
  await expect(office).toBeFocused();
  await office.press("ArrowDown");
  await expect(page.getByText("No assigned work")).toBeVisible();
  await office.press("ArrowDown");
  await expect(page.getByText("No dashboard access")).toBeVisible();
  await expect(page.getByText("No assigned work")).toHaveCount(0);
  expect(dashboardReads).toBe(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
  await expect(page.getByText("Ada Test")).toHaveCount(0);
  const stored = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]));
  expect(stored).not.toMatch(/synthetic|Ada Test/);
});

test("an administrator can explicitly end office membership without reading work or audit records", async ({
  page,
}) => {
  const staffId = "00000000-0000-4000-8000-000000000099";
  const routes: string[] = [];
  let ended = false;
  await page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    routes.push(path);
    if (path === "/api/v1/me")
      return route.fulfill({
        json: {
          userId: "00000000-0000-4000-8000-000000000003",
          displayName: "Dee Test",
          csrfToken: "synthetic",
          offices: [{ id: north, name: "North", permissions: ["grants.manage"] }],
        },
      });
    if (path === "/api/v1/members")
      return route.fulfill({
        json: [
          {
            staffId,
            displayName: "Cal Test",
            version: ended ? 3 : 2,
            roles: ended ? [] : ["employee"],
          },
        ],
      });
    if (path === `/api/v1/offices/${north}/members/${staffId}/roles`) {
      expect(req.method()).toBe("PUT");
      expect(req.postDataJSON()).toEqual({ roles: [] });
      expect(req.headers()["if-match"]).toBe('"2"');
      expect(req.headers()["x-csrf-token"]).toBe("synthetic");
      ended = true;
      return route.fulfill({ json: { version: 3 } });
    }
    return route.abort();
  });
  await page.goto("/");
  await page.getByRole("button", { name: "Manage roles" }).click();
  await page.getByRole("button", { name: "Edit Cal Test" }).click();
  await page.getByLabel("Employee").uncheck();
  await page.getByRole("button", { name: "End membership" }).click();
  expect(ended).toBe(false);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole("button", { name: "Confirm end membership" }).click();
  await expect(page.getByText("Membership ended")).toBeVisible();
  expect(routes).not.toContain("/api/v1/dashboard");
  expect(routes).not.toContain("/api/v1/audit");
});
