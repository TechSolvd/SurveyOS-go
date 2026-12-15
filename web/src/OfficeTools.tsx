import { useEffect, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  changeRoles,
  listEvents,
  listMembers,
  type AuditEvent,
  type Employee,
  type Member,
  type Office,
  type HTTPStatusCodes,
} from "./api.gen";
import { endSession, isCurrent, request } from "./session";

type Props = { office: Office; employee: Employee; scope: string };

const roles = ["administrator", "coordinator", "employee", "billing", "auditor"];
function label(role: string) {
  return role.charAt(0).toUpperCase() + role.slice(1);
}

function roleSummary(member: Member) {
  if (member.ended) return "Membership ended";
  return member.roles.map(label).join(", ") || "No active office roles";
}

function RoleEditor({
  office,
  scope,
  employee,
  member,
  review,
  close,
}: Props & {
  member: Member;
  review: () => Promise<Member | undefined>;
  close: (saved: boolean) => void;
}) {
  // Keep the version under edit separate from background refetches.
  const [version, setVersion] = useState(member.version);
  const [draft, setDraft] = useState(member.roles);
  const [confirm, setConfirm] = useState(false);
  const client = useQueryClient();
  const [checking, setChecking] = useState(false);
  const [pause, setPause] = useState(0);
  useEffect(() => {
    if (!pause) return;
    const timer = setTimeout(() => setPause(0), pause);
    return () => clearTimeout(timer);
  }, [pause]);
  const save = useMutation({
    gcTime: 0,
    retry: false,
    mutationFn: async ({ key, owner }: { key: string; owner: Employee }) => {
      const response = await changeRoles(
        office.id,
        member.staffId,
        { roles: draft },
        {
          "If-Match": `"${version}"`,
          "Idempotency-Key": key,
          "X-CSRF-Token": owner.csrfToken,
        },
        request,
      );
      if (response.status === 429) {
        const seconds = Number(response.headers.get("Retry-After"));
        setPause(Number.isInteger(seconds) && seconds > 0 ? seconds * 1000 : 1000);
        throw new Error("Throttled");
      }
      if (response.status === 408 || response.status >= 500) throw new Error("Unknown result");
      return response.status;
    },
    onSuccess: async (status, { owner }) => {
      if (!isCurrent(client, owner)) return;
      if (status === 401) endSession(client, owner);
      if (status === 403 || status === 404) {
        const queryKey = ["members", owner.userId, office.id, scope];
        await client.cancelQueries({ queryKey });
        if (isCurrent(client, owner) && client.getQueryState(queryKey))
          client.setQueryData(queryKey, { status });
      }
      if (status === 200) {
        await client.invalidateQueries({ queryKey: ["session"] });
        if (isCurrent(client, owner)) {
          close(true);
          await client.invalidateQueries({ queryKey: ["members", owner.userId, office.id, scope] });
        }
      }
    },
  });
  const conflict = save.data === 409 || save.data === 412;
  const rejected = save.data !== undefined && save.data !== 200 && !conflict;
  const locked = save.isPending || save.isError || conflict || rejected;
  const unchanged =
    (draft.length === 0 && member.ended) ||
    (draft.length > 0 &&
      draft.length === member.roles.length &&
      member.roles.every((role) => draft.includes(role)));
  async function reviewLatest() {
    const latest = await review();
    if (latest) {
      setVersion(latest.version);
      save.reset();
      setConfirm(false);
    }
  }
  async function cancelEdit() {
    // An uncertain write may already have committed. Keep its key and
    // draft until the server can confirm the current office membership.
    if (save.isError) {
      setChecking(true);
      const latest = await review();
      setChecking(false);
      if (!latest) return;
    }
    close(false);
  }
  function submit() {
    if (!draft.length && !confirm) setConfirm(true);
    else save.mutate({ key: crypto.randomUUID(), owner: employee });
  }
  return (
    <div className="space-y-3">
      <p>Current roles: {roleSummary(member)}</p>
      <fieldset disabled={locked || confirm}>
        <legend className="eyebrow">Proposed roles</legend>
        <div className="flex flex-wrap gap-x-5">
          {roles.map((role) => (
            <label key={role} className="flex min-h-11 items-center gap-2">
              <input
                type="checkbox"
                className="size-4 accent-teal-800"
                checked={draft.includes(role)}
                onChange={(e) =>
                  setDraft(e.target.checked ? [...draft, role] : draft.filter((r) => r !== role))
                }
              />
              {label(role)}
            </label>
          ))}
        </div>
      </fieldset>
      {confirm && (
        <p role="alert">
          End {member.displayName}’s membership in {office.name}? This removes all office roles and
          revokes active sessions.
        </p>
      )}
      {conflict && (
        <p role="alert">
          The change conflicts with current membership or office rules. Review the latest roles
          before changing access.
        </p>
      )}
      {rejected && (
        <p role="alert">
          The server denied this change. Check your access and reload office members.
        </p>
      )}
      {save.isError && (
        <p role="alert">
          {pause
            ? "Please wait before retrying this update."
            : "The update could not be confirmed. Retry the same request to check the result."}
        </p>
      )}
      <div className="flex flex-wrap gap-3">
        {save.isError ? (
          <button
            className="button primary"
            disabled={checking || pause > 0}
            onClick={() => save.mutate(save.variables)}
          >
            Retry update
          </button>
        ) : conflict ? (
          <button className="button" onClick={() => void reviewLatest()}>
            Review latest roles
          </button>
        ) : (
          !rejected && (
            <button
              className="button primary disabled:opacity-60"
              disabled={locked || unchanged}
              onClick={submit}
            >
              {save.isPending
                ? "Saving…"
                : confirm
                  ? "Confirm end membership"
                  : draft.length
                    ? "Save roles"
                    : "End membership"}
            </button>
          )
        )}
        <button
          className="button"
          disabled={checking || save.isPending}
          onClick={() => void cancelEdit()}
        >
          Cancel
        </button>
      </div>
    </div>
  );
}

