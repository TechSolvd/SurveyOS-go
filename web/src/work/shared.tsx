import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useQuery, useQueryClient, useMutation } from "@tanstack/react-query";
import {
  runCommand,
  type WorkCommand,
  type WorkResult,
  type Employee,
  type Office,
  type HTTPStatusCodes,
} from "../api.gen";
import { request, endSession, isCurrent } from "../session";

export type Workspace = {
  employee: Employee;
  office: Office;
  scope: string;
  pendingRequests: Map<string, Submission>;
  deny: () => void;
  open: (id: string) => void;
};
export const Context = createContext<Workspace | null>(null);
export function useOffice() {
  const context = useContext(Context);
  if (!context) throw Error("Missing office");
  return context;
}
const prefix = ({ scope, office }: Workspace) => [
  "work",
  scope,
  office.id,
  !!office.coordinator,
  !!office.employee,
];
export const duties = ["manager", "researcher", "crew", "drafter", "checker"];
export function timestamp(date: string, office: Office) {
  return new Date(date).toLocaleString("en-US", {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone: office.timeZone ?? "America/New_York",
  });
}

class RefreshFailed extends Error {}
class Unavailable extends Error {}

type Reply<T> = { status: 200; data: T } | { status: Exclude<HTTPStatusCodes, 200>; data: unknown };
export function useRead<T>(
  key: unknown[],
  fetcher: (init: RequestInit) => Promise<Reply<T>>,
  validate?: (value: T) => boolean,
) {
  const office = useOffice();
  const client = useQueryClient();
  const result = useQuery({
    queryKey: [...prefix(office), ...key],
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const reply = await fetcher({ ...request, signal }).catch(() => {
        throw new RefreshFailed();
      });
      if (reply.status >= 500 || reply.status === 429 || reply.status === 408)
        throw new RefreshFailed();
      if (reply.status === 401) endSession(client, office.employee);
      if (reply.status === 403) office.deny();
      if (reply.status === 404) throw new Unavailable();
      if (reply.status !== 200 || (validate && !validate(reply.data))) throw Error("Read failed");
      return reply.data;
    },
  });
  return {
    ...result,
    data: result.isError && !(result.error instanceof RefreshFailed) ? undefined : result.data,
    notice: result.isPending ? (
      <p role="status" className="message">
        Loading…
      </p>
    ) : result.error instanceof Unavailable ? (
      <p role="alert" className="message">
        This record is unavailable.
      </p>
    ) : result.isError ? (
      <div className="message" role="alert">
        <h2>
          {result.data && result.error instanceof RefreshFailed
            ? "Refresh failed. Showing the last confirmed records."
            : "Unable to load your workspace"}
        </h2>
        <p>Check your connection and try again.</p>
        <button type="button" className="button" onClick={() => void result.refetch()}>
          Retry
        </button>
      </div>
    ) : null,
  };
}

