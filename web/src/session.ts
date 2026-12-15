import type { Employee } from "./api.gen";
import type { QueryClient } from "@tanstack/react-query";

export const request = { cache: "no-store", mode: "same-origin", redirect: "error" } as const;

// A delayed response can arrive after a different employee or session
// has replaced the one that issued the request.
export function isCurrent(client: QueryClient, owner: Employee) {
  const current = client.getQueryData<Employee | null | "denied">(["session"]);
  return (
    !!current &&
    current !== "denied" &&
    current.userId === owner.userId &&
    current.csrfToken === owner.csrfToken
  );
}

export function endSession(client: QueryClient, owner: Employee) {
  if (!isCurrent(client, owner)) return;
  void client.cancelQueries();
  client.setQueryData(["session"], null);
}