type ReadResult<T> = { status: 200; data: T[] } | { status: 401 | 403 | 404 };
function readList<T>(
  response: { status: 200; data: T[] } | { status: Exclude<HTTPStatusCodes, 200> },
): ReadResult<T> {
  if (response.status === 401 || response.status === 403 || response.status === 404)
    return { status: response.status };
  if (response.status !== 200 || !Array.isArray(response.data))
    throw new Error("Unable to load office records");
  return { status: 200, data: response.data };
}

function OfficeList<T>({
  employee,
  queryKey,
  load,
  children,
}: {
  employee: Employee;
  queryKey: string[];
  load: (signal: AbortSignal) => Promise<ReadResult<T>>;
  children: (items: T[], reload: () => Promise<T[]>) => ReactNode;
}) {
  const client = useQueryClient();
  const list = useQuery({ queryKey, queryFn: ({ signal }) => load(signal), gcTime: 0 });
  useEffect(() => {
    if (list.data?.status === 401) endSession(client, employee);
  }, [client, employee, list.data]);
  if (list.isPending) return <p role="status">Loading office records…</p>;
  if (list.isLoadingError)
    return (
      <div role="alert">
        <p>Unable to load office records.</p>
        <button className="button" onClick={() => void list.refetch()}>
          Retry
        </button>
      </div>
    );
  if (list.data.status !== 200)
    return (
      <p role="alert">
        These office records are unavailable. Check your permission or reload the office.
      </p>
    );
  return (
    <>
      {list.isRefetchError && (
        <p role="alert">Refresh failed. Showing the last confirmed office records.</p>
      )}
      {children(list.data.data, async () => {
        const result = await list.refetch();
        return result.isSuccess && result.data.status === 200 ? result.data.data : [];
      })}
    </>
  );
}

