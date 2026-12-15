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
