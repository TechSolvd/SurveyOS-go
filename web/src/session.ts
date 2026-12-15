import type { QueryClient } from "@tanstack/react-query";

export const request = { cache: "no-store", mode: "same-origin", redirect: "error" } as const;

export function endSession(client: QueryClient) {
  void client.cancelQueries();
  client.setQueryData(["session"], null);
}
