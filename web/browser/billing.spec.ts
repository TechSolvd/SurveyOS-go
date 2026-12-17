import { expect, test } from "@playwright/test";

test("billing reconciles a partial receipt, final payment and reversal without dashboard access", async ({
  page,
}) => {
  const officeId = "00000000-0000-4000-8000-000000000001";
  const staffId = "00000000-0000-4000-8000-000000000002";
  const projectId = "00000000-0000-4000-8000-000000000003";
  const id = "00000000-0000-4000-8000-000000000004";
  const first = "00000000-0000-4000-8000-000000000005";
  const last = "00000000-0000-4000-8000-000000000006";
  const job = {
    id: projectId,
    name: "Test parcel",
    clientName: "Example Co",
    jobNumber: "260001",
    billingAddress: "Example Lane",
    version: 8,
    archived: false,
  };
  const terms = { invoiceNumber: "I-01", recipient: job.clientName, amount: "500.00" };
  const dates = { issuedOn: "2026-01-01", dueOn: "2026-01-15" };
  const partial = { reference: "R1", amount: "200.00", paidOn: "2026-01-04" };
  const final = { reference: "R2", amount: "300.00", paidOn: "2026-01-16" };
  const reason = "Returned transfer";
  const commands = [
    { action: "invoice.create", body: { id: projectId, input: terms } },
    { action: "invoice.send", body: { id, input: dates } },
    { action: "payment.record", body: { id, input: partial } },
    { action: "payment.record", body: { id, input: final } },
    { action: "payment.reverse", body: { id, childId: last, input: { reason } } },
  ];
  let version = 0;
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const fit = async () =>
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
  const commandKeys = new Set<string>();
  await page.route("**/api/v1/**", (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const json = (data: unknown, status = 200) => route.fulfill({ json: data, status });
    if (url.pathname === "/api/v1/me")
      return json({
        userId: staffId,
        staffId,
        displayName: "Billing Test",
        csrfToken: "fixture",
        offices: [{ id: officeId, name: "North", permissions: ["billing.read"] }],
      });
    if (request.method() === "GET") expect(url.searchParams.get("officeId")).toBe(officeId);
    if (url.pathname === "/api/v1/billable-effort") {
      expect(url.searchParams.get("projectId")).toBe(projectId);
      return json({ billableMinutes: 80, billableFieldMinutes: 60 });
    }
    if (url.pathname === "/api/v1/billing") {
      const issued = version >= 2;
      const paid = version === 4;
      const reversed = version === 5;
      const received = version >= 3;
      const collected = paid ? "500.00" : received ? "200.00" : "0.00";
      const balance = !issued || paid ? "0.00" : received ? "300.00" : "500.00";
      const payments = [];
      if (received) payments.push({ ...partial, id: first, recordedBy: staffId });
      if (paid || reversed)
        payments.push({
          ...final,
          id: last,
          recordedBy: staffId,
          ...(reversed && {
            reversedAt: "2026-01-18T14:30:00Z",
            reversedBy: staffId,
            reversalReason: reason,
          }),
        });
      return json({
        jobs: [job],
        invoices: version
          ? [
              {
                ...terms,
                id,
                projectId,
                version,
                status: issued ? "sent" : "draft",
                ...(issued && dates),
                collected,
                balance,
                paymentStatus: paid ? "paid" : received ? "partial" : issued ? "unpaid" : "none",
                overdue: issued && !paid,
                payments,
              },
            ]
          : [],
        performance: {
          openQuoted: "200.00",
          contracted: "300.00",
          won: 1,
          decided: 2,
          issued: issued ? "500.00" : "0.00",
          outstanding: balance,
          collected,
        },
      });
    }
    const command = commands[version]!;
    expect(url.pathname).toBe("/api/v1/offices/" + officeId + "/commands/" + command.action);
    expect(request.headers()["if-match"]).toBe('"' + (version || job.version) + '"');
    const key = request.headers()["idempotency-key"]!;
    expect(key).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);
    expect(commandKeys.has(key)).toBe(false);
    commandKeys.add(key);
    expect(request.headers()["x-csrf-token"]).toBe("fixture");
    expect(request.postDataJSON()).toEqual(command.body);
    version++;
    return json(
      { id, version },
      ["invoice.create", "payment.record"].includes(command.action) ? 201 : 200,
    );
  });
  await page.goto("/");
  await button("Open billing").press("Enter");
  await expect(page.getByText("50% · 1 of 2")).toBeVisible();
  await button("Invoices · 0").click();
  await button("View billable effort").click();
  await expect(page.getByText(/80 minutes total · 60 field minutes/)).toBeVisible();
  await button("New invoice").click();
  await page.getByLabel("Invoice number", { exact: true }).fill(terms.invoiceNumber);
  await page.getByLabel("Invoice amount").fill(terms.amount);
  await fit();
  await button("Save draft").press("Enter");
  await button("Issue invoice").click();
  await page.getByLabel("Issue date").fill(dates.issuedOn);
  await page.getByLabel("Due date").fill(dates.dueOn);
  await button("Confirm issue").press("Enter");
  for (const receipt of [partial, final]) {
    await button("Record receipt").click();
    await page.getByLabel("Receipt amount").fill(receipt.amount);
    await page.getByLabel("Payment date").fill(receipt.paidOn);
    await page.getByLabel("Payment reference").fill(receipt.reference);
    await button("Save receipt").press("Enter");
    await expect(
      page.getByText(
        receipt === partial ? /Balance \$300.00 · partial · Overdue/ : /Balance \$0.00 · paid/,
      ),
    ).toBeVisible();
  }
  await expect(button("Record receipt")).toHaveCount(0);
  await expect(button("Void invoice")).toHaveCount(0);
  await button("Reverse receipt R2").click();
  await page.getByLabel("Reversal reason").fill(reason);
  await button("Confirm reversal").click();
  await expect(page.getByText(/Balance \$300.00 · partial · Overdue/)).toBeVisible();
  await expect(page.getByText(/Reversed.*Returned transfer/)).toBeVisible();
  await expect(button("Reverse receipt R2")).toHaveCount(0);
  await fit();
  expect(version).toBe(commands.length);
});