function Members({ office, employee, scope }: Props) {
  const [editing, setEditing] = useState("");
  const [updated, setUpdated] = useState(false);
  return (
    <OfficeList<Member>
      employee={employee}
      queryKey={["members", employee.userId, office.id, scope]}
      load={async (signal) =>
        readList(await listMembers({ officeId: office.id }, { ...request, signal }))
      }
    >
      {(items, reload) => {
        const hasEditor = items.some((row) => row.staffId === editing);
        return (
          <>
            <h2>Office members</h2>
            {updated && <p role="status">Roles updated</p>}
            {!items.length && <p>No members in this office.</p>}
            <ul className="divide-y divide-slate-200">
              {items.map((member) => (
                <li className="space-y-2 py-4" key={member.staffId}>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                      <h3 className="font-semibold wrap-anywhere">{member.displayName}</h3>
                      <span className="font-mono text-xs text-slate-500">
                        {member.staffId.slice(0, 8)}
                      </span>
                    </div>
                    {!hasEditor && (
                      <button
                        className="button"
                        aria-label={"Edit " + member.displayName}
                        onClick={() => {
                          setUpdated(false);
                          setEditing(member.staffId);
                        }}
                      >
                        Edit
                      </button>
                    )}
                  </div>
                  {editing === member.staffId ? (
                    <RoleEditor
                      scope={scope}
                      employee={employee}
                      office={office}
                      member={member}
                      review={async () =>
                        (await reload()).find((row) => row.staffId === member.staffId)
                      }
                      close={(saved) => {
                        setUpdated(saved);
                        setEditing("");
                      }}
                    />
                  ) : (
                    <p>{roleSummary(member)}</p>
                  )}
                </li>
              ))}
            </ul>
          </>
        );
      }}
    </OfficeList>
  );
}

function History({ office, employee, scope }: Props) {
  return (
    <OfficeList<AuditEvent>
      employee={employee}
      queryKey={["events", employee.userId, office.id, scope]}
      load={async (signal) =>
        readList(await listEvents({ officeId: office.id }, { ...request, signal }))
      }
    >
      {(items) => (
        <>
          <h2>Recent office events</h2>
          {!items.length && <p>No events in this office.</p>}
          <ol className="divide-y divide-slate-200">
            {items.map((event) => (
              <li className="flex flex-wrap items-center justify-between gap-3 py-4" key={event.id}>
                <div>
                  <h3 className="font-semibold wrap-anywhere">{event.action}</h3>
                  <time className="text-sm text-slate-600" dateTime={event.occurredAt}>
                    {new Date(event.occurredAt).toLocaleString()}
                  </time>
                </div>
                <span className="rounded-full bg-slate-100 px-3 py-1 text-sm">{event.outcome}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </OfficeList>
  );
}

export function OfficeTools({ office, employee, scope }: Props) {
  const [view, setView] = useState<"members" | "events" | null>(null);
  const manage = office.permissions.includes("grants.manage");
  const audit = office.permissions.includes("audit.read");
  if (!manage && !audit) return null;
  return (
    <section aria-label="Office access" className="panel mt-5 space-y-4 p-5">
      <div className="flex flex-wrap gap-3">
        {manage && (
          <button
            className="button aria-pressed:bg-teal-50"
            aria-pressed={view === "members"}
            onClick={() => setView(view === "members" ? null : "members")}
          >
            Manage roles
          </button>
        )}
        {audit && (
          <button
            className="button aria-pressed:bg-teal-50"
            aria-pressed={view === "events"}
            onClick={() => setView(view === "events" ? null : "events")}
          >
            Audit history
          </button>
        )}
      </div>
      {manage && view === "members" && (
        <Members scope={scope} office={office} employee={employee} />
      )}
      {audit && view === "events" && <History scope={scope} office={office} employee={employee} />}
    </section>
  );
}
