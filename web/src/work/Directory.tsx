import { useId, useState } from "react";
import { useForm } from "@tanstack/react-form";
import { listClients, type ClientRecord, type Contact, type ClientPage } from "../api.gen";
import { Editor, field, useOffice, usePage, useSearchLimit, useRead, useWrite } from "./shared";
import { Setup } from "./Project";

function ClientEditor({
  record,
  initial,
  done,
  cancel,
}: {
  record?: ClientRecord;
  initial?: string;
  done: () => void;
  cancel: () => void;
}) {
  const errorId = useId();
  const form = useForm({ defaultValues: { name: record?.name ?? initial ?? "" } });
  return (
    <Editor
      label={record ? "Save client" : "Create client"}
      action={record ? "client.edit" : "client.create"}
      parent={record}
      done={done}
      cancel={cancel}
      input={(data) => ({
        kind: field(data, "kind"),
        name: field(data, "name"),
        billingAddress: field(data, "billingAddress"),
      })}
    >
      <div className="fields">
        <label className="field">
          Client type
          <select name="kind" defaultValue={record?.kind ?? "organization"}>
            <option value="organization">Organization</option>
            <option value="person">Individual</option>
          </select>
        </label>
        <form.Field
          name="name"
          validators={{
            onChange: ({ value }) => (value.trim() ? undefined : "Enter a client name."),
          }}
        >
          {(field) => (
            <div>
              <label className="field">
                Client name
                <input
                  required
                  name="name"
                  value={field.state.value}
                  onChange={(event) => field.handleChange(event.target.value)}
                  aria-invalid={!field.state.meta.isValid}
                  aria-describedby={!field.state.meta.isValid ? errorId : undefined}
                />
              </label>
              {!field.state.meta.isValid && (
                <p role="alert" id={errorId}>
                  {field.state.meta.errors[0]}
                </p>
              )}
            </div>
          )}
        </form.Field>
      </div>
      <label className="field">
        Billing address
        <input required name="billingAddress" defaultValue={record?.billingAddress} />
      </label>
    </Editor>
  );
}

function ContactEditor({
  record,
  contact,
  close,
}: {
  record: ClientRecord;
  contact?: Contact;
  close: () => void;
}) {
  return (
    <Editor
      label={contact ? "Save contact" : "Create contact"}
      parent={record}
      childId={contact?.id}
      action={contact ? "contact.edit" : "contact.create"}
      cancel={close}
      done={close}
      input={(data) => {
        const email = field(data, "email");
        const phone = field(data, "phone");
        if (!email && !phone) throw Error("Provide a phone number or email.");
        return {
          name: field(data, "name"),
          email: email || undefined,
          phone: phone || undefined,
          primary: data.has("primary"),
        };
      }}
    >
      <label className="field">
        Contact name
        <input required name="name" defaultValue={contact?.name} />
      </label>
      <p>Provide a phone number or email.</p>
      <div className="fields">
        <label className="field">
          Email
          <input type="email" name="email" defaultValue={contact?.email} />
        </label>
        <label className="field">
          Phone
          <input type="tel" name="phone" defaultValue={contact?.phone} />
        </label>
      </div>
      <label className="check">
        <input type="checkbox" name="primary" defaultChecked={contact?.primary} />
        Primary contact
      </label>
    </Editor>
  );
}

