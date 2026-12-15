import { defineConfig } from "orval";

export default defineConfig({
  employee: {
    input: "../api/openapi.yaml",
    output: { target: "src/api.gen.ts", client: "fetch", headers: true },
  },
});
