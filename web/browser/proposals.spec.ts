import { expect, test } from "@playwright/test";

test("a coordinator issues a proposal and accepts it with ready evidence under the original digits", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const id = "00000000-0000-4000-8000-000000000003";
  const childId = "00000000-0000-4000-8000-000000000004";
  const evidenceVersionId = "00000000-0000-4000-8000-000000000005";
  const asOf = "2026-01-05T15:00:00Z";
  const terms = {
    recipient: "Fictional Co",
    scope: "Survey eastern parcel",
    deliverables: "Plat",
    timeline: "Two weeks",
    fee: "900.50",
    deposit: "0",
    validUntil: "2026-02-01",
  };
  const job = {
    id,
    version: 1,
    name: "Survey East",
    jobNumber: "P-260001",
    stage: "quote",
    clientName: terms.recipient,
    service: "Boundary",
    siteAddress: "14 Test Lane",
    held: false,
    openTasks: 0,
    createdAt: asOf,
    stageEnteredAt: asOf,
  };
  const decision = {
    decisionMaker: "Sam Example",
    decidedAt: "2026-01-05T15:30:00.000Z",
    evidenceVersionId,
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
    if (path === "/api/v1/projects/" + id) {
      const status = ["draft", "sent", "accepted"][actions.length - 1];
      const accepted = status === "accepted";
      return json({
        job: {
          ...job,
          version: actions.length + 1,
          ...(accepted && { jobNumber: "260001", stage: "research" }),
        },
        history: [],
        assignments: [],
        tasks: [],
        proposals: status
          ? [
              {
                id: childId,
                revision: 1,
                number: job.jobNumber,
                status,
                terms,
                createdAt: asOf,
                ...(status !== "draft" && { sentAt: asOf }),
                ...(accepted && {
                  ...decision,
                  recordedBy: staffId,
                  recordedAt: decision.decidedAt,
                }),
              },
            ]
          : [],
      });
    }
    if (path === "/api/v1/offices/" + officeId + "/projects/" + id + "/documents/proposal") {
      const proof = {
        id: evidenceVersionId,
        documentId: "doc",
        title: "Approval",
        filename: "evidence.pdf",
        category: "proposal",
        state: "ready",
        number: 1,
        createdAt: asOf,
        retired: false,
        size: 4,
      };
      return json({
        version: 3,
        versions: [
          { ...proof, id: "retired", retired: true },
          { ...proof, id: "pending", state: "quarantine" },
          { ...proof, id: "damaged", state: "unavailable" },
          { ...proof, id: "wrong", category: "operational" },
          proof,
        ],
      });
    }
    expect(request.method()).toBe("POST");
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.headers()["idempotency-key"]).toMatch(/^[a-f0-9-]{36}$/);
    if (path.endsWith("/project.view")) return json({ id, version: 1 });
    expect(request.headers()["if-match"]).toBe('"' + (actions.length + 1) + '"');
    const action = path.split("/").at(-1)!;
    expect(action).toBe(["proposal.draft", "proposal.send", "proposal.decide"][actions.length]);
    expect(request.postDataJSON()).toEqual(
      [
        { id, input: { terms } },
        { id, childId, input: {} },
        { id, childId, input: { ...decision, outcome: "accepted" } },
      ][actions.length],
    );
    actions.push(action);
    return json({ id, version: actions.length + 1 });
  });
  await page.goto("/");
  await page.getByRole("button", { name: /P-260001/ }).press("Enter");
  await button("Draft proposal").click();
  for (const [name, value] of Object.entries(terms))
    await page.locator('[name="' + name + '"]').fill(value);
  await fit();
  await button("Save draft").press("Enter");
  await button("Mark as sent").click();
  await button("Confirm sent").click();
  await button("Record decision").click();
  await page.getByRole("combobox", { name: "Decision", exact: true }).selectOption("accepted");
  await page.getByLabel("Decision maker").fill(decision.decisionMaker);
  await page.getByLabel(/Decision time/).fill("2026-01-05T10:30");
  const versions = page.getByRole("combobox", { name: "Evidence version" });
  await expect(versions.locator("option")).toHaveCount(2);
  await versions.selectOption(evidenceVersionId);
  await fit();
  await button("Save decision").press("Enter");
  await expect(page.getByText("260001 · research")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Proposal P-260001" })).toBeVisible();
  await expect(page.getByText(/Revision 1 · accepted/)).toBeVisible();
  await expect(button("New revision")).toHaveCount(0);
  await expect(button("Record decision")).toHaveCount(0);
  await fit();
  expect(actions).toEqual(["proposal.draft", "proposal.send", "proposal.decide"]);
});
