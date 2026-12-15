import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getDashboard, getMe, logout, type Employee, type Office } from "./api.gen";

import { endSession, request } from "./session";
import { OfficeTools } from "./OfficeTools";

function Brand() {
  return (
    <div className="flex items-center gap-2 text-xl font-semibold tracking-tight">
      <svg
        width="32"
        height="32"
        viewBox="0 0 32 32"
        aria-hidden="true"
        fill="none"
        stroke="currentColor"
        strokeWidth="2.6"
      >
        <circle cx="16" cy="16" r="11" />
        <path d="M16 0v10m0 12v10M0 16h10m12 0h10" />
        <circle cx="16" cy="16" r="2" className="text-orange-600" />
      </svg>
      SurveyOS
    </div>
  );
}

function SignIn() {
  return (
    <div className="panel grid sm:grid-cols-2">
      <div className="terrain relative min-h-36 sm:min-h-96" aria-hidden="true">
        <svg
          viewBox="0 0 360 340"
          preserveAspectRatio="xMidYMid slice"
          className="absolute inset-0 size-full"
        >
          <g fill="none" stroke="currentColor">
            {Array.from({ length: 32 }, (_, i) => (
              <path
                key={i}
                transform={`translate(${-i * 4} ${i * 9})`}
                d="M-24 110 C68 36 64 196 154 110 S202 -30 306 24 S398 -34 520 -24"
              />
            ))}
          </g>
          <path
            d="M0 238 150 174 282 202 360 130"
            stroke="#e7ecd1"
            strokeWidth="1.5"
            strokeDasharray="5 4"
            fill="none"
          />
          <circle cx="150" cy="174" r="15" stroke="#fff" fill="none" />
          <circle cx="150" cy="174" r="6" fill="#ff995e" />
          <circle cx="282" cy="202" r="4" fill="white" />
        </svg>
      </div>
      <div className="flex flex-col justify-center gap-5 p-7 md:p-12">
        <p className="eyebrow">Employee workspace</p>
        <h1>Welcome back</h1>
        <p>
          Use your work account and complete multi-factor authentication to see your assignments.
        </p>
        <a href="/auth/login" className="button primary mt-2">
          Sign in <span aria-hidden="true">→</span>
        </a>
      </div>
    </div>
  );
}

function Retry({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="message" role="alert">
      <h2>Unable to load your workspace</h2>
      <p>Check your connection and try again.</p>
      <button className="button" onClick={onRetry}>
        Retry
      </button>
    </div>
  );
}

function Denied() {
  return (
    <div className="message" role="status">
      <h2>No dashboard access</h2>
      <p>Contact your office administrator if you need access.</p>
    </div>
  );
}

function Work({ employee, office, scope }: { employee: Employee; office: Office; scope: string }) {
  const client = useQueryClient();
  const home = useQuery({
    queryKey: ["dashboard", employee.userId, office.id, scope],
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const response = await getDashboard({ officeId: office.id }, { ...request, signal });
      if (response.status === 401 || response.status === 403 || response.status === 404)
        return response.status;
      if (
        response.status !== 200 ||
        response.data.officeId !== office.id ||
        response.data.total !== 0 ||
        response.data.rows.length !== 0
      )
        throw new Error("Dashboard unavailable");
      return response.data;
    },
  });
  useEffect(() => {
    if (home.data === 401) endSession(client, employee);
  }, [client, employee, home.data]);
  if (home.isPending || home.data === 401)
    return (
      <p role="status" className="message">
        Checking your assignments…
      </p>
    );
  if (home.isError) return <Retry onRetry={() => void home.refetch()} />;
  if (home.data === 403 || home.data === 404) return <Denied />;
  return (
    <div className="message" role="status">
      <svg
        className="text-teal-800"
        width="54"
        height="54"
        viewBox="0 0 54 54"
        stroke="currentColor"
        fill="none"
        strokeWidth="2"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <path d="m5 13 14-5 16 5 14-5v32l-14 5-16-5-14 5zm14-5v32m16-27v32" />
        <path d="m5 33 14-13 16 11 14-14" strokeDasharray="4 3" />
      </svg>
      <h2>No assigned work</h2>
      <p>Jobs and tasks assigned to you in {office.name} will appear here.</p>
    </div>
  );
}