function Client({ record }: { record: ClientRecord }) {
  const [editing, set] = useState("");
  const close = () => set("");
  const { locked, feedback, send } = useWrite(close);
  function change(action: string, contact?: Contact) {
    send(action, { id: record.id, childId: contact?.id, input: {} }, record.version);
  }
  return (
    <article className="record">
      <div>
        <p className="eyebrow">
          {record.kind}
          {record.archived ? " · Archived" : ""}
        </p>
        <h3>{record.name}</h3>
        <p>{record.billingAddress}</p>
      </div>
      {!record.archived && (
        <fieldset className="line" disabled={locked || !!editing}>
          <button className="button primary" onClick={() => set("project")}>
            New project
          </button>
          <button className="button" onClick={() => set("client")}>
            Edit client
          </button>
          <button className="button" onClick={() => set("contact")}>
            Add contact
          </button>
          <button
            className="link"
            onClick={() => {
              if (confirm("Archive this client? Existing records will be retained."))
                change("client.archive");
            }}
          >
            Archive client
          </button>
        </fieldset>
      )}
      {feedback}
      {!record.archived && editing === "client" && (
        <ClientEditor record={record} done={close} cancel={close} />
      )}
      {!record.archived && editing === "contact" && <ContactEditor record={record} close={close} />}
      {!record.archived && editing === "project" && <Setup clientId={record.id} cancel={close} />}
      {record.contacts.map((contact) => (
        <section key={contact.id} className="space-y-2 border-t border-slate-200 pt-3">
          <strong>{contact.name}</strong>{" "}
          {contact.retired ? "Retired" : contact.primary ? "Primary contact" : ""}
          <p>{[contact.email, contact.phone].filter(Boolean).join(" · ")}</p>
          {!record.archived &&
            !contact.retired &&
            (editing === contact.id ? (
              <ContactEditor record={record} contact={contact} close={close} />
            ) : (
              <fieldset disabled={locked || !!editing} className="line">
                <button className="link" onClick={() => set(contact.id)}>
                  Edit contact
                </button>
                {!contact.primary && (
                  <button className="link" onClick={() => change("contact.primary", contact)}>
                    Make primary
                  </button>
                )}
                <button
                  className="link"
                  onClick={() => {
                    if (confirm("Retire this contact?")) change("contact.retire", contact);
                  }}
                >
                  Retire contact
                </button>
              </fieldset>
            ))}
        </section>
      ))}
    </article>
  );
}

export function Directory({ hidden }: { hidden: boolean }) {
  const [q, set] = useState("");
  const page = usePage();
  const searchLimit = useSearchLimit();
  if (hidden) return null;
  return (
    <>
      <h2>Client directory</h2>
      <form
        className="line items-end"
        onSubmit={(event) => {
          event.preventDefault();
          const query = field(new FormData(event.currentTarget), "q");
          if (!searchLimit.accepts(query)) return;
          set(query);
          page.reset();
        }}
      >
        <label className="field flex-1 basis-52">
          Search clients
          <input
            type="search"
            name="q"
            placeholder="Search before adding a client"
            defaultValue={q}
          />
        </label>
        <button className="button primary">Search</button>
      </form>
      {searchLimit.notice}
      <Clients
        q={q}
        page={page}
        key={q}
        created={() => {
          page.reset();
        }}
      />
    </>
  );
}

function Clients({
  q,
  page,
  created,
}: {
  q: string;
  page: ReturnType<typeof usePage>;
  created: () => void;
}) {
  const { office } = useOffice();
  const [adding, add] = useState(false);
  const params = { officeId: office.id, q: q || undefined, cursor: page.cursor };
  const { data, notice } = useRead<ClientPage>(["clients", params], (init) =>
    listClients(params, init),
  );
  if (!data) return notice;
  return (
    <>
      {notice}
      {q && (
        <p role="status">
          Results for “{q}”. Check for an existing client before creating another.
        </p>
      )}
      {q && !adding && (
        <button className="button" onClick={() => add(true)}>
          New client
        </button>
      )}
      {adding && (
        <ClientEditor
          initial={q}
          cancel={() => add(false)}
          done={() => {
            add(false);
            created();
          }}
        />
      )}
      {!data.rows.length && (
        <p role="status">
          {q ? "No matching clients." : "No clients yet. Search a name to create a client."}
        </p>
      )}
      {data.rows.map((record) => (
        <Client key={record.id} record={record} />
      ))}
      {page.controls(data.nextCursor)}
    </>
  );
}