class ReplayExpired extends Error {}
export type Submission = {
  started: number;
  action: string;
  body: WorkCommand;
  version?: number;
  key: string;
};
export function useWrite(done: (result: WorkResult) => void) {
  const context = useOffice();
  const { employee, office } = context;
  const client = useQueryClient();
  // Remember an uncertain request across editor and office navigation in
  // this login only. A definitive response releases its exact payload.
  function fingerprint({ action, body }: Pick<Submission, "action" | "body">) {
    return JSON.stringify([office.id, action, body]);
  }
  const mounted = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const [pause, setPause] = useState(0);
  useEffect(() => {
    if (!pause) return;
    const timer = setTimeout(() => setPause(0), pause);
    return () => clearTimeout(timer);
  }, [pause]);
  const save = useMutation({
    gcTime: 0,
    retry: false,
    mutationFn: async ({ action, body, version, key, started }: Submission) => {
      // Even a suspended tab cannot retry past the maximum session lifetime.
      if (Date.now() - started >= 8 * 60 * 60 * 1000) throw new ReplayExpired();
      const response = await runCommand(
        office.id,
        action,
        body,
        {
          "X-CSRF-Token": employee.csrfToken,
          "Idempotency-Key": key,
          ...(version === undefined ? {} : { "If-Match": '"' + version + '"' }),
        },
        request,
      );
      if (response.status === 429) {
        const seconds = Number(response.headers.get("Retry-After"));
        setPause(seconds > 0 ? seconds * 1000 : 1000);
        throw Error("Throttled");
      }
      if (response.status >= 500 || response.status === 408) throw Error("Unknown result");
      return response;
    },
    onSuccess: async (response, submission) => {
      const { action, key, body } = submission;
      const id = fingerprint(submission);
      if (context.pendingRequests.get(id)?.key === key) context.pendingRequests.delete(id);
      if (!isCurrent(client, employee)) return;
      if (response.status === 401) endSession(client, employee);
      if (response.status === 403) context.deny();
      // Document writes depend on the same project version as work edits.
      // Cancel even an initial history read that started before the commit.
      if (
        body.id &&
        /^(project|proposal|visit|time|task)\./.test(action) &&
        action !== "project.view" &&
        [200, 404, 409, 412].includes(response.status)
      ) {
        const queryKey = ["documents", context.scope, office.id, body.id];
        await client.cancelQueries({ queryKey });
        await client.invalidateQueries({ queryKey });
      }
      if (
        response.status === 404 ||
        (action !== "project.view" && [200, 201, 409, 412].includes(response.status))
      ) {
        // An initial billing request has no cached data, so TanStack would
        // reuse its pre-command response even during an explicit refetch.
        const billingKey = [...prefix(context), "billing"];
        await client.cancelQueries({ queryKey: billingKey });
        // Conversion and archival remove the current resource. Keep its
        // editor mounted until success navigates to the new view. If
        // the editor already closed, refresh the active view instead.
        const navigating =
          mounted.current &&
          ((action === "lead.convert" && response.status === 201) ||
            (action === "project.archive" && response.status === 200));
        await client.invalidateQueries({
          queryKey: prefix(context),
          refetchType: navigating ? "none" : "active",
        });
        // Billing can remain open alongside the editor during navigation.
        if (navigating)
          await client.refetchQueries({
            queryKey: billingKey,
            type: "active",
          });
      }
    },
  });
  function issue(submission: Submission) {
    save.mutate(submission, {
      onSuccess: (response) => {
        if ((response.status === 200 || response.status === 201) && isCurrent(client, employee))
          done(response.data);
      },
    });
  }
  const status = save.data?.status;
  const conflict = status === 409 || status === 412;
  const locked = save.isPending || save.isError;
  const feedback =
    save.error instanceof ReplayExpired ? (
      <p role="alert">Retry window closed. Check the original outcome before submitting again.</p>
    ) : save.isError ? (
      <div role="alert" className="notice">
        Outcome unknown. Retry this same request before starting another.
        <button
          type="button"
          className="button"
          disabled={!!pause}
          onClick={() => issue(save.variables)}
        >
          Retry
        </button>
      </div>
    ) : save.isPending ? (
      <p role="status">Saving…</p>
    ) : status === 404 ? (
      <p className="notice" role="alert">
        This record or selection is unavailable. Check the updated choices.
      </p>
    ) : conflict ? (
      <p className="notice" role="alert">
        Conflict. Compare the current record with your draft before retrying.
      </p>
    ) : status && status !== 200 && status !== 201 ? (
      <p role="alert" className="notice">
        Unable to save. Check the required fields and assignments.
      </p>
    ) : null;
  return {
    locked,
    feedback,
    conflict,
    send: (action: string, body: WorkCommand, version?: number) => {
      if (locked) return;
      const id = fingerprint({ action, body });
      // An uncertain write may already have advanced the parent.
      // Retry its original precondition together with its original key.
      const submission = context.pendingRequests.get(id) ?? {
        action,
        body,
        version,
        key: crypto.randomUUID(),
        started: Date.now(),
      };
      context.pendingRequests.set(id, submission);
      issue(submission);
    },
  };
}

export function field(data: FormData, name: string) {
  const value = data.get(name);
  return typeof value === "string" ? value.trim() : "";
}
export function Editor({
  action,
  blocked,
  label,
  parent,
  childId,
  children,
  input,
  done,
  cancel,
}: {
  action: string;
  label: string;
  blocked?: string;
  parent?: { id: string; version: number };
  childId?: string;
  children: ReactNode;
  input: (data: FormData) => WorkCommand["input"];
  done: (result: WorkResult) => void;
  cancel: () => void;
}) {
  const [version, setVersion] = useState(parent?.version);
  const [error, setError] = useState("");
  const { send, locked, feedback } = useWrite(done);
  const stale = version !== parent?.version;
  return (
    <form
      className="editor"
      onSubmit={(event) => {
        event.preventDefault();
        if (blocked || stale || locked) return;
        try {
          const data = input(new FormData(event.currentTarget));
          setError("");
          send(action, { id: parent?.id, childId, input: data }, version);
        } catch (e) {
          setError(e instanceof Error ? e.message : "Review your entries.");
        }
      }}
    >
      <fieldset disabled={locked} className="grid min-w-0 gap-4">
        {children}
        <div className="line">
          <button className="button primary" disabled={stale || !!blocked}>
            {label}
          </button>
          <button type="button" className="button" onClick={cancel}>
            Cancel
          </button>
        </div>
      </fieldset>
      {error && (
        <p className="notice" role="alert">
          {error}
        </p>
      )}
      {feedback}
      {blocked && (
        <p role="alert" className="notice">
          {blocked}
        </p>
      )}
      {!blocked && stale && !locked && (
        <button type="button" className="button" onClick={() => setVersion(parent?.version)}>
          Apply my draft to version {parent?.version}
        </button>
      )}
    </form>
  );
}

export const searchLimitCharacters = 200;

export function useSearchLimit() {
  const [tooLong, setTooLong] = useState(false);
  return {
    accepts(value: string) {
      const valid = Array.from(value.trim()).length <= searchLimitCharacters;
      setTooLong(!valid);
      return valid;
    },
    notice: tooLong && <p role="alert">Enter at most {searchLimitCharacters} search characters.</p>,
  };
}

export function usePage() {
  const [cursors, set] = useState<string[]>([]);
  return {
    cursor: cursors.at(-1),
    reset: () => set([]),
    controls: (next?: string) =>
      (next || cursors.length > 0) && (
        <div className="line justify-end">
          <button
            type="button"
            className="button"
            disabled={!cursors.length}
            onClick={() => set(cursors.slice(0, -1))}
          >
            Previous
          </button>
          <span>Page {cursors.length + 1}</span>
          <button
            type="button"
            className="button"
            disabled={!next}
            onClick={() => next && set([...cursors, next])}
          >
            Next
          </button>
        </div>
      ),
  };
}