function Workspace({ employee }: { employee: Employee }) {
  const client = useQueryClient();
  // A re-authenticated employee gets a new workspace. Keep secrets out
  // of cache keys and never consume another session's cached responses.
  const [scope] = useState(() => crypto.randomUUID());
  const [choice, choose] = useState("");
  const { offices } = employee;
  const office = offices.length === 1 ? offices[0] : offices.find(({ id }) => id === choice);
  const signOut = useMutation({
    gcTime: 0,
    mutationFn: async (owner: Employee) => {
      const response = await logout({ "X-CSRF-Token": owner.csrfToken }, request);
      if (response.status !== 204 && response.status !== 401) throw new Error("Sign out failed");
    },
    onSuccess: (_, owner) => endSession(client, owner),
  });
  return (
    <>
      <div className="mb-8 flex flex-wrap items-center justify-between gap-4">
        <div>
          <p className="eyebrow mb-2 wrap-anywhere">{employee.displayName}</p>
          <h1>My work</h1>
        </div>
        <button
          onClick={() => signOut.mutate(employee)}
          className="button"
          disabled={signOut.isPending}
        >
          {signOut.isPending ? "Signing out…" : "Sign out"}
        </button>
      </div>
      {signOut.isError && (
        <p role="alert" className="mb-5 text-red-800">
          Sign out failed. Try again before leaving this device.
        </p>
      )}
      <section aria-label="Office dashboard" className="panel">
        <div className="flex flex-wrap items-center gap-4 border-b border-slate-200 p-5">
          <label className="eyebrow" htmlFor="office">
            Office
          </label>
          <select
            className="min-h-11 max-w-full rounded-lg border border-slate-300 bg-white px-3 font-medium"
            id="office"
            value={office?.id ?? ""}
            disabled={offices.length <= 1}
            onChange={(event) => choose(event.target.value)}
          >
            {!office && (
              <option value="" disabled>
                {offices.length ? "Select an office" : "No active offices"}
              </option>
            )}
            {offices.map(({ id, name }) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        </div>
        {office?.permissions.includes("dashboard.read") ? (
          <Work scope={scope} employee={employee} office={office} />
        ) : !office && offices.length ? (
          <p role="status" className="message">
            Choose an office to view your work.
          </p>
        ) : (
          <Denied />
        )}
      </section>
      {office && <OfficeTools scope={scope} key={office.id} office={office} employee={employee} />}
    </>
  );
}

export function App() {
  const session = useQuery({
    queryKey: ["session"],
    queryFn: async ({ signal }) => {
      const response = await getMe({ ...request, signal });
      if (response.status === 401) return null;
      if (response.status === 403) return "denied" as const;
      if (response.status !== 200) throw new Error("Session unavailable");
      return response.data;
    },
  });
  return (
    <>
      <header className="border-b border-slate-200 bg-white px-6 py-5">
        <div className="mx-auto max-w-5xl">
          <Brand />
        </div>
      </header>
      <main className="mx-auto max-w-4xl px-4 py-10 sm:py-20">
        {session.isRefetchError && (
          <p role="alert">Refresh failed. Showing the last confirmed session.</p>
        )}
        {session.isPending ? (
          <p className="message" role="status">
            Checking your session…
          </p>
        ) : session.isLoadingError ? (
          <Retry onRetry={() => void session.refetch()} />
        ) : !session.data ? (
          <SignIn />
        ) : session.data === "denied" ? (
          <Denied />
        ) : (
          <Workspace
            key={session.data.userId + ":" + session.data.csrfToken}
            employee={session.data}
          />
        )}
      </main>
    </>
  );
}
