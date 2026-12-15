import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { App } from "./App";
import "./style.css";

const root = createRootRoute();
const home = createRoute({ getParentRoute: () => root, path: "/", component: App });
const router = createRouter({ routeTree: root.addChildren([home]) });
const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
