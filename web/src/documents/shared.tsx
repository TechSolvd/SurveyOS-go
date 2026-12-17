import {
  createContext,
  useContext,
  useLayoutEffect,
  useReducer,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { Employee, HTTPStatusCodes, Office } from "../api.gen";
import { endSession, isCurrent, request } from "../session";

type Read<T> = { status: 200; data: T } | { status: Exclude<HTTPStatusCodes, 200>; data: unknown };
type Command = (headers: {
  "X-CSRF-Token": string;
  "Idempotency-Key": string;
  "If-Match": string;
}) => Promise<{ status: number; headers: Headers }>;
export type Actions = {
  submit: (version: number, command: Command, done?: () => void) => void;
  locked: boolean;
  feedback: ReactNode;
  deny: () => void;
};

// Workspace is keyed by principal and session. Keep immutable request inputs
// here across navigation, never in Query, browser storage or a module singleton.
type Pending = {
  send: () => ReturnType<Command>;
  completion: { current: (() => void) | undefined };
  started: number;
  retryAt?: number;
};
export type Category = "operational" | "proposal" | "billing";
export function categories(office: Office, billingOnly = false) {
  const permitted: Category[] = [];
  if (!billingOnly && (office.coordinator || office.employee)) permitted.push("operational");
  if (!billingOnly && office.coordinator) permitted.push("proposal");
  if (office.permissions.includes("billing.read")) permitted.push("billing");
  return permitted;
}

// A definitive failure replaces the entire request with its status alone.
type Entry = Pending | number;
type Registry = {
  commands: Map<string, Entry>;
  update: (key: string, value?: Entry) => void;
};
const SessionCommands = createContext<Registry | null>(null);
export function PrivateCommands({
  children,
  employee,
}: {
  children: ReactNode;
  employee?: Employee;
}) {
  const [commands] = useState(() => new Map<string, Entry>());
  const [, notify] = useReducer((generation: number) => generation + 1, 0);
  useEffect(() => () => commands.clear(), [commands]);
  // A session refresh can remove a grant while its panel is closed.
  useLayoutEffect(() => {
    if (!employee) return;
    for (const key of commands.keys()) {
      const [resource, , officeId, , category] = JSON.parse(key);
      const office = employee.offices.find((item) => item.id === officeId);
      if (
        resource === "storage"
          ? !employee.storageAdmin
          : !office || !categories(office).includes(category)
      )
        commands.delete(key);
    }
  }, [commands, employee]);
  function update(key: string, value?: Entry) {
    if (value) commands.set(key, value);
    else commands.delete(key);
    notify();
  }
  return (
    <SessionCommands.Provider value={{ commands, update }}>{children}</SessionCommands.Provider>
  );
}

function useCommand(
  employee: Employee,
  queryKey: string[],
  deny: () => void,
  resetPage?: () => void,
  related?: string[],
): Actions {
  const client = useQueryClient();
  const registry = useContext(SessionCommands);
  if (!registry) throw Error("Missing private command owner");
  const { commands, update } = registry;
  const key = JSON.stringify(queryKey);
  const entry = commands.get(key);
  const pending = typeof entry === "number" ? undefined : entry;
  const [saved, setSaved] = useState(false);
  // A different observer may have submitted the next command.
  if (entry && saved) setSaved(false);
  // Local callbacks may only act on the editor that created the request.
  const completion = useRef<(() => void) | undefined>(undefined);
  const mounted = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      completion.current = undefined;
    };
  }, [key]);
  const [, tick] = useReducer((n: number) => n + 1, 0);
  const wait = (pending?.retryAt ?? 0) - Date.now();
  useEffect(() => {
    if (wait <= 0) return;
    const timer = setTimeout(tick, wait);
    return () => clearTimeout(timer);
  }, [wait]);

  async function refresh(prefix: string[]) {
    // Invalidation alone can reuse an initial read started before commit.
    await client.cancelQueries({ queryKey: prefix });
    await client.invalidateQueries({ queryKey: prefix });
  }

  async function issue(attempt: Pending) {
    update(key, attempt);
    let code: number;
    try {
      if (!isCurrent(client, employee) || Date.now() - attempt.started >= 8 * 60 * 60 * 1000)
        code = 401;
      else {
        const result = await attempt.send();
        code = result.status;
        if (code === 429) {
          const seconds = Number(result.headers.get("Retry-After"));
          if (commands.get(key) === attempt)
            update(key, {
              ...attempt,
              retryAt: Date.now() + (seconds > 0 ? seconds * 1000 : 1000),
            });
          return;
        }
        if (code === 408 || code >= 500) throw Error("Unknown result");
      }
    } catch {
      if (commands.get(key) === attempt) update(key, { ...attempt, retryAt: 0 });
      return;
    }
    if (commands.get(key) !== attempt) return;
    const current = isCurrent(client, employee);
    const rejected = current && code >= 300 && ![401, 403, 404].includes(code);
    update(key, rejected ? code : undefined);
    const done = attempt.completion.current;
    attempt.completion.current = undefined;
    if (!current) return;
    if (code === 401) return endSession(client, employee);
    if (code === 403 || code === 404) return deny();
    if (code < 300) done?.();
    if (mounted.current) {
      setSaved(code < 300);
      if (code < 300) resetPage?.();
    }
    if (code < 300 && related) void refresh(related);
    if (code < 300 || code === 409 || code === 412 || !mounted.current) void refresh(queryKey);
  }
  return {
    submit(version, command, done) {
      const existing = commands.get(key);
      if (existing && typeof existing !== "number") return;
      const headers = {
        "X-CSRF-Token": employee.csrfToken,
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": '"' + version + '"',
      };
      const send = () => command(headers);
      completion.current = done;
      void issue({ send, completion, started: Date.now() });
    },
    deny() {
      if (commands.has(key)) update(key);
      deny();
    },
    locked: !!pending,
    feedback:
      pending && pending.retryAt === undefined ? (
        <p role="status">Saving…</p>
      ) : pending ? (
        <div className="notice" role="alert">
          {wait > 0
            ? "Please wait before retrying."
            : "Outcome unknown. Retry the same request to confirm it."}
          <button
            className="button"
            disabled={wait > 0}
            onClick={() => {
              if (commands.get(key) === pending && wait <= 0)
                void issue({ ...pending, retryAt: undefined });
            }}
          >
            Retry
          </button>
        </div>
      ) : typeof entry === "number" ? (
        <p role="alert" className="notice">
          {entry === 409 || entry === 412
            ? "Conflict. Review the latest values and your draft before submitting again."
            : entry === 413
              ? "This file exceeds the upload limit."
              : "Unable to save. Check your inputs and try again."}
          <button
            className="button"
            type="button"
            onClick={() => {
              if (commands.get(key) === entry) update(key);
            }}
          >
            Dismiss
          </button>
        </p>
      ) : saved ? (
        <p role="status">Saved.</p>
      ) : null,
  };
}

