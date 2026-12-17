import { useState } from "react";
import type { BillingJob, Invoice } from "../api.gen";
import { Editor, field, timestamp, useOffice } from "./shared";
import { cents } from "./money";

function positiveAmount(form: FormData, maximum?: string) {
  const amount = field(form, "amount");
  const value = cents(amount);
  if (!value) throw Error("Enter a positive amount.");
  if (maximum !== undefined && value > cents(maximum))
    throw Error("The receipt cannot exceed the balance.");
  return amount;
}

export function DraftInvoice({ job, close }: { job: BillingJob; close: () => void }) {
  return (
    <Editor
      action="invoice.create"
      parent={job}
      label="Save draft"
      done={close}
      cancel={close}
      input={(form) => ({
        invoiceNumber: field(form, "invoiceNumber"),
        recipient: field(form, "recipient"),
        amount: positiveAmount(form),
        notes: field(form, "notes") || undefined,
      })}
    >
      <h3>New invoice for {job.jobNumber}</h3>
      <div className="fields">
        <label className="field">
          Invoice number
          <input required name="invoiceNumber" />
        </label>
        <label className="field">
          Invoice amount (USD)
          <input required name="amount" inputMode="decimal" />
        </label>
      </div>
      <label className="field">
        Invoice recipient
        <input required name="recipient" defaultValue={job.clientName} />
      </label>
      <label className="field">
        Invoice notes (optional)
        <textarea name="notes" />
      </label>
    </Editor>
  );
}

type Action =
  | { kind: "invoice.send" | "invoice.void" | "payment.record" }
  | { kind: "payment.reverse"; id: string };

function InvoiceEditor({
  invoice,
  action,
  close,
}: {
  invoice: Invoice;
  action: Action;
  close: () => void;
}) {
  const common = { parent: invoice, action: action.kind, cancel: close, done: close };
  if (action.kind === "invoice.send")
    return (
      <Editor
        {...common}
        label="Confirm issue"
        blocked={invoice.status !== "draft" ? "This draft is no longer available." : undefined}
        input={(form) => {
          const issuedOn = field(form, "issuedOn");
          const dueOn = field(form, "dueOn");
          if (dueOn < issuedOn) throw Error("The due date cannot precede the issue date.");
          return { issuedOn, dueOn };
        }}
      >
        <p>Record this invoice as sent and freeze its terms. No email will be sent.</p>
        <div className="fields">
          <label className="field">
            Issue date
            <input required type="date" name="issuedOn" />
          </label>
          <label className="field">
            Due date
            <input required type="date" name="dueOn" />
          </label>
        </div>
      </Editor>
    );
  if (action.kind === "payment.record")
    return (
      <Editor
        {...common}
        label="Save receipt"
        blocked={
          invoice.status !== "sent" || !cents(invoice.balance)
            ? "There is no outstanding balance."
            : undefined
        }
        input={(form) => ({
          amount: positiveAmount(form, invoice.balance),
          reference: field(form, "reference"),
          paidOn: field(form, "paidOn"),
        })}
      >
        <p>Record a payment already received.</p>
        <div className="fields">
          <label className="field">
            Receipt amount (USD)
            <input required name="amount" inputMode="decimal" />
          </label>
          <label className="field">
            Payment date
            <input required name="paidOn" type="date" />
          </label>
        </div>
        <label className="field">
          Payment reference
          <input required name="reference" />
        </label>
      </Editor>
    );
  const reverse = action.kind === "payment.reverse";
  const payment = reverse ? invoice.payments.find((item) => item.id === action.id) : undefined;
  const allowed = reverse
    ? payment && !payment.reversedAt
    : invoice.status !== "void" && !cents(invoice.collected);
  return (
    <Editor
      {...common}
      childId={payment?.id}
      blocked={!allowed ? "The record changed. Review the current receipts." : undefined}
      label={reverse ? "Confirm reversal" : "Confirm void"}
      input={(form) => ({ reason: field(form, "reason") })}
    >
      <p>
        {reverse
          ? "Reverse receipt " + payment?.reference + " for $" + payment?.amount
          : "Void invoice " + invoice.invoiceNumber}
      </p>
      <label className="field">
        {reverse ? "Reversal reason" : "Void reason"}
        <textarea required name="reason" />
      </label>
    </Editor>
  );
}

export function InvoiceRecord({ invoice, archived }: { invoice: Invoice; archived: boolean }) {
  const { office } = useOffice();
  const [action, set] = useState<Action>();
  const editable = !archived && !action && invoice.status !== "void";
  return (
    <section className="record">
      <h3>
        {invoice.invoiceNumber} · ${invoice.amount}
      </h3>
      <p>
        {invoice.recipient} · <span className="badge">{invoice.status}</span>
      </p>
      {invoice.notes && <p>{invoice.notes}</p>}
      {invoice.issuedOn && (
        <p>
          Issued {invoice.issuedOn} · Due {invoice.dueOn}
        </p>
      )}
      {invoice.status === "sent" && (
        <p>
          Received ${invoice.collected} · Balance ${invoice.balance} · {invoice.paymentStatus}
          {invoice.overdue && " · Overdue"}
        </p>
      )}
      {invoice.voidReason && <p>Voided · {invoice.voidReason}</p>}
      {!!invoice.payments.length && (
        <ul aria-label="Receipt history">
          {invoice.payments.map((payment) => (
            <li className="billing-receipt" key={payment.id}>
              <strong>
                {payment.reference} · ${payment.amount}
              </strong>
              <p>
                Paid {payment.paidOn} · Recorded by {payment.recordedBy}
              </p>
              {payment.reversedAt ? (
                <p>
                  Reversed {timestamp(payment.reversedAt, office)} by {payment.reversedBy} ·{" "}
                  {payment.reversalReason}
                </p>
              ) : (
                editable && (
                  <button
                    className="link"
                    onClick={() => set({ kind: "payment.reverse", id: payment.id })}
                  >
                    Reverse receipt {payment.reference}
                  </button>
                )
              )}
            </li>
          ))}
        </ul>
      )}
      {editable && (
        <div className="line">
          {invoice.status === "draft" && (
            <button className="button" onClick={() => set({ kind: "invoice.send" })}>
              Issue invoice
            </button>
          )}
          {invoice.status === "sent" && cents(invoice.balance) > 0 && (
            <button className="button" onClick={() => set({ kind: "payment.record" })}>
              Record receipt
            </button>
          )}
          {cents(invoice.collected) === 0 && (
            <button className="link" onClick={() => set({ kind: "invoice.void" })}>
              Void invoice
            </button>
          )}
        </div>
      )}
      {action && !archived && (
        <InvoiceEditor invoice={invoice} action={action} close={() => set(undefined)} />
      )}
    </section>
  );
}
