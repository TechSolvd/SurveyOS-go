import tailwind from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite-plus";

export default defineConfig({
  plugins: [react(), tailwind()],
  test: { environment: "jsdom", include: ["src/**/*.test.{ts,tsx}"] },
  lint: { options: { typeCheck: true, typeAware: true } },
});
