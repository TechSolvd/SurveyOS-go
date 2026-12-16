import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Employee, HTTPStatusCodes } from "../api.gen";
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

// Keep upload contents and credential drafts out of Query's mutation cache.
// Only the mounted editor can replay the exact command with its original version.
function useCommand(
  employee: Employee,
  refresh: (saved: boolean) => Promise<unknown> | void,
  deny: () => void,
): Actions {
  const client = useQueryClient();
  const pending = useRef<{
    send: () => ReturnType<Command>;
    started: number;
    done?: () => void;
  } | null>(null);
  const [pause, setPause] = useState(0);
  useEffect(() => {
    if (!pause) return;
    const timer = setTimeout(() => setPause(0), pause);
    return () => clearTimeout(timer);
  }, [pause]);
  const save = useMutation({
    gcTime: 0,
    retry: false,
    mutationFn: async () => {
      const current = pending.current;
      if (
        !current ||
        !isCurrent(client, employee) ||
        Date.now() - current.started >= 8 * 60 * 60 * 1000
      )
        return 401;
      const { status, headers } = await current.send();
      if (status === 429) {
        const seconds = Number(headers.get("Retry-After"));
        setPause(seconds > 0 ? seconds * 1000 : 1000);
        throw Error("Throttled");
      }
      if (status >= 500 || status === 408) throw Error("Unknown outcome");
      return status;
    },
    onSuccess: async (status) => {
      const done = pending.current?.done;
      pending.current = null;
      if (!isCurrent(client, employee)) return;
      if (status === 401) return endSession(client, employee);
      if (status === 403 || status === 404) return deny();
      if (status < 300) done?.();
      if (status < 300 || status === 409 || status === 412) await refresh(status < 300);
    },
  });
  const status = save.data;
  return {
    submit(version, command, done) {
      if (pending.current || save.isPending) return;
      const headers = {
        "X-CSRF-Token": employee.csrfToken,
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": '"' + version + '"',
      };
      pending.current = { send: () => command(headers), started: Date.now(), done };
      save.mutate();
    },
    deny,
    locked: save.isPending || save.isError,
    feedback: save.isPending ? (
      <p role="status">Saving…</p>
    ) : save.isError ? (
      <div className="notice" role="alert">
        {pause
          ? "Please wait before retrying."
          : "Outcome unknown. Retry the same request to confirm it."}
        <button className="button" disabled={!!pause} onClick={() => save.mutate()}>
          Retry
        </button>
      </div>
    ) : status && status >= 300 ? (
      <p role="alert" className="notice">
        {status === 409 || status === 412
          ? "Conflict. Review the latest values and your draft before submitting again."
          : status === 413
            ? "This file exceeds the upload limit."
            : "Unable to save. Check your inputs and try again."}
      </p>
    ) : status ? (
      <p role="status">Saved.</p>
    ) : null,
  };
}

export function Records<T>({
  employee,
  queryKey,
  load,
  poll,
  resetPage,
  children,
}: {
  employee: Employee;
  queryKey: string[];
  load: (init: RequestInit) => Promise<Read<T>>;
  poll: (data: T) => boolean;
  resetPage?: () => void;
  children: (data: T, actions: Actions) => ReactNode;
}) {
  const client = useQueryClient();
  const [denied, setDenied] = useState(false);
  function deny() {
    setDenied(true);
  }
  const list = useQuery({
    queryKey,
    enabled: !denied,
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }) => {
      const result = await load({ ...request, signal });
      if (result.status === 401) endSession(client, employee);
      if (result.status === 403 || result.status === 404) deny();
      if (result.status !== 200) throw Error("Unavailable");
      return result.data;
    },
    refetchInterval: ({ state }) => (state.data && poll(state.data) ? 5000 : false),
  });
  const actions = useCommand(
    employee,
    (saved) => (saved && resetPage ? resetPage() : list.refetch()),
    deny,
  );
  if (denied) return <p role="alert">These records are unavailable. Check your access.</p>;
  return (
    <>
      <div className="line">
        <button
          className="button"
          disabled={list.isFetching || actions.locked}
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
      {actions.feedback}
      {list.data && children(list.data, actions)}
      {!list.data && list.isError && resetPage && (
        <button className="button" onClick={resetPage}>
          Return to first page
        </button>
      )}
    </>
  );
}
