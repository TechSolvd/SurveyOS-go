import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { App } from "./App";

const north = {
  id: "00000000-0000-4000-8000-000000000001",
  name: "North",
  permissions: ["dashboard.read"],
};
const south = { ...north, id: "00000000-0000-4000-8000-000000000002", name: "South" };
const employee = {
  userId: "00000000-0000-4000-8000-000000000003",
  displayName: "Ada Test",
  csrfToken: "session-bound",
  offices: [north],
};
const home = { officeId: north.id, asOf: "2026-01-15T15:00:00Z", total: 0, rows: [] };
const failure = (status: number) =>
  Response.json({ code: "denied", requestId: "case-7" }, { status });

function start(...responses: Response[]) {
  const request = vi.fn(async (_url: string, _options?: RequestInit) => {
    const reply = responses.shift();
    if (!reply) throw new Error("Unexpected request");
    return reply;
  });
  vi.stubGlobal("fetch", request);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );
  return { request, client };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("starts sign-in on the server without selecting an office", async () => {
  const { request } = start(failure(401));
  expect((await screen.findByRole("link", { name: /sign in/i })).getAttribute("href")).toBe(
    "/auth/login",
  );
  expect(request).toHaveBeenCalledTimes(1);
});

it("shows real emptiness and clears private data after a CSRF-protected sign-out", async () => {
  const { request, client } = start(
    Response.json(employee),
    Response.json(home),
    new Response(null, { status: 204 }),
  );
  await screen.findByText(/no assigned work/i);
  expect(request.mock.calls[1]?.[0]).toBe("/api/v1/dashboard?officeId=" + north.id);
  fireEvent.click(screen.getByRole("button", { name: /sign out/i }));
  await screen.findByRole("link", { name: /sign in/i });
  const [path, options] = request.mock.calls[2]!;
  expect(path).toBe("/api/v1/logout");
  expect(options?.method).toBe("POST");
  expect(new Headers(options?.headers).get("X-CSRF-Token")).toBe(employee.csrfToken);
  expect(screen.queryByText(employee.displayName)).toBeNull();
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain(employee.csrfToken);
  expect(request).toHaveBeenCalledTimes(3);
});

it("requires an explicit office choice and hides work when switching to administrative access", async () => {
  const { request } = start(
    Response.json({ ...employee, offices: [north, { ...south, permissions: ["grants.manage"] }] }),
    Response.json(home),
  );
  const offices = await screen.findByRole("combobox", { name: /office/i });
  expect(request).toHaveBeenCalledTimes(1);
  fireEvent.change(offices, { target: { value: north.id } });
  await screen.findByText(/no assigned work/i);
  fireEvent.change(offices, { target: { value: south.id } });
  await screen.findByText(/no dashboard access/i);
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("removes employee data when dashboard authorization expires", async () => {
  const { client } = start(Response.json(employee), failure(401));
  await screen.findByRole("link", { name: /sign in/i });
  expect(screen.queryByText(employee.displayName)).toBeNull();
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain(employee.csrfToken);
});

it("keeps a failed request distinct from an empty office and supports retry", async () => {
  const { request } = start(Response.json(employee), failure(503), Response.json(home));
  fireEvent.click(await screen.findByRole("button", { name: /retry/i }));
  await screen.findByText(/no assigned work/i);
  expect(request).toHaveBeenCalledTimes(3);
});

it("does not treat a denied office as empty", async () => {
  const { request } = start(Response.json(employee), failure(403));
  await screen.findByText(/no dashboard access/i);
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("does not render the previous principal's data on a session change", async () => {
  const { client } = start(
    Response.json(employee),
    Response.json(home),
    Response.json({
      ...employee,
      userId: "00000000-0000-4000-8000-000000000004",
      displayName: "Dee Test",
      csrfToken: "other",
      offices: [],
    }),
  );
  await screen.findByText(/no assigned work/i);
  await client.invalidateQueries({ queryKey: ["session"] });
  await screen.findByText("Dee Test");
  await waitFor(() => expect(JSON.stringify(client.getQueriesData({}))).not.toContain(north.id));
  expect(screen.queryByText(employee.displayName)).toBeNull();
});

it("requires a confirmed sign-out before discarding a current session", async () => {
  const { request } = start(
    Response.json(employee),
    Response.json(home),
    failure(503),
    new Response(null, { status: 204 }),
  );
  await screen.findByText(/no assigned work/i);
  const signOut = screen.getByRole("button", { name: "Sign out" });
  fireEvent.click(signOut);
  await screen.findByText(/sign out failed/i);
  expect(screen.getByText(employee.displayName)).toBeDefined();
  expect(request).toHaveBeenCalledTimes(3);
  fireEvent.click(signOut);
  await screen.findByRole("link", { name: "Sign in" });
  expect(request).toHaveBeenCalledTimes(4);
});

it("rejects a mismatched office response and never renders it as empty work", async () => {
  start(Response.json(employee), Response.json({ ...home, officeId: south.id }));
  await screen.findByRole("alert");
  expect(screen.queryByText(/no assigned work/i)).toBeNull();
});
