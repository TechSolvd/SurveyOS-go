import { useState } from "react";
import {
  getBillableEffort,
  getBilling,
  type BillableEffort,
  type BillingJob,
  type BillingOverview,
  type BillingPerformance,
  type Invoice,
} from "../api.gen";
import {
  Context,
  field,
  useOffice,
  usePage,
  useSearchLimit,
  useRead,
  type Workspace,
} from "./shared";
import { Documents } from "../documents/Documents";
import { DraftInvoice, InvoiceRecord } from "./Invoices";

export function Billing(props: Omit<Workspace, "deny" | "open">) {
  const [visible, show] = useState(false);
  const [denied, deny] = useState(false);
  if (denied)
    return (
      <p role="alert" className="message">
        Billing access is unavailable.
      </p>
    );
  return (
    <section className="workspace" aria-label="Billing">
      <button className="button" aria-expanded={visible} onClick={() => show(!visible)}>
        {visible ? "Close billing" : "Open billing"}
      </button>
      {visible && (
        <Context.Provider value={{ ...props, deny: () => deny(true), open: () => undefined }}>
          <BillingDesk />
        </Context.Provider>
      )}
    </section>
  );
}

function Performance({ data }: { data: BillingPerformance }) {
  const { office } = useOffice();
  const rate = data.decided
    ? (data.won / data.decided).toLocaleString("en-US", {
        style: "percent",
        maximumFractionDigits: 1,
      })
    : undefined;
  return (
    <section className="billing-stack">
      <h2>{office.name} · Financial performance</h2>
      <p>Office history in USD, independent of search and page.</p>
      <dl className="billing-totals">
        {[
          ["Open quotes", data.openQuoted],
          ["Contracted", data.contracted],
          ["Issued", data.issued],
          ["Collected", data.collected],
          ["Outstanding", data.outstanding],
        ].map(([label, amount]) => (
          <div key={label} className="metric">
            <dt>{label}</dt>
            <dd>${amount}</dd>
          </div>
        ))}
        <div className="metric">
          <dt>Decision win rate</dt>
          <dd>{rate ? rate + " · " + data.won + " of " + data.decided : "Unavailable"}</dd>
        </div>
      </dl>
    </section>
  );
}

function BillingDesk() {
  const { office } = useOffice();
  const [q, set] = useState("");
  const page = usePage();
  const searchLimit = useSearchLimit();
  const params = { officeId: office.id, q: q || undefined, cursor: page.cursor };
  const { data, notice, isError } = useRead<BillingOverview>(["billing", params], (init) =>
    getBilling(params, init),
  );
  const invoices = new Map<string, Invoice[]>();
  for (const invoice of data?.invoices ?? []) {
    const list = invoices.get(invoice.projectId) ?? [];
    list.push(invoice);
    invoices.set(invoice.projectId, list);
  }
  return (
    <>
      {notice}
      {data && !isError && <Performance data={data.performance} />}
      <form
        className="billing-search"
        onSubmit={(event) => {
          event.preventDefault();
          const query = field(new FormData(event.currentTarget), "search");
          if (!searchLimit.accepts(query)) return;
          set(query);
          page.reset();
        }}
      >
        <label className="field">
          Job, client or invoice number
          <input name="search" type="search" defaultValue={q} />
        </label>
        <button className="button">Search billing</button>
      </form>
      {searchLimit.notice}
      {data && (
        <>
          {!data.jobs.length && <p>No matching billing records.</p>}
          {data.jobs.map((job) => (
            <JobBilling key={job.id} job={job} invoices={invoices.get(job.id) ?? []} />
          ))}
          {page.controls(data.nextCursor)}
        </>
      )}
    </>
  );
}

function JobBilling({ job, invoices }: { job: BillingJob; invoices: Invoice[] }) {
  const { office, employee, scope } = useOffice();
  const [files, showFiles] = useState(false);
  const [expanded, expand] = useState(false);
  const [showTime, show] = useState(false);
  const [creating, create] = useState(false);
  return (
    <article className="record">
      <h3>
        {job.jobNumber} · {job.name}
        {job.archived && " · Archived"}
      </h3>
      <p>
        {job.clientName} · {job.billingAddress}
      </p>
      <button className="button" aria-expanded={expanded} onClick={() => expand(!expanded)}>
        {expanded ? "Hide invoices" : "Invoices · " + invoices.length}
      </button>
      {!job.archived && (
        <>
          <button className="button" aria-expanded={files} onClick={() => showFiles(!files)}>
            {files ? "Hide billing files" : "Billing files for " + job.jobNumber}
          </button>
          {files && (
            <Documents
              employee={employee}
              office={office}
              scope={scope}
              projectId={job.id}
              billingOnly
            />
          )}
        </>
      )}
      {expanded && (
        <>
          <div className="line">
            {!job.archived && !creating && (
              <button className="button primary" onClick={() => create(true)}>
                New invoice
              </button>
            )}
            {!job.archived && (
              <button className="button" aria-expanded={showTime} onClick={() => show(!showTime)}>
                {showTime ? "Hide billable effort" : "View billable effort"}
              </button>
            )}
          </div>
          {!job.archived && showTime && <Effort projectId={job.id} />}
          {creating && !job.archived && <DraftInvoice job={job} close={() => create(false)} />}
          {invoices.map((invoice) => (
            <InvoiceRecord key={invoice.id} invoice={invoice} archived={job.archived} />
          ))}
        </>
      )}
    </article>
  );
}

function Effort({ projectId }: { projectId: string }) {
  const { office } = useOffice();
  const params = { officeId: office.id, projectId };
  const { data, notice } = useRead<BillableEffort>(["billable", params], (init) =>
    getBillableEffort(params, init),
  );
  return (
    <>
      {notice}
      {data && (
        <p>
          Billable · {data.billableMinutes} minutes total · {data.billableFieldMinutes} field
          minutes
        </p>
      )}
    </>
  );
}