export function Records<T>({
  employee,
  queryKey,
  cursor,
  related,
  load,
  poll,
  resetPage,
  children,
}: {
  employee: Employee;
  queryKey: string[];
  cursor?: string;
  related?: string[];
  load: (init: RequestInit) => Promise<Read<T>>;
  poll: (data: T) => boolean;
  resetPage?: () => void;
  children: (data: T, actions: Actions) => ReactNode;
}) {
  const client = useQueryClient();
  const [denied, setDenied] = useState(false);
  function deny() {
    // Both the project and billing panels can observe the same private
    // history. Clear every page, including other observers' retained data.
    void client.cancelQueries({ queryKey });
    client.setQueriesData({ queryKey }, null);
    setDenied(true);
  }
  const actions = useCommand(employee, queryKey, deny, resetPage, related);
  const list = useQuery({
    queryKey: cursor ? [...queryKey, cursor] : queryKey,
    enabled: !denied,
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }) => {
      const result = await load({ ...request, signal });
      if (result.status === 401) endSession(client, employee);
      if (!signal.aborted && (result.status === 403 || result.status === 404)) actions.deny();
      if (result.status !== 200) throw Error("Unavailable");
      return result.data;
    },
    refetchInterval: ({ state }) => (state.data && poll(state.data) ? 5000 : false),
  });
  if (denied || list.data === null)
    return <p role="alert">These records are unavailable. Check your access.</p>;
  return (
    <>
      <div className="line">
        <button
          className="button"
          disabled={list.isFetching || (!!list.data && actions.locked)}
          onClick={() => void list.refetch()}
        >
          Refresh
        </button>
        {list.isFetching && <p role="status">Loading…</p>}
        {list.isError && (
          <p role="alert">
            {list.data
              ? "Refresh failed. Showing the last confirmed records."
              : "Unable to load records. Try refreshing."}
          </p>
        )}
      </div>
      {!list.isPending && actions.feedback}
      {list.data && children(list.data, actions)}
      {!list.data && list.isError && resetPage && (
        <button className="button" onClick={resetPage}>
          Return to first page
        </button>
      )}
    </>
  );
}
